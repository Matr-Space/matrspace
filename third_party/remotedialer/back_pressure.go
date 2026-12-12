package remotedialer

// MatrSpace patch 1 (see MATRSPACE.md): upstream v0.6.2 keeps a single `paused` flag that is set both when
// this end asks the peer to pause (Pause: the local read buffer is over MaxBuffer) and when the peer asks this
// end to pause (OnPause), and Write waits on it. A receiver whose buffer goes over MaxBuffer therefore blocks
// its own writes; an application that only consumes input while its output is drained (echo, cat, port
// forwarding, exec) never brings the buffer below the Resume threshold and both directions stall forever.
// The two states are tracked separately here: Write waits only on what the peer asked for, and Pause/Resume
// only decide whether to send a Resume.

import (
	"sync"
)

type backPressure struct {
	cond sync.Cond
	c    *connection
	// paused: the peer asked this end to stop writing (OnPause/OnResume). Write waits on it.
	paused bool
	// pauseSent: this end asked the peer to stop writing (Pause/Resume). It only decides whether a Resume
	// has to be sent.
	pauseSent bool
	closed    bool
}

func newBackPressure(c *connection) *backPressure {
	return &backPressure{
		cond: sync.Cond{
			L: &sync.Mutex{},
		},
		c:      c,
		paused: false,
	}
}

func (b *backPressure) OnPause() {
	b.cond.L.Lock()
	defer b.cond.L.Unlock()

	b.paused = true
	b.cond.Broadcast()
}

func (b *backPressure) Close() {
	b.cond.L.Lock()
	defer b.cond.L.Unlock()

	b.closed = true
	b.cond.Broadcast()
}

func (b *backPressure) OnResume() {
	b.cond.L.Lock()
	defer b.cond.L.Unlock()

	b.paused = false
	b.cond.Broadcast()
}

func (b *backPressure) Pause() {
	b.cond.L.Lock()
	defer b.cond.L.Unlock()
	if b.pauseSent {
		return
	}
	b.c.Pause()
	b.pauseSent = true
}

func (b *backPressure) Resume() {
	b.cond.L.Lock()
	defer b.cond.L.Unlock()
	if !b.pauseSent {
		return
	}
	b.c.Resume()
	b.pauseSent = false
}

// Wait blocks while the peer has asked this end to pause, until it resumes or the connection is closed.
// MatrSpace patch 2 (see MATRSPACE.md): upstream took the write-deadline cancel function and called it after
// the first wake-up, which dropped the deadline for the rest of the wait; the deadline now covers the whole
// Write (connection.Write closes the connection when it passes, which wakes this up through Close).
func (b *backPressure) Wait() {
	b.cond.L.Lock()
	defer b.cond.L.Unlock()

	for !b.closed && b.paused {
		b.cond.Wait()
	}
}
