/*
Copyright 2026 The MatrSpace Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package remote

// peering 的用例（RFC 0002 §9.3，决定 B-2、K-75）：副本发现、链路的双向认证、经链路拨出的连接在会话或链路
// 断开时报 ErrSessionLost、登记行的解析。

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"

	"matrspace.com/matrspace/internal/tunnel"
)

func to[T any](v T) *T { return &v }

func TestPeersFromEndpointSlices(t *testing.T) {
	ep := func(pod string, ready *bool, terminating *bool, addrs ...string) discoveryv1.Endpoint {
		e := discoveryv1.Endpoint{Addresses: addrs, Conditions: discoveryv1.EndpointConditions{Ready: ready, Terminating: terminating}}
		if pod != "" {
			e.TargetRef = &corev1.ObjectReference{Kind: "Pod", Name: pod}
		}
		return e
	}
	slice := func(port *int32, name string, eps ...discoveryv1.Endpoint) discoveryv1.EndpointSlice {
		return discoveryv1.EndpointSlice{Ports: []discoveryv1.EndpointPort{{Name: to(name), Port: port}}, Endpoints: eps}
	}
	got := PeersFromEndpointSlices([]discoveryv1.EndpointSlice{
		slice(to[int32](8444), DefaultPeerPortName,
			ep("gw-a", to(true), nil, "10.0.0.1"),              // 本副本，跳过
			ep("gw-b", to(true), nil, "10.0.0.2", "10.0.0.20"), // 取第一个地址
			ep("gw-c", nil, nil, "10.0.0.3"),                   // Ready 为空按就绪算
			ep("gw-d", to(false), nil, "10.0.0.4"),             // 未就绪
			ep("gw-e", to(true), to(true), "10.0.0.5"),         // 正在终止
			ep("", to(true), nil, "10.0.0.6"),                  // 不指向 Pod
			ep("gw-f", to(true), nil),                          // 没有地址
			ep("gw-v6", to(true), nil, "fd00::7"),              // IPv6 加方括号
		),
		slice(to[int32](8444), DefaultPeerPortName, ep("gw-b", to(true), nil, "10.0.9.2")), // 同一个 Pod 在另一片：保留第一个
		slice(to[int32](9443), "metrics", ep("gw-g", to(true), nil, "10.0.0.8")),           // 没有 peer 端口的片
		slice(nil, DefaultPeerPortName, ep("gw-h", to(true), nil, "10.0.0.9")),             // 端口为空
	}, "gw-a", DefaultPeerPortName)
	want := map[string]string{"gw-b": "10.0.0.2:8444", "gw-c": "10.0.0.3:8444", "gw-v6": "[fd00::7]:8444"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("得到 %v，期望 %v", got, want)
	}
	if got := PeersFromEndpointSlices(nil, "gw-a", DefaultPeerPortName); len(got) != 0 {
		t.Fatalf("没有 EndpointSlice 时 = %v", got)
	}
}

// TestSetPeers：peer 集合按 desired 增删，地址变了的重建链路。
func TestSetPeers(t *testing.T) {
	pp := newPeerPair(t)
	p := pp.a.pki
	c, err := NewServer(Options{ReplicaID: "gw-c", Authenticate: p.authenticate, Peer: p.peerOptions()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Shutdown(context.Background()) })
	pc := peerServer(t, c, p)
	pc2 := peerServer(t, c, p)
	a := pp.a.srv
	ctx := t.Context()
	bAddr := ""
	for id, st := range a.PeerStatus() {
		if id == "gw-b" && st >= 0 {
			a.peers.mu.Lock()
			bAddr = a.peers.links["gw-b"].addr
			a.peers.mu.Unlock()
		}
	}
	if bAddr == "" {
		t.Fatal("A 到 B 的链路不在")
	}
	if err := a.SetPeers(ctx, map[string]string{"gw-b": bAddr, "gw-c": pc.Listener.Addr().String()}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "A 到 C 的链路", func() bool { return a.PeerStatus()["gw-c"] >= 0 && a.PeerStatus()["gw-b"] >= 0 })
	if err := a.SetPeers(ctx, map[string]string{"gw-c": pc2.Listener.Addr().String()}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "换地址后的链路", func() bool {
		st := a.PeerStatus()
		_, hasB := st["gw-b"]
		return !hasB && st["gw-c"] >= 0
	})
	a.peers.mu.Lock()
	addr := a.peers.links["gw-c"].addr
	a.peers.mu.Unlock()
	if addr != pc2.Listener.Addr().String() {
		t.Fatalf("gw-c 的地址 = %s", addr)
	}
	if err := a.SetPeers(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if n := len(a.PeerStatus()); n != 0 {
		t.Fatalf("清空后还有 %d 个 peer", n)
	}
	if counter(a.m.registryDrops) != 0 {
		t.Fatal("登记订阅被断开过")
	}

	noPeering := newFixture(t)
	if err := noPeering.srv.SetPeers(ctx, map[string]string{"gw-x": "127.0.0.1:1"}); err == nil {
		t.Fatal("没有配置 peering 时 SetPeers 应报错")
	}
}

// TestPeerLinkAuthentication：peer 端口只接受 matr:gateway 证书（监听的 TLS 配置与处理器各核对一次）；主动方
// 也核对对方是 matr:gateway，对方出示别的证书时链路建不起来。
func TestPeerLinkAuthentication(t *testing.T) {
	p := newTestPKI(t)
	s, err := NewServer(Options{ReplicaID: "gw-a", Authenticate: p.authenticate, Peer: p.peerOptions()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown(context.Background()) })
	agentCert := p.agentCert(t, clusterID(1))

	// 1. 监听的 TLS 配置：agent 证书握手失败（TLS 1.3 的拒绝出现在第一次读上）。
	strict := peerServer(t, s, p)
	conn, err := tls.Dial("tcp", strict.Listener.Addr().String(), &tls.Config{
		Certificates: []tls.Certificate{*agentCert}, InsecureSkipVerify: true, MinVersion: tls.VersionTLS13,
	})
	if err == nil {
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, err = conn.Read(make([]byte, 1))
		_ = conn.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "bad certificate") {
		t.Fatalf("agent 证书连 peer 端口：%v，期望 bad certificate", err)
	}

	// 2. 处理器自己再核对一次：监听配错（只索取、不核对客户端证书）时，非 matr:gateway 证书仍是 403；
	//    matr:gateway 证书访问别的路径是 404。
	lax := httptest.NewUnstartedServer(s.PeerHandler())
	lax.TLS = &tls.Config{Certificates: []tls.Certificate{*p.gateway}, ClientAuth: tls.RequestClientCert}
	lax.StartTLS()
	defer lax.Close()
	url := "wss://" + lax.Listener.Addr().String()
	for name, certs := range map[string][]tls.Certificate{"agent 证书": {*agentCert}, "无证书": nil} {
		d := websocket.Dialer{TLSClientConfig: &tls.Config{Certificates: certs, InsecureSkipVerify: true}}
		if _, status, _, err := wsDial(&d, url+PeerLinkPath, nil); err == nil || status != http.StatusForbidden {
			t.Fatalf("%s：err=%v status=%d，期望 403", name, err, status)
		}
	}
	d := websocket.Dialer{TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{*p.gateway}, InsecureSkipVerify: true}}
	if _, status, _, err := wsDial(&d, url+"/agent/v1/tunnel", nil); err == nil || status != http.StatusNotFound {
		t.Fatalf("peer 端口上的别的路径：err=%v status=%d，期望 404", err, status)
	}

	// 3. 主动方核对对方：对方的 peer 端口出示 agent 证书时，链路建不起来。
	impostor := httptest.NewUnstartedServer(s.PeerHandler())
	impostor.TLS = &tls.Config{Certificates: []tls.Certificate{*agentCert}, ClientAuth: tls.RequestClientCert}
	impostor.StartTLS()
	defer impostor.Close()
	b, err := NewServer(Options{ReplicaID: "gw-b", Authenticate: p.authenticate, Peer: p.peerOptions()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Shutdown(context.Background()) })
	if err := b.AddPeer(t.Context(), "gw-impostor", impostor.Listener.Addr().String()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if st := b.PeerStatus()["gw-impostor"]; st != -1 {
		t.Fatalf("对方出示 agent 证书时链路状态 = %d，期望 -1（不可用）", st)
	}
	b.RemovePeer("gw-impostor")
}

// TestPeerDialSessionLost：经 peer 链路拨出的连接，在持有会话的副本上 agent 断开、或本副本到它的链路断开时，
// 读写报 ErrSessionLost（RFC 0002 §9.1 的契约跨副本同样成立）。
func TestPeerDialSessionLost(t *testing.T) {
	pp := newPeerPair(t)
	echo := echoListener(t)
	id := clusterID(1)
	a := pp.a.connector(t, id, func(o *ConnectorOptions) { o.MinBackoff, o.MaxBackoff = time.Second, time.Second })
	localTo(a, echo)
	run(t, a, http.NotFoundHandler())
	waitFor(t, "B 看到会话", func() bool { return pp.b.Connected(id) })

	echoed := func(c net.Conn) {
		t.Helper()
		if _, err := c.Write([]byte("ping")); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(c, make([]byte, 4)); err != nil {
			t.Fatal(err)
		}
	}

	// 1. agent 从 A 断开：A 把“会话断开”经链路送回，B 一侧报 ErrSessionLost。
	c, err := pp.b.Dial(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	echoed(c)
	a.Disconnect()
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.Read(make([]byte, 8)); !errors.Is(err, tunnel.ErrSessionLost) {
		t.Fatalf("agent 断开后经 peer 读：%v，期望 ErrSessionLost", err)
	}
	_ = c.Close()

	// 2. B 到 A 的链路断开：经它拨出的连接报 ErrSessionLost，B 的登记清掉。
	waitFor(t, "agent 重连、B 再看到会话", func() bool { return pp.b.Connected(id) && a.Connected() })
	c, err = pp.b.Dial(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	echoed(c)
	pp.b.RemovePeer("gw-a")
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.Read(make([]byte, 8)); !errors.Is(err, tunnel.ErrSessionLost) {
		t.Fatalf("链路断开后经 peer 读：%v，期望 ErrSessionLost", err)
	}
	_ = c.Close()
	if pp.b.Connected(id) {
		t.Fatal("链路撤销后 B 仍登记着 A 上的会话")
	}
	if _, err := pp.b.Dial(context.Background(), id); !errors.Is(err, tunnel.ErrNoSession) {
		t.Fatalf("链路撤销后拨号：%v，期望 ErrNoSession", err)
	}
}

func TestParseRegistryLine(t *testing.T) {
	for line, want := range map[string]string{
		"+ cl-0001":                              "+cl-0001",
		"- 0b7e4c2a-9a52-4c4e-a1a6-0d6c1f0e7f31": "-0b7e4c2a-9a52-4c4e-a1a6-0d6c1f0e7f31",
		"+ c":                                    "+c",
		"":                                       "",
		"+":                                      "",
		"+ ":                                     "",
		"* cl-1":                                 "",
		"+cl-1":                                  "",
		"+  cl-1":                                "",
		"+ CL-1":                                 "",
		"+ cl-1 ":                                "",
		"+ -cl":                                  "",
		"+ cl_1":                                 "",
		"+ " + strings.Repeat("a", 64):           "",
	} {
		ev, err := parseRegistryLine(line)
		got := ""
		if err == nil {
			got = string(ev.op) + string(ev.id)
		}
		if got != want {
			t.Fatalf("%q → %q (%v)，期望 %q", line, got, err, want)
		}
	}
}

func FuzzParseRegistryLine(f *testing.F) {
	for _, s := range []string{"+ cl-0001", "- x", "", "+ ", "+ a-b-c", "- " + strings.Repeat("z", 63)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, line string) {
		ev, err := parseRegistryLine(line)
		if err != nil {
			return
		}
		// 接受的行必须能逐字重建，且集群 ID 合法：不会把奇怪的字节带进会话登记与日志。
		if fmt.Sprintf("%c %s", ev.op, ev.id) != line || !clusterIDRE.MatchString(string(ev.id)) {
			t.Fatalf("接受了 %q → %+v", line, ev)
		}
	})
}

func TestPeerAuth(t *testing.T) {
	for _, tc := range []struct {
		proto, addr string
		want        bool
	}{
		{"cl-0001::tcp", PseudoAddr, true},
		{registryProto, registryProto, true},
		{registryProto, PseudoAddr, false},
		{"cl-0001::tcp", "10.0.0.1:443", false},
		{"cl-0001::udp", PseudoAddr, false},
		{"tcp", PseudoAddr, false},
		{"CL::tcp", PseudoAddr, false},
		{"::tcp", PseudoAddr, false},
	} {
		if got := peerAuth(tc.proto, tc.addr); got != tc.want {
			t.Fatalf("peerAuth(%q, %q) = %v", tc.proto, tc.addr, got)
		}
	}
	for _, tc := range []struct {
		proto, addr string
		want        bool
	}{
		{"tcp", PseudoAddr, true},
		{"tcp", "agent.invalid:80", false},
		{"udp", PseudoAddr, false},
		{"unix", "/var/run/docker.sock", false},
	} {
		if got := authorize(tc.proto, tc.addr); got != tc.want {
			t.Fatalf("authorize(%q, %q) = %v", tc.proto, tc.addr, got)
		}
	}
	if denyConnect("tcp", PseudoAddr) {
		t.Fatal("网关一侧不接受任何拨号")
	}
}

// TestPeerLinkLostFromFarSide：链路从对端（持有会话的副本 A）一侧断开时，B 经它拨出的连接读写同样报
// ErrSessionLost。B 的链路会话在关闭流（库的“tunnel disconnect”）之前先把链路的连接表置为已断开，否则读方被
// 唤醒时可能还看不到置位，拿到一个未归类的错误。
func TestPeerLinkLostFromFarSide(t *testing.T) {
	for i := 0; i < 20; i++ {
		pp := newPeerPair(t)
		id := clusterID(1)
		a := pp.a.connector(t, id)
		localTo(a, echoListener(t))
		stop := run(t, a, http.NotFoundHandler())
		waitFor(t, "B 看到会话", func() bool { return pp.b.Connected(id) })
		c, err := pp.b.Dial(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Write([]byte("ping")); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(c, make([]byte, 4)); err != nil {
			t.Fatal(err)
		}
		pp.a.srv.mu.Lock()
		for ws := range pp.a.srv.incoming {
			_ = ws.Close()
		}
		pp.a.srv.mu.Unlock()
		_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
		if _, err := c.Read(make([]byte, 8)); !errors.Is(err, tunnel.ErrSessionLost) {
			t.Fatalf("第 %d 轮：A 一侧断开链路后经 peer 读：%v，期望 ErrSessionLost", i, err)
		}
		_ = c.Close()
		stop()
	}
}

// TestDuplicateAcrossReplicasBeforeSync：两个副本在会话登记互通之前各自接受了同一个集群（决定 B-2 要补测的时间窗；
// 同一身份两把私钥，模拟私钥被复制）。链路建起来、登记互通之后，按副本名让位的一方（gw-b）关掉自己的会话
// （closed{duplicate}），另一方（gw-a）的会话不动；被关掉的 agent 重连时在 gw-b 上收到 409 DuplicateSession。
func TestDuplicateAcrossReplicasBeforeSync(t *testing.T) {
	p := newTestPKI(t)
	fa := newFixtureWithPKI(t, p, true, func(o *Options) { o.ReplicaID = "gw-a"; o.Peer = p.peerOptions() })
	fb := newFixtureWithPKI(t, p, true, func(o *Options) { o.ReplicaID = "gw-b"; o.Peer = p.peerOptions() })
	id := clusterID(1)
	x := fa.connector(t, id)
	rejected := make(chan *HandshakeError, 64)
	y := fb.connector(t, id, func(o *ConnectorOptions) {
		o.OnError = func(err error) {
			var he *HandshakeError
			if errors.As(err, &he) {
				select {
				case rejected <- he:
				default:
				}
			}
		}
	})
	run(t, x, http.NotFoundHandler())
	run(t, y, http.NotFoundHandler())
	waitFor(t, "两个副本各有一个会话", func() bool {
		return len(fa.srv.LocalSessions()) == 1 && len(fb.srv.LocalSessions()) == 1
	})
	xConnects := x.connects.Load()

	pa, pb := peerServer(t, fa.srv, p), peerServer(t, fb.srv, p)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := fa.srv.AddPeer(ctx, "gw-b", pb.Listener.Addr().String()); err != nil {
		t.Fatal(err)
	}
	if err := fb.srv.AddPeer(ctx, "gw-a", pa.Listener.Addr().String()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "gw-b 让位", func() bool { return counter(fb.srv.m.closed.WithLabelValues(closeDuplicate)) == 1 })
	select {
	case he := <-rejected:
		if he.StatusCode != http.StatusConflict || he.Reason != ReasonDuplicateSession {
			t.Fatalf("被关掉的 agent 重连：%v，期望 409 %s", he, ReasonDuplicateSession)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("被关掉的 agent 重连时没有收到 409")
	}
	if counter(fb.srv.m.rejected.WithLabelValues(rejectDuplicate)) == 0 {
		t.Fatal("gw-b 的 rejected{duplicate} 没有记数")
	}
	if len(fb.srv.LocalSessions()) != 0 || !fb.srv.Connected(id) {
		t.Fatalf("gw-b 应只经 peer 看到会话：local=%v connected=%t", fb.srv.LocalSessions(), fb.srv.Connected(id))
	}
	if n := counter(fa.srv.m.closed.WithLabelValues(closeDuplicate)); n != 0 {
		t.Fatalf("gw-a 不应让位：closed{duplicate}=%d", n)
	}
	if len(fa.srv.LocalSessions()) != 1 || x.connects.Load() != xConnects || !x.Connected() {
		t.Fatal("gw-a 上的会话被动了")
	}
	// 留下的会话经 gw-b 也拨得到（经 peer 链路）。
	if c, err := fb.srv.Dial(context.Background(), id); err != nil {
		t.Fatalf("经 gw-b 拨号：%v", err)
	} else {
		_ = c.Close()
	}
}

// TestDuplicateDuringUpgrade：升级途中 peer 登记了同一集群（peerClaims 此时看不到还在升级的会话）时，由登记
// 这一步（establish）按同一条规则判定：本副本让位时不登记、记 rejected{duplicate}；不让位时照常登记。
func TestDuplicateDuringUpgrade(t *testing.T) {
	for _, tc := range []struct {
		self, peer string
		kept       bool
	}{
		{self: "gw-b", peer: "gw-a", kept: false},
		{self: "gw-a", peer: "gw-b", kept: true},
	} {
		t.Run(tc.self+"/"+tc.peer, func(t *testing.T) {
			f := newFixture(t, func(o *Options) { o.ReplicaID = tc.self })
			id := clusterID(1)
			hook := func(got tunnel.ClusterID) {
				ps := f.srv.peers
				ps.mu.Lock()
				ps.setLocked(&peerLink{id: tc.peer, clusters: map[tunnel.ClusterID]struct{}{}}, got, true)
				ps.mu.Unlock()
			}
			f.srv.testAfterUpgrade.Store(&hook)
			a := f.connector(t, id)
			run(t, a, http.NotFoundHandler())
			if tc.kept {
				waitFor(t, "会话登记", func() bool { return len(f.srv.LocalSessions()) == 1 })
				if n := counter(f.srv.m.rejected.WithLabelValues(rejectDuplicate)); n != 0 {
					t.Fatalf("不让位时 rejected{duplicate}=%d", n)
				}
				return
			}
			waitFor(t, "rejected{duplicate}", func() bool { return counter(f.srv.m.rejected.WithLabelValues(rejectDuplicate)) >= 1 })
			if len(f.srv.LocalSessions()) != 0 || counter(f.srv.m.accepted) != 0 {
				t.Fatalf("让位时不应登记会话：%v accepted=%d", f.srv.LocalSessions(), counter(f.srv.m.accepted))
			}
		})
	}
}
