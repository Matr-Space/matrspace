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

package token

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
)

// 一枚固定的合法令牌：密文 43 个字符、规范编码（最后一个字符 A 的低 2 位为 0）。
const (
	validSecret = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
	validJoin   = "mjt1.prod-2.k3x9p2ab0c." + validSecret
)

func TestNewParseRoundTrip(t *testing.T) {
	for _, kind := range []Kind{KindJoin, KindRecovery} {
		for _, cluster := range []string{"a", "prod-2", strings.Repeat("c", clusterv1alpha1.MaxClusterNameLength)} {
			tok, err := New(kind, cluster)
			if err != nil {
				t.Fatalf("New(%s, %s): %v", kind, cluster, err)
			}
			if !ValidID(tok.ID) || len(tok.secret) != SecretLength {
				t.Fatalf("New(%s, %s) = id %q, secret length %d", kind, cluster, tok.ID, len(tok.secret))
			}
			s := tok.Encode()
			if !strings.HasPrefix(s, kind.Prefix()) {
				t.Fatalf("Encode() = %q, want prefix %q", s, kind.Prefix())
			}
			got, err := Parse(s)
			if err != nil {
				t.Fatalf("Parse(Encode()) of a %s token for %s: %v", kind, cluster, err)
			}
			if got != tok {
				t.Fatalf("Parse(Encode()) = %#v, want the same token", got)
			}
			if got.Hash() != tok.Hash() || !ValidHash(got.Hash()) {
				t.Fatalf("Hash() = %q", got.Hash())
			}
		}
	}
}

func TestNewRejects(t *testing.T) {
	for _, tc := range []struct {
		kind    Kind
		cluster string
	}{
		{"host", "prod"},
		{"", "prod"},
		{KindJoin, ""},
		{KindJoin, "Prod"},
		{KindJoin, "a.b"},
		{KindJoin, strings.Repeat("c", clusterv1alpha1.MaxClusterNameLength+1)},
	} {
		if _, err := New(tc.kind, tc.cluster); err == nil {
			t.Errorf("New(%q, %q) succeeded", tc.kind, tc.cluster)
		}
	}
}

// 两次生成的标识与密文都不同；标识覆盖整个字符集（拒绝采样没有丢掉字母或数字）。
func TestNewIsRandom(t *testing.T) {
	seen := map[string]bool{}
	chars := map[rune]bool{}
	for range 200 {
		tok, err := New(KindJoin, "prod")
		if err != nil {
			t.Fatal(err)
		}
		if seen[tok.ID] || seen[tok.secret] {
			t.Fatalf("New repeated an id or secret: %s", tok)
		}
		seen[tok.ID], seen[tok.secret] = true, true
		for _, c := range tok.ID {
			chars[c] = true
		}
	}
	if len(chars) != len(idAlphabet) {
		t.Fatalf("2000 id characters cover %d of %d symbols", len(chars), len(idAlphabet))
	}
}

func TestParse(t *testing.T) {
	got, err := Parse(validJoin)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != KindJoin || got.Cluster != "prod-2" || got.ID != "k3x9p2ab0c" || got.secret != validSecret {
		t.Fatalf("Parse = %#v", got)
	}
	if rec, err := Parse("mrc1.prod-2.k3x9p2ab0c." + validSecret); err != nil || rec.Kind != KindRecovery {
		t.Fatalf("Parse(recovery) = %v, %v", rec, err)
	}
	// 最后一个字符 B 的低 2 位不为 0：同一串字节的非规范写法，拒绝。
	nonCanonical := validSecret[:len(validSecret)-1] + "B"
	long := "mjt1." + strings.Repeat("c", 51) + ".k3x9p2ab0c." + validSecret
	for name, s := range map[string]string{
		"empty":               "",
		"mrt1 prefix":         "mrt1.prod-2.k3x9p2ab0c." + validSecret,
		"mht1 prefix":         "mht1.prod-2.k3x9p2ab0c." + validSecret,
		"upper prefix":        "MJT1.prod-2.k3x9p2ab0c." + validSecret,
		"no cluster":          "mjt1.k3x9p2ab0c." + validSecret,
		"empty cluster":       "mjt1..k3x9p2ab0c." + validSecret,
		"upper cluster":       "mjt1.Prod.k3x9p2ab0c." + validSecret,
		"cluster too long":    long,
		"cluster dash":        "mjt1.-prod.k3x9p2ab0c." + validSecret,
		"extra segment":       "mjt1.prod.x.k3x9p2ab0c." + validSecret,
		"short id":            "mjt1.prod.k3x9p2ab0." + validSecret,
		"long id":             "mjt1.prod.k3x9p2ab0cd." + validSecret,
		"upper id":            "mjt1.prod.K3X9P2AB0C." + validSecret,
		"short secret":        "mjt1.prod.k3x9p2ab0c." + validSecret[1:],
		"long secret":         validJoin + "A",
		"padded secret":       "mjt1.prod.k3x9p2ab0c." + validSecret + "=",
		"std alphabet secret": "mjt1.prod.k3x9p2ab0c." + "+" + validSecret[1:],
		"non canonical":       "mjt1.prod.k3x9p2ab0c." + nonCanonical,
		"trailing newline":    validJoin + "\n",
		"leading space":       " " + validJoin,
		"huge":                validJoin + strings.Repeat("A", 1<<16),
	} {
		_, err := Parse(s)
		if err == nil {
			t.Errorf("%s: Parse(%q) succeeded", name, s)
			continue
		}
		if !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: error %v does not wrap ErrMalformed", name, err)
		}
		// 错误文本从不带出令牌内容：密文可能进日志。
		if strings.Contains(err.Error(), validSecret[:20]) {
			t.Errorf("%s: error %q leaks the secret", name, err)
		}
	}
}

func TestRedaction(t *testing.T) {
	tok, err := Parse(validJoin)
	if err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]string{
		"String":     tok.String(),
		"%v":         fmt.Sprintf("%v", tok),
		"%+v":        fmt.Sprintf("%+v", tok),
		"%#v":        fmt.Sprintf("%#v", tok),
		"MarshalLog": fmt.Sprint(tok.MarshalLog()),
	} {
		if strings.Contains(s, validSecret) {
			t.Errorf("%s = %q leaks the secret", name, s)
		}
		if !strings.Contains(s, "mjt1.prod-2.k3x9p2ab0c") {
			t.Errorf("%s = %q, want the public part", name, s)
		}
	}
	if tok.Encode() != validJoin {
		t.Fatalf("Encode() = %q, want %q", tok.Encode(), validJoin)
	}
}

func TestHashAndCompare(t *testing.T) {
	sum := sha256.Sum256([]byte(validSecret))
	want := "sha256:" + hex.EncodeToString(sum[:])
	tok, _ := Parse(validJoin)
	if got := tok.Hash(); got != want {
		t.Fatalf("Hash() = %q, want %q", got, want)
	}
	if !EqualHash(want, tok.Hash()) {
		t.Fatal("EqualHash of equal hashes is false")
	}
	other := HashSecret(validSecret[:len(validSecret)-1] + "E")
	for _, h := range []string{other, "", want[:len(want)-1], strings.ToUpper(want)} {
		if EqualHash(want, h) {
			t.Errorf("EqualHash(%q, %q) is true", want, h)
		}
	}
	for h, ok := range map[string]bool{want: true, other: true, "": false, "sha256:" + strings.Repeat("A", 64): false,
		"sha512:" + strings.Repeat("a", 64): false, want + "0": false} {
		if ValidHash(h) != ok {
			t.Errorf("ValidHash(%q) = %v", h, !ok)
		}
	}
}

func TestKind(t *testing.T) {
	for kind, want := range map[Kind]clusterv1alpha1.EnrollmentType{
		KindJoin: clusterv1alpha1.EnrollmentInitial, KindRecovery: clusterv1alpha1.EnrollmentRecovery, "host": "",
	} {
		if got := kind.EnrollmentType(); got != want {
			t.Errorf("%q.EnrollmentType() = %q, want %q", kind, got, want)
		}
	}
	if Kind("host").Valid() || Kind("host").Prefix() != "" {
		t.Error("host is not a cluster token kind")
	}
}

// Enrollment 名按多集群规格 MC-06：<集群名>-<initial|recovery|renewal>-<sha256(作用域/请求 ID) 前 10 位>。
func TestEnrollmentNames(t *testing.T) {
	const requestID = "8c0e3a52-2b7f-4f43-9d0a-6f1c2e4b5a71"
	hex10 := func(s string) string {
		sum := sha256.Sum256([]byte(s))
		return hex.EncodeToString(sum[:])[:10]
	}
	join, _ := Parse(validJoin)
	if got, want := join.EnrollmentName(requestID), "prod-2-initial-"+hex10("k3x9p2ab0c/"+requestID); got != want {
		t.Errorf("join EnrollmentName = %q, want %q", got, want)
	}
	rec, _ := Parse("mrc1.prod-2.k3x9p2ab0c." + validSecret)
	if got, want := rec.EnrollmentName(requestID), "prod-2-recovery-"+hex10("k3x9p2ab0c/"+requestID); got != want {
		t.Errorf("recovery EnrollmentName = %q, want %q", got, want)
	}
	const clusterID = "4d1a3c2b-6f5e-4a7b-8c9d-0e1f2a3b4c5d"
	if got, want := RenewalEnrollmentName("prod-2", clusterID, requestID), "prod-2-renewal-"+hex10(clusterID+"/"+requestID); got != want {
		t.Errorf("RenewalEnrollmentName = %q, want %q", got, want)
	}
	if join.EnrollmentName(requestID) == join.EnrollmentName("other") {
		t.Error("different request IDs give the same Enrollment name")
	}
	if join.SecretName() != "jt-k3x9p2ab0c" {
		t.Errorf("SecretName() = %q", join.SecretName())
	}
}
