package remotedialer

// Regression tests for the MatrSpace patches (see MATRSPACE.md). Each test fails or hangs on upstream v0.6.2.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// recorder is a fake websocket that keeps the message types written to it.
type recorder struct {
	mu    sync.Mutex
	types []messageType
}

func (r *recorder) conn() wsConn {
	return &fakeWSConn{writeMessageCallback: func(_ int, _ time.Time, data []byte) error {
		m, err := newServerMessage(bytes.NewReader(data))
		if err != nil {
			return err
		}
		r.mu.Lock()
		r.types = append(r.types, m.messageType)
		r.mu.Unlock()
		return nil
	}}
}

func (r *recorder) count(t messageType) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, x := range r.types {
		if x == t {
			n++
		}
	}
	return n
}

func newRecordedConnection(t *testing.T) (*connection, *recorder) {
	t.Helper()
	s := setupDummySession(t, 0)
	r := &recorder{}
	s.conn = r.conn()
	connID := getDummyConnectionID()
	c := newConnection(connID, s, "tcp", "example.invalid:443")
	s.addConnection(connID, c)
	return c, r
}

// writeAsync starts c.Write(b) and returns a channel that receives its error.
func writeAsync(c *connection, b []byte) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := c.Write(b)
		done <- err
	}()
	return done
}

func drain(t *testing.T, c *connection, n int) {
	t.Helper()
	buf := make([]byte, 64<<10)
	for n > 0 {
		k, err := c.Read(buf[:min(len(buf), n)])
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		n -= k
	}
}

// Patch 1: a receiver whose own buffer is over MaxBuffer asks the peer to pause but keeps writing.
func TestMatrSpaceOwnPauseDoesNotBlockWrites(t *testing.T) {
	c, r := newRecordedConnection(t)
	if err := c.OnData(bytes.NewReader(make([]byte, MaxBuffer+1))); err != nil {
		t.Fatal(err)
	}
	if got := r.count(Pause); got != 1 {
		t.Fatalf("Pause messages after the buffer went over MaxBuffer: %d, want 1", got)
	}
	select {
	case err := <-writeAsync(c, []byte("reply")):
		if err != nil {
			t.Fatalf("Write: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Write blocked on this end's own Pause")
	}
	// A second time over the limit does not send another Pause.
	if err := c.OnData(bytes.NewReader(make([]byte, 10))); err != nil {
		t.Fatal(err)
	}
	if got := r.count(Pause); got != 1 {
		t.Fatalf("Pause messages: %d, want 1", got)
	}
	drain(t, c, MaxBuffer+11)
	if got := r.count(Resume); got != 1 {
		t.Fatalf("Resume messages after draining: %d, want 1", got)
	}
}

// Patch 1: a pause requested by the peer holds writes until the peer resumes; draining the local buffer
// neither releases it nor sends a Resume the peer never asked for.
func TestMatrSpacePeerPauseHoldsWritesUntilResume(t *testing.T) {
	c, r := newRecordedConnection(t)
	if err := c.OnData(strings.NewReader("data")); err != nil {
		t.Fatal(err)
	}
	c.OnPause()
	done := writeAsync(c, []byte("held"))
	select {
	case err := <-done:
		t.Fatalf("Write returned (%v) while the peer had asked to pause", err)
	case <-time.After(100 * time.Millisecond):
	}
	drain(t, c, 4)
	select {
	case err := <-done:
		t.Fatalf("Write returned (%v) after a local Read while the peer had asked to pause", err)
	case <-time.After(100 * time.Millisecond):
	}
	if got := r.count(Resume); got != 0 {
		t.Fatalf("Resume messages sent without a Pause: %d", got)
	}
	c.OnResume()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Write after OnResume: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Write still blocked after OnResume")
	}
}

// Patch 2: a Write that went through does not close the connection when its deadline passes later.
func TestMatrSpaceWriteDeadlineAfterWrite(t *testing.T) {
	c, _ := newRecordedConnection(t)
	if err := c.SetWriteDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := c.SetWriteDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if err := c.Err(); err != nil {
		t.Fatalf("connection closed after its write deadline passed: %v", err)
	}
	if _, err := c.Write([]byte("y")); err != nil {
		t.Fatalf("second Write: %v", err)
	}
}

// Patch 2: the deadline still ends a Write that waits for the peer, however often it is woken up.
func TestMatrSpaceWriteDeadlineWhilePaused(t *testing.T) {
	c, _ := newRecordedConnection(t)
	c.OnPause()
	if err := c.SetWriteDeadline(time.Now().Add(200 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	done := writeAsync(c, []byte("x"))
	// Wake-ups that leave the pause in place (upstream dropped the deadline after the first one).
	for i := 0; i < 5; i++ {
		time.Sleep(10 * time.Millisecond)
		c.OnPause()
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Write blocked past its deadline")
	}
	if c.Err() == nil {
		t.Fatal("connection still open after its write deadline passed while paused")
	}
}

// Patch 2: Pause and Resume do not race with SetWriteDeadline (run with -race).
func TestMatrSpacePauseResumeDeadlineNoRace(t *testing.T) {
	c, r := newRecordedConnection(t)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_ = c.SetWriteDeadline(time.Now().Add(time.Hour))
			}
		}
	}()
	chunk := make([]byte, MaxBuffer+1)
	for i := 0; i < 20; i++ {
		if err := c.OnData(bytes.NewReader(chunk)); err != nil {
			t.Fatal(err)
		}
		drain(t, c, len(chunk))
	}
	close(stop)
	wg.Wait()
	if p, q := r.count(Pause), r.count(Resume); p != 20 || q != 20 {
		t.Fatalf("Pause/Resume messages: %d/%d, want 20/20", p, q)
	}
}

// quietHandlers replaces the library's ping and pong handlers, which set the write deadline from the read
// goroutine (a data race MatrSpace works around in internal/tunnel/remote), so that -race only reports what
// these tests are about.
func quietHandlers(ws *websocket.Conn) {
	ws.SetPingHandler(func(string) error {
		return ws.WriteControl(websocket.PongMessage, nil, time.Now().Add(time.Second))
	})
	ws.SetPongHandler(func(string) error { return nil })
}

// Patch 1 end to end: two real sessions over a websocket; the dialing end writes 16 MiB in 32 KiB writes
// while reading the echo back, and the echo on the other end starts late so that the first receive buffer
// is well over MaxBuffer. Upstream gets nothing back.
func TestMatrSpaceBidirectionalEcho(t *testing.T) {
	const total, chunk = 16 << 20, 32 << 10

	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = echo.Close() }()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() {
				time.Sleep(500 * time.Millisecond)
				_, _ = io.Copy(c, c)
				_ = c.Close()
			}()
		}
	}()

	// The serving end of the websocket dials out on request (the agent side).
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		s := NewClientSession(func(string, string) bool { return true }, ws)
		quietHandlers(ws)
		_, _ = s.Serve(r.Context())
		_ = ws.Close()
		s.Close()
	}))
	defer srv.Close()

	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewClientSessionWithDialer(func(string, string) bool { return false }, ws, nil)
	quietHandlers(ws)
	served := make(chan struct{})
	go func() {
		defer close(served)
		_, _ = s.Serve(context.Background())
		s.Close()
	}()
	defer func() {
		_ = ws.Close()
		<-served
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := s.Dial(ctx, "tcp", echo.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()

	werr := make(chan error, 1)
	go func() {
		buf := make([]byte, chunk)
		for off := 0; off < total; off += chunk {
			for i := range buf {
				buf[i] = byte((off + i) % 251)
			}
			if _, err := c.Write(buf); err != nil {
				werr <- err
				return
			}
		}
		werr <- nil
	}()
	rerr := make(chan error, 1)
	go func() {
		buf := make([]byte, chunk)
		for off := 0; off < total; {
			n, err := c.Read(buf)
			for i := 0; i < n; i++ {
				if buf[i] != byte((off+i)%251) {
					rerr <- errors.New("echoed data differs")
					return
				}
			}
			off += n
			if err != nil {
				rerr <- err
				return
			}
		}
		rerr <- nil
	}()
	select {
	case err := <-rerr:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(60 * time.Second):
		_ = c.Close()
		t.Fatal("echo stalled")
	}
	if err := <-werr; err != nil {
		t.Fatal(err)
	}
}
