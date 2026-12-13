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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"regexp"
	"strings"
	"testing"
)

// FuzzParse：令牌来自 agent，是不可信输入。Parse 不 panic；解析成功的串编码回去与输入逐字节相同（只有一种
// 写法），能被同种令牌的扫描正则整串命中，错误文本不含输入里的密文段。
func FuzzParse(f *testing.F) {
	f.Add(validJoin)
	f.Add("mrc1.prod-2.k3x9p2ab0c." + validSecret)
	f.Add("mjt1.a.0000000000." + validSecret)
	f.Add("mjt1..." + validSecret)
	f.Add("mjt1.prod.k3x9p2ab0c." + validSecret[:42] + "B")
	f.Add("mrt1.authstate-0123456789ab.abc")
	f.Add("")
	whole := map[Kind]*regexp.Regexp{}
	for _, p := range Patterns {
		switch p.Prefix {
		case JoinPrefix:
			whole[KindJoin] = regexp.MustCompile("^" + p.Regexp + "$")
		case RecoveryPrefix:
			whole[KindRecovery] = regexp.MustCompile("^" + p.Regexp + "$")
		}
	}
	f.Fuzz(func(t *testing.T, s string) {
		tok, err := Parse(s)
		if err != nil {
			if i := strings.LastIndexByte(s, '.'); i >= 0 && len(s)-i > 16 && strings.Contains(err.Error(), s[i+1:]) {
				t.Fatalf("error %q echoes the secret segment", err)
			}
			return
		}
		if tok.Encode() != s {
			t.Fatalf("Encode(Parse(%q)) = %q", s, tok.Encode())
		}
		if !whole[tok.Kind].MatchString(s) {
			t.Fatalf("scanning regexp of %s does not match the parsed token %q", tok.Kind, s)
		}
		if !ValidHash(tok.Hash()) || tok.EnrollmentName("r") == "" {
			t.Fatalf("derived values of %q are malformed", s)
		}
	})
}

// FuzzVerifyProof：spec.proof 由 agent 经网关转来，是不可信输入。VerifyProof 不 panic，随机串从不验过。
func FuzzVerifyProof(f *testing.F) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		f.Fatal(err)
	}
	good, err := SignProof(key, []byte("csr"), "name")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(good, "name")
	f.Add("", "")
	f.Add("MEUCIQ==", "name")
	f.Fuzz(func(t *testing.T, proof, name string) {
		// ECDSA 签名可延展（s 与 n−s 都验得过），所以别的串也可能验过；但验过的一定是对同一条消息的签名，
		// 换了 Enrollment 名就不该验过。
		if err := VerifyProof(&key.PublicKey, []byte("csr"), name, proof); err == nil && name != "name" {
			t.Fatalf("proof %q verified for enrollment %q", proof, name)
		}
	})
}
