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

package preflight

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestParseProcNet(t *testing.T) {
	data := procNetHeader + listenLine(6443, tcpListen, 11) + listenLine(22, "01", 12) + listenLine(8472, udpBound, 13)
	got, err := ParseProcNet([]byte(data), "tcp6", tcpListen)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Socket{{Protocol: "tcp", Port: 6443, Inode: 11}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("得到 %+v", got)
	}
	for _, bad := range []string{
		procNetHeader + "   0: 00000000 00000000:0000 0A x x x x x 5\n",
		procNetHeader + "   0: 00000000:ZZZZ 00000000:0000 0A 0 0 0 0 0 5\n",
		procNetHeader + "   0: 00000000:0050 00000000:0000 0A 0 0 0 0 0 x\n",
		procNetHeader + "short line\n",
	} {
		if _, err := ParseProcNet([]byte(bad), "tcp", tcpListen); err == nil {
			t.Errorf("%q 应当报错", bad)
		}
	}
}

func FuzzParseProcNet(f *testing.F) {
	f.Add([]byte(procNetHeader + listenLine(6443, tcpListen, 11)))
	f.Add([]byte(procNetHeader + listenLine(65535, udpBound, 1<<40)))
	f.Fuzz(func(t *testing.T, data []byte) {
		socks, err := ParseProcNet(data, "tcp", tcpListen)
		if err != nil {
			return
		}
		for _, s := range socks {
			if s.Port < 0 || s.Port > 65535 || s.Protocol != "tcp" {
				t.Fatalf("不合规：%+v", s)
			}
		}
	})
}

func TestSocketOwnersSkipsNonSockets(t *testing.T) {
	fsys := fstest.MapFS{
		"proc/10/comm":   file("sshd\n"),
		"proc/10/fd/0":   symlink("/dev/null"),
		"proc/10/fd/3":   symlink("socket:[99]"),
		"proc/self/comm": file("x\n"),
		"proc/11/fd/3":   symlink("socket:[98]"),
	}
	e := &Env{FS: fsys}
	got := e.socketOwners(map[uint64]bool{99: true, 98: true, 97: true})
	if got[99] != "sshd (pid 10)" || got[98] != "pid 11" || len(got) != 2 {
		t.Fatalf("%v", got)
	}
}

func TestParseKernelConfig(t *testing.T) {
	got := ParseKernelConfig([]byte("# comment\nCONFIG_A=y\nCONFIG_B=m\n# CONFIG_C is not set\nCONFIG_D=n\nCONFIG_E=\"str\"\nNOTCONFIG=1\n"))
	want := map[string]string{"CONFIG_A": "y", "CONFIG_B": "m", "CONFIG_E": "str"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
}

// 没有内核配置时按 modules.builtin、modules.dep 与 /proc/modules 判断带模块名的项。
func TestAnalyzeKernelWithoutConfig(t *testing.T) {
	f := newFixture()
	delete(f.fs, "boot/config-"+fixtureKernel)
	f.fs["lib/modules/"+fixtureKernel+"/modules.builtin"] = file("kernel/fs/overlayfs/overlay.ko\n")
	f.fs["proc/modules"] = file("vxlan 1 0 - Live 0\n")
	f.env.memo = map[string]any{}
	a, err := AnalyzeKernel(f.env)
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]OptionState{}
	for _, o := range a.Options {
		states[o.Option.Name] = o.State
	}
	want := map[string]OptionState{
		"CONFIG_OVERLAY_FS": OptionBuiltin, "CONFIG_BRIDGE_NETFILTER": OptionLoadable, "CONFIG_BPF": OptionUnknown,
		"CONFIG_VXLAN": OptionLoaded, "CONFIG_NET_SCH_INGRESS": OptionLoadable, "CONFIG_INET_DIAG_DESTROY": OptionUnknown,
	}
	for k, v := range want {
		if states[k] != v {
			t.Errorf("%s：得到 %s，期望 %s", k, states[k], v)
		}
	}
	if a.ConfigSource != "" {
		t.Errorf("没有配置文件时来源应为空：%q", a.ConfigSource)
	}
}

func TestParseIPJSON(t *testing.T) {
	addrs, err := ParseIPAddrJSON([]byte(`[{"ifname":"ens3","addr_info":[{"family":"inet","local":"192.0.2.5","prefixlen":24,"dynamic":true},{"family":"inet6","local":"2001:db8::5","prefixlen":64}]}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(addrs) != 1 || addrs[0].Prefix.String() != "192.0.2.5/24" || !addrs[0].Dynamic || addrs[0].Interface != "ens3" {
		t.Fatalf("%+v", addrs)
	}
	for _, bad := range []string{`{`, `[{"ifname":"x","addr_info":[{"family":"inet","local":"x","prefixlen":24}]}]`,
		`[{"ifname":"x","addr_info":[{"family":"inet","local":"192.0.2.1","prefixlen":33}]}]`} {
		if _, err := ParseIPAddrJSON([]byte(bad)); err == nil {
			t.Errorf("%s 应当报错", bad)
		}
	}
	dev, src, err := ParseIPRouteGetJSON([]byte(`[{"dst":"192.0.2.10","dev":"ens3","prefsrc":"192.0.2.5"}]`))
	if err != nil || dev != "ens3" || src != netip.MustParseAddr("192.0.2.5") {
		t.Fatalf("%s %s %v", dev, src, err)
	}
	if _, _, err := ParseIPRouteGetJSON([]byte(`[]`)); err == nil {
		t.Error("没有路由应当报错")
	}
}

func TestPortParsing(t *testing.T) {
	got := parsePortList([]string{"6443/tcp", "2379-2380/tcp", "30000:32767/tcp", "4240", "x/tcp", "1-0/tcp", "22/sctp", "70000/tcp"})
	want := []PortRange{{6443, 6443, "tcp"}, {2379, 2380, "tcp"}, {30000, 32767, "tcp"}, {4240, 4240, "tcp"}, {4240, 4240, "udp"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
	if !(PortRange{2000, 3000, "tcp"}).contains(PortRange{2379, 2380, "tcp"}) || (PortRange{2000, 3000, "udp"}).contains(PortRange{2379, 2380, "tcp"}) {
		t.Fatal("contains 不对")
	}
	if s := (PortRange{2379, 2380, "tcp"}).String(); s != "2379-2380/tcp" {
		t.Fatal(s)
	}
	ufw := ParseUFWStatus("Status: active\n\nTo Action From\n-- ------ ----\n6443/tcp ALLOW Anywhere\n10250/tcp (v6) ALLOW Anywhere (v6)\n9999/tcp DENY Anywhere\nOpenSSH ALLOW Anywhere\n")
	if !slices.Contains(ufw, PortRange{6443, 6443, "tcp"}) || !slices.Contains(ufw, PortRange{10250, 10250, "tcp"}) || slices.Contains(ufw, PortRange{9999, 9999, "tcp"}) {
		t.Fatalf("%v", ufw)
	}
	nft := ParseNFTDropInput("table ip filter {\n\tchain INPUT {\n\t\ttype filter hook input priority filter; policy drop;\n\t}\n\tchain FORWARD {\n\t\ttype filter hook forward priority filter; policy drop;\n\t}\n}\ntable inet x {\n\tchain in {\n\t\ttype filter hook input priority 0; policy accept;\n\t}\n}\n")
	if !reflect.DeepEqual(nft, []string{"ip filter/INPUT"}) {
		t.Fatalf("%v", nft)
	}
}

func TestNMKeyfileUnmanagedOrder(t *testing.T) {
	fsys := fstest.MapFS{
		"etc/NetworkManager/NetworkManager.conf":           file("[keyfile]\nunmanaged-devices=interface-name:a\n"),
		"usr/lib/NetworkManager/conf.d/10-vendor.conf":     file("[keyfile]\nunmanaged-devices+=interface-name:b\n"),
		"usr/lib/NetworkManager/conf.d/50-shadowed.conf":   file("[keyfile]\nunmanaged-devices+=interface-name:shadowed\n"),
		"etc/NetworkManager/conf.d/50-shadowed.conf":       file("[main]\nunmanaged-devices+=interface-name:wrong-section\n"),
		"etc/NetworkManager/conf.d/60-remove.conf":         file("[keyfile]\nunmanaged-devices-=interface-name:a\n"),
		"etc/NetworkManager/conf.d/70-add.conf":            file("# c\n[keyfile]\nunmanaged-devices+= interface-name:c ; interface-name:b\n"),
		"etc/NetworkManager/conf.d/80-not-a-conf.conf.bak": file("[keyfile]\nunmanaged-devices=interface-name:z\n"),
	}
	got, err := NMKeyfileUnmanaged(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"interface-name:b", "interface-name:c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("得到 %v，期望 %v", got, want)
	}
}

// ARP 探测对着假的套接字：自己的报文与别的地址的回应不算，目标地址的回应或免费 ARP 算。
type fakeARPConn struct {
	sent    [][]byte
	replies [][]byte
	now     time.Time
}

func (c *fakeARPConn) Send(p []byte) error {
	c.sent = append(c.sent, append([]byte(nil), p...))
	return nil
}

func (c *fakeARPConn) Recv(buf []byte, deadline time.Time) (int, error) {
	if len(c.replies) == 0 {
		c.now = deadline
		return 0, os.ErrDeadlineExceeded
	}
	r := c.replies[0]
	c.replies = c.replies[1:]
	return copy(buf, r), nil
}

func arpFrame(op uint16, sha net.HardwareAddr, spa netip.Addr) []byte {
	b := encodeARPRequest(sha, spa, netip.MustParseAddr("192.0.2.21"))
	b[7] = byte(op)
	return b
}

func TestARPProbe(t *testing.T) {
	self := net.HardwareAddr{0x52, 0x54, 0, 0, 0, 1}
	other := net.HardwareAddr{0x52, 0x54, 0, 0, 0, 2}
	src, vip := netip.MustParseAddr("192.0.2.21"), netip.MustParseAddr("192.0.2.100")

	t.Run("没有回应", func(t *testing.T) {
		c := &fakeARPConn{now: time.Unix(0, 0)}
		mac, ok, err := arpProbe(context.Background(), c, self, src, vip, 3, time.Second, func() time.Time { return c.now })
		if err != nil || ok || mac != nil || len(c.sent) != 3 {
			t.Fatalf("%v %v %v，发了 %d 次", mac, ok, err, len(c.sent))
		}
		req := c.sent[0]
		if len(req) != arpPayloadLen || req[7] != arpRequest || !slices.Equal(req[8:14], self) ||
			netip.AddrFrom4([4]byte(req[14:18])) != src || netip.AddrFrom4([4]byte(req[24:28])) != vip {
			t.Fatalf("请求报文不对：%x", req)
		}
	})
	t.Run("目标回应", func(t *testing.T) {
		c := &fakeARPConn{replies: [][]byte{
			arpFrame(arpReply, other, netip.MustParseAddr("192.0.2.1")), // 别的地址
			arpFrame(arpRequest, self, vip),                             // 自己
			{1, 2, 3},                                                   // 太短
			arpFrame(arpReply, other, vip),
		}}
		mac, ok, err := arpProbe(context.Background(), c, self, src, vip, 3, time.Second, func() time.Time { return c.now })
		if err != nil || !ok || mac.String() != other.String() || len(c.sent) != 1 {
			t.Fatalf("%v %v %v", mac, ok, err)
		}
	})
	t.Run("免费 ARP 也算", func(t *testing.T) {
		c := &fakeARPConn{replies: [][]byte{arpFrame(arpRequest, other, vip)}}
		if _, ok, _ := arpProbe(context.Background(), c, self, src, vip, 1, 2*time.Second, func() time.Time { return c.now }); !ok {
			t.Fatal("应当算被占用")
		}
	})
	t.Run("取消", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, _, err := arpProbe(ctx, &fakeARPConn{}, self, src, vip, 3, time.Second, time.Now); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}

func FuzzParseARP(f *testing.F) {
	f.Add(encodeARPRequest(net.HardwareAddr{1, 2, 3, 4, 5, 6}, netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")))
	f.Add([]byte{0, 1})
	f.Fuzz(func(t *testing.T, b []byte) {
		mac, ok := parseARPFrom(b, netip.MustParseAddr("192.0.2.2"), nil)
		if ok && len(mac) != 6 {
			t.Fatalf("硬件地址长度 %d", len(mac))
		}
	})
}

func TestTLSProbe(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "https://")
	trusted := srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	trusted.ServerName = "example.com"

	p := &TLSProbe{HubAddress: addr, HubTLS: trusted, RegistryAddress: addr, RegistryTLS: trusted, Timeout: 5 * time.Second}
	if err := p.DialHub(context.Background()); err != nil {
		t.Fatalf("可信的 hub：%v", err)
	}
	if err := p.ProbeRegistry(context.Background()); err != nil {
		t.Fatalf("返回 401 的仓库：%v", err)
	}

	// 信任锚是另一套（这里是空的证书池）：握手失败。
	untrusted := &tls.Config{ServerName: "example.com", MinVersion: tls.VersionTLS12, RootCAs: x509.NewCertPool()}
	bad := &TLSProbe{HubAddress: addr, HubTLS: untrusted, RegistryAddress: addr, RegistryTLS: untrusted}
	if err := bad.DialHub(context.Background()); err == nil {
		t.Error("不可信的证书应当失败")
	}
	if err := bad.ProbeRegistry(context.Background()); err == nil {
		t.Error("不可信的证书应当失败")
	}
	insecure := &TLSProbe{HubAddress: addr, HubTLS: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec // 测试拒绝不校验的配置
	if err := insecure.DialHub(context.Background()); err == nil || !strings.Contains(err.Error(), "skips verification") {
		t.Errorf("不校验的配置应当拒绝：%v", err)
	}
	if err := (&TLSProbe{}).ProbeRegistry(context.Background()); err == nil {
		t.Error("没有仓库地址应当报错")
	}
	// 没有信任锚：Go 会退回系统根证书，公共 CA 签的证书也能通过，所以连都不连就拒绝。
	noDial := func(context.Context, string, string) (net.Conn, error) {
		t.Error("没有信任锚的配置不应当去连")
		return nil, errors.New("unexpected dial")
	}
	systemRoots := &tls.Config{ServerName: "example.com", MinVersion: tls.VersionTLS12}
	sys := &TLSProbe{HubAddress: addr, HubTLS: systemRoots, RegistryAddress: addr, RegistryTLS: systemRoots, DialContext: noDial}
	if err := sys.DialHub(context.Background()); err == nil || !strings.Contains(err.Error(), "no root CAs") {
		t.Errorf("没有 RootCAs 的 hub 配置应当拒绝：%v", err)
	}
	if err := sys.ProbeRegistry(context.Background()); err == nil || !strings.Contains(err.Error(), "no root CAs") {
		t.Errorf("没有 RootCAs 的仓库配置应当拒绝：%v", err)
	}
	// 自己做校验（回调里核对锚与服务端中间 CA）的配置可以不设 RootCAs。
	pinned := systemRoots.Clone()
	pinned.VerifyConnection = func(tls.ConnectionState) error { return nil }
	if err := checkTLSConfig(pinned); err != nil {
		t.Errorf("带校验回调的配置：%v", err)
	}

	ok := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer ok.Close()
	anon := &TLSProbe{RegistryAddress: strings.TrimPrefix(ok.URL, "https://"), RegistryTLS: ok.Client().Transport.(*http.Transport).TLSClientConfig}
	if err := anon.ProbeRegistry(context.Background()); err == nil || !strings.Contains(err.Error(), "want 401") {
		t.Errorf("匿名可读的仓库应当失败：%v", err)
	}
}
