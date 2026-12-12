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

package authorigin

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/authserver"
)

// ring 是测试用的对称密钥环：kid → 密钥，active 是在用的那把。
type ring struct {
	keys   map[string][]byte
	active string
	err    error
}

func (r *ring) Active() ([]byte, string, error) {
	if r.err != nil {
		return nil, "", r.err
	}
	return r.keys[r.active], r.active, nil
}

func (r *ring) Lookup(kid string) ([]byte, bool) { k, ok := r.keys[kid]; return k, ok }

func testRing() *ring {
	return &ring{keys: map[string][]byte{"session-aaaaaaaaaaaa": bytes.Repeat([]byte{1}, 32)}, active: "session-aaaaaaaaaaaa"}
}

var t0 = time.Unix(1_797_000_000, 0)

func TestCookieRoundTripAndExpiry(t *testing.T) {
	c := cookieCodec{ring: testRing()}
	s := authserver.NewSession("alice", "uid-alice", authserver.MethodPassword, authserver.ProviderLocal, t0)
	v, err := c.encode(s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(v, "a1.session-aaaaaaaaaaaa.") {
		t.Fatalf("cookie 格式 = %q", v)
	}
	got, err := c.decode(v, t0.Add(time.Minute))
	if err != nil || got.ID != s.ID || got.UserName != "alice" || got.UserUID != "uid-alice" || got.KeyID != "session-aaaaaaaaaaaa" {
		t.Fatalf("decode = %+v, %v", got, err)
	}
	if _, err := c.decode(v, t0.Add(authserver.SessionIdleTimeout)); !errors.Is(err, ErrInvalidCookie) {
		t.Fatal("空闲到期后应解不开")
	}
	renewed := got.Renewed(t0.Add(time.Hour))
	v2, _ := c.encode(renewed)
	if _, err := c.decode(v2, t0.Add(authserver.SessionAbsoluteTimeout)); !errors.Is(err, ErrInvalidCookie) {
		t.Fatal("绝对到期后应解不开")
	}

	// 轮换之后（以后的密钥规格）：旧 cookie 按其中的 kid 找旧密钥照样解得开，新 cookie 用新密钥。
	r := testRing()
	r.keys["session-bbbbbbbbbbbb"] = bytes.Repeat([]byte{2}, 32)
	r.active = "session-bbbbbbbbbbbb"
	rotated := cookieCodec{ring: r}
	if _, err := rotated.decode(v, t0.Add(time.Minute)); err != nil {
		t.Fatalf("旧 cookie 应按 kid 找旧密钥：%v", err)
	}
	delete(r.keys, "session-aaaaaaaaaaaa")
	if _, err := rotated.decode(v, t0.Add(time.Minute)); !errors.Is(err, ErrInvalidCookie) {
		t.Fatal("密钥不在环里时应解不开")
	}

	if _, err := (cookieCodec{ring: &ring{err: errors.New("no key")}}).encode(s); err == nil {
		t.Fatal("没有在用密钥时应报错")
	}
	if _, err := (cookieCodec{ring: &ring{keys: map[string][]byte{"a.b": bytes.Repeat([]byte{1}, 32)}, active: "a.b"}}).encode(s); err == nil {
		t.Fatal("带点的密钥标识不能放进 cookie")
	}
}

// 主入口的会话 cookie（同一把 session 密钥，附加数据是 __Host-matr-session）拿到认证源解不开：即使把格式
// 改成认证源的样子，附加数据不同，认证解密失败。反过来，认证源的 cookie 主入口也解不开。
func TestCookieNotInterchangeableWithMainOrigin(t *testing.T) {
	key := bytes.Repeat([]byte{1}, 32)
	main, err := authserver.NewSessionCodec("session-aaaaaaaaaaaa", key)
	if err != nil {
		t.Fatal(err)
	}
	s := authserver.NewSession("alice", "uid-alice", authserver.MethodPassword, authserver.ProviderLocal, t0)
	mainValue, err := main.Encode(s)
	if err != nil {
		t.Fatal(err)
	}
	c := cookieCodec{ring: testRing()}
	for _, v := range []string{mainValue, "a1.session-aaaaaaaaaaaa." + strings.TrimPrefix(mainValue, "v1.")} {
		if _, err := c.decode(v, t0); !errors.Is(err, ErrInvalidCookie) {
			t.Fatalf("主入口的会话 cookie 不应被认证源接受：%q", v)
		}
	}
	authValue, _ := c.encode(s)
	if _, err := main.Decode("v1."+strings.SplitN(authValue, ".", 3)[2], t0); err == nil {
		t.Fatal("认证源的会话 cookie 不应被主入口接受")
	}
}

func TestCookieTampering(t *testing.T) {
	c := cookieCodec{ring: testRing()}
	s := authserver.NewSession("alice", "uid-alice", authserver.MethodPassword, authserver.ProviderLocal, t0)
	v, _ := c.encode(s)
	for i := len("a1.session-aaaaaaaaaaaa."); i < len(v); i += 7 {
		b := []byte(v)
		b[i] ^= 0x01
		if _, err := c.decode(string(b), t0); err == nil {
			t.Fatalf("改了第 %d 个字节的 cookie 不应解开", i)
		}
	}
	for _, bad := range []string{"", "a1.", "a1.session-aaaaaaaaaaaa", "a1..xyz", "v1.abc", "a1.unknown.abc",
		"a1.session-aaaaaaaaaaaa.!!!", "a1.session-aaaaaaaaaaaa.AAAA", strings.Repeat("a", maxCookieLen+1)} {
		if _, err := c.decode(bad, t0); !errors.Is(err, ErrInvalidCookie) {
			t.Errorf("decode(%.40q) 应返回 ErrInvalidCookie", bad)
		}
	}
	// 内容不全（没有 UID）的会话即使密文完好也不接受。
	partial := s
	partial.UserUID = ""
	pv, _ := c.encode(partial)
	if _, err := c.decode(pv, t0); !errors.Is(err, ErrInvalidCookie) {
		t.Fatal("没有 UID 的会话不应接受")
	}
}

// FuzzCookieDecode：任意输入不崩溃；解得开的只能是本包用同一把密钥写出来的（这个测试只加密过 alice 的
// 会话，各次运行的会话 ID 与随机数不同，语料里留下的旧 cookie 照样解得开）。
func FuzzCookieDecode(f *testing.F) {
	c := cookieCodec{ring: testRing()}
	s := authserver.NewSession("alice", "uid-alice", authserver.MethodPassword, authserver.ProviderLocal, t0)
	good, _ := c.encode(s)
	for _, seed := range []string{good, "a1.session-aaaaaaaaaaaa.", "a1..", "v1.x", "a1.session-aaaaaaaaaaaa." + strings.Repeat("A", 64)} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, in string) {
		got, err := c.decode(in, t0)
		if err != nil {
			return
		}
		if got.UserName != s.UserName || got.UserUID != s.UserUID || got.KeyID != "session-aaaaaaaaaaaa" {
			t.Fatalf("解开了不是本包写的 cookie：%q → %+v", in, got)
		}
	})
}
