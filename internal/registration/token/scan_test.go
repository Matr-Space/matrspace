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
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"os"
	"strings"
	"testing"
)

// 包文档里的前缀表与正则表和 Patterns 一一对应：文档是给人（与密钥扫描的配置者）看的，Patterns 是给代码用的，
// 两处不能各写各的。
func TestPatternsMatchDoc(t *testing.T) {
	doc, err := os.ReadFile("doc.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range Patterns {
		if !strings.Contains(string(doc), "\t"+p.Prefix) {
			t.Errorf("doc.go does not list the prefix %s", p.Prefix)
		}
		if !strings.Contains(string(doc), p.Regexp) {
			t.Errorf("doc.go does not publish the scanning regexp of %s: %s", p.Prefix, p.Regexp)
		}
	}
}

// 前缀全平台唯一，且互不为前缀：否则扫描结果分不清是哪一种凭据（决定 K-3）。
func TestPrefixesAreUnique(t *testing.T) {
	for i, a := range Patterns {
		for j, b := range Patterns {
			if i != j && strings.HasPrefix(a.Prefix, b.Prefix) {
				t.Errorf("prefix %q starts with prefix %q", a.Prefix, b.Prefix)
			}
		}
	}
}

// 每种凭据按自己的格式生成的样例都被且只被自己的正则命中；嵌在一行文字里也找得到。
func TestPatternsMatchSamples(t *testing.T) {
	res := CompiledPatterns()
	b32 := base32.StdEncoding.WithPadding(base32.NoPadding)
	randBytes := func(n int) []byte {
		b := make([]byte, n)
		if _, err := rand.Read(b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	samples := func() map[string]string {
		join, err := New(KindJoin, "prod-2")
		if err != nil {
			t.Fatal(err)
		}
		rec, err := New(KindRecovery, strings.Repeat("c", 50))
		if err != nil {
			t.Fatal(err)
		}
		host := "mht1.general." + join.ID + "." + base64.RawURLEncoding.EncodeToString(randBytes(SecretBytes))
		pat := "matr_pat_" + strings.ToLower(b32.EncodeToString(randBytes(16))) + "_" + strings.ToLower(b32.EncodeToString(randBytes(32)))
		refresh := "mrt1.authstate-0123456789ab." + base64.RawURLEncoding.EncodeToString(randBytes(160))
		return map[string]string{
			"matr_pat_": pat, JoinPrefix: join.Encode(), RecoveryPrefix: rec.Encode(), "mht1.": host, "mrt1.": refresh,
		}
	}
	// 多轮随机样例：密文的末字符各种取值都覆盖到（结尾的 \b 不能漏掉任何一种）。
	for range 300 {
		for prefix, sample := range samples() {
			line := "token=" + sample + " # leaked"
			for i, re := range res {
				got := re.FindString(line)
				if Patterns[i].Prefix == prefix {
					if got != sample {
						t.Fatalf("pattern %s found %q in %q, want %q", Patterns[i].Name, got, line, sample)
					}
				} else if got != "" {
					t.Fatalf("pattern %s also matches a %s credential: %q", Patterns[i].Name, prefix, got)
				}
			}
		}
	}
}
