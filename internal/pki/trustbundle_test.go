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

package pki

import (
	"crypto/x509"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestNextTrustBundleVersion(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	tests := []struct {
		name string
		prev int64
		want int64
	}{
		{"first publish takes the clock", 0, now.UnixMilli()},
		{"older version takes the clock", now.UnixMilli() - 5000, now.UnixMilli()},
		{"same millisecond still increases", now.UnixMilli(), now.UnixMilli() + 1},
		{"version ahead of the clock (restored snapshot, skew) still increases", now.UnixMilli() + 3_600_000, now.UnixMilli() + 3_600_001},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := NextTrustBundleVersion(tt.prev, now)
			if got != tt.want || got <= tt.prev {
				t.Fatalf("NextTrustBundleVersion(%d) = %d, want %d", tt.prev, got, tt.want)
			}
		})
	}
	// 连续发布单调递增，时钟回拨也不例外。
	v := int64(0)
	for i, at := range []time.Time{now, now, now.Add(-time.Hour), now.Add(time.Millisecond)} {
		next := NextTrustBundleVersion(v, at)
		if next <= v {
			t.Fatalf("step %d: %d is not above %d", i, next, v)
		}
		v = next
	}
}

func TestTrustBundleRoundTrip(t *testing.T) {
	p := newTestPKI(t, testNow)
	b := NewTrustBundle([]*x509.Certificate{p.root.Cert}, []*x509.Certificate{p.ints[KindServer].Cert},
		[]*x509.Certificate{p.ints[KindGateway].Cert}, nil)
	b.Version = NextTrustBundleVersion(0, testNow)
	data, err := b.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"version", "ingressAnchors", "platformRoots", "serverIntermediates", "gatewayIntermediates"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("wire format lacks %q: %s", k, data)
		}
	}
	got, err := ParseTrustBundle(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.ContentDigest() != b.ContentDigest() || got.Version != b.Version {
		t.Fatal("round trip changed the bundle")
	}
	if got.IngressAnchors[0] != got.PlatformRoots[0] {
		t.Fatal("ingress anchors default to the platform roots")
	}
	anchor, err := got.IngressAnchorByFingerprint(SPKIFingerprint(p.root.Cert))
	if err != nil || !anchor.Equal(p.root.Cert) {
		t.Fatalf("IngressAnchorByFingerprint: %v", err)
	}
	if _, err := got.IngressAnchorByFingerprint(SPKIFingerprint(p.ints[KindServer].Cert)); err == nil {
		t.Fatal("a non-anchor fingerprint must not match")
	}

	// 用户自带入口证书：入口信任锚是用户的 CA，serverIntermediates 为 []（不是 null）。
	userCA := newTestPKI(t, testNow).root.Cert
	u := NewTrustBundle([]*x509.Certificate{p.root.Cert}, []*x509.Certificate{p.ints[KindServer].Cert},
		[]*x509.Certificate{p.ints[KindGateway].Cert}, []*x509.Certificate{userCA})
	u.Version = 1
	data, err = u.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"serverIntermediates":[]`) {
		t.Fatalf("empty list must be [] on the wire: %s", data)
	}
	if _, err := ParseTrustBundle(data); err != nil {
		t.Fatal(err)
	}
	if (TrustBundle{Version: 1}).ContentDigest() == u.ContentDigest() {
		t.Fatal("different content, same digest")
	}
	if empty, err := (TrustBundle{}).Marshal(); err != nil || strings.Contains(string(empty), "null") {
		t.Fatalf("nil lists must marshal as []: %s %v", empty, err)
	}
}

func TestTrustBundleContentDigestIgnoresVersion(t *testing.T) {
	p := newTestPKI(t, testNow)
	a := NewTrustBundle([]*x509.Certificate{p.root.Cert}, nil, []*x509.Certificate{p.ints[KindGateway].Cert}, nil)
	b := a
	a.Version, b.Version = 1, 2
	if a.ContentDigest() != b.ContentDigest() {
		t.Fatal("version must not affect the content digest")
	}
	c := NewTrustBundle([]*x509.Certificate{p.root.Cert}, nil, nil, nil)
	if a.ContentDigest() == c.ContentDigest() {
		t.Fatal("dropping the gateway intermediate must change the digest")
	}
}

func TestTrustBundleValidate(t *testing.T) {
	p := newTestPKI(t, testNow)
	other := newTestPKI(t, testNow)
	roots := []*x509.Certificate{p.root.Cert}
	server := []*x509.Certificate{p.ints[KindServer].Cert}
	gw := []*x509.Certificate{p.ints[KindGateway].Cert}
	mk := func(roots, server, gw, anchors []*x509.Certificate, version int64) TrustBundle {
		b := NewTrustBundle(roots, server, gw, anchors)
		b.Version = version
		return b
	}
	tests := []struct {
		name string
		b    TrustBundle
		ok   bool
	}{
		{"valid", mk(roots, server, gw, nil, 1), true},
		{"two roots during root rotation", mk([]*x509.Certificate{p.root.Cert, other.root.Cert}, server,
			[]*x509.Certificate{p.ints[KindGateway].Cert, other.ints[KindGateway].Cert}, nil, 1), true},
		{"zero version", mk(roots, server, gw, nil, 0), false},
		{"no platform root", mk(nil, nil, nil, []*x509.Certificate{p.root.Cert}, 1), false},
		{"gateway intermediate from another root", mk(roots, server, []*x509.Certificate{other.ints[KindGateway].Cert}, nil, 1), false},
		{"host intermediate listed as gateway", mk(roots, server, []*x509.Certificate{p.ints[KindHost].Cert}, nil, 1), false},
		{"gateway intermediate listed as server", mk(roots, gw, gw, nil, 1), false},
		{"leaf as an ingress anchor", mk(roots, nil, gw, []*x509.Certificate{mustLeaf(t, p)}, 1), false},
		{"server intermediates with a user ingress anchor", TrustBundle{Version: 1, PlatformRoots: pemList(roots),
			IngressAnchors: pemList([]*x509.Certificate{other.root.Cert}), ServerIntermediates: pemList(server), GatewayIntermediates: pemList(gw)}, false},
		{"two certificates in one element", TrustBundle{Version: 1, PlatformRoots: []string{string(EncodeCertsPEM(p.root.Cert, other.root.Cert))},
			IngressAnchors: pemList(roots)}, false},
		{"garbage", TrustBundle{Version: 1, PlatformRoots: []string{"x"}, IngressAnchors: pemList(roots)}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.b.Validate(); (err == nil) != tt.ok {
				t.Fatalf("Validate() = %v, want ok=%v", err, tt.ok)
			}
		})
	}
	if _, err := ParseTrustBundle([]byte(`{"version":1,"platformRoots":[],"future":true}`)); err == nil {
		t.Fatal("an empty bundle must not parse")
	}
	if _, err := ParseTrustBundle([]byte(`not json`)); err == nil {
		t.Fatal("garbage must not parse")
	}
}

func mustLeaf(t *testing.T, p *testPKI) *x509.Certificate {
	t.Helper()
	l, err := IssueLeaf(p.ints[KindServer], IngressTemplate(mustNames(t, "hub.example.test"), Names{}), testNow)
	if err != nil {
		t.Fatal(err)
	}
	return l.Cert
}
