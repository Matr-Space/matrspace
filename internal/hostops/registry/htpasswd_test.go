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

package registry

import (
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

const (
	pwImport = "import-password-0123456789abcdef"
	pwReader = "reader-password-0123456789abcdef"
)

// TestHtpasswd：每个用户一行，bcrypt cost 10，口令验得过、别的口令验不过（supplychain §17.1）。
func TestHtpasswd(t *testing.T) {
	data, err := Htpasswd([]Credential{{ImportUser, pwImport}, {ReaderUser, pwReader}})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], ImportUser+":$2a$10$") || !strings.HasPrefix(lines[1], ReaderUser+":$2a$10$") {
		t.Fatalf("htpasswd = %q", data)
	}
	for _, l := range lines {
		_, hash, _ := strings.Cut(l, ":")
		if cost, err := bcrypt.Cost([]byte(hash)); err != nil || cost != BcryptCost {
			t.Errorf("cost of %q = %d, %v", l, cost, err)
		}
	}
	if !VerifyHtpasswd(data, ImportUser, pwImport) || !VerifyHtpasswd(data, ReaderUser, pwReader) {
		t.Error("passwords do not verify")
	}
	if VerifyHtpasswd(data, ReaderUser, pwImport) || VerifyHtpasswd(data, "nobody", pwImport) {
		t.Error("a wrong password or user verifies")
	}
}

// TestRenderHtpasswdKeepsLines：口令没变的用户沿用原来那一行（文件不变，安装时不必重启）；口令变了的重新哈希；
// 不在名单里的用户被去掉。
func TestRenderHtpasswdKeepsLines(t *testing.T) {
	first, err := Htpasswd([]Credential{{ImportUser, pwImport}, {ReaderUser, pwReader}})
	if err != nil {
		t.Fatal(err)
	}
	again, err := renderHtpasswd([]Credential{{ImportUser, pwImport}, {ReaderUser, pwReader}}, first)
	if err != nil || string(again) != string(first) {
		t.Fatalf("unchanged credentials changed the file: %v\n%s\n%s", err, first, again)
	}

	withStranger := append([]byte("intruder:$2a$10$abcdefghijklmnopqrstuuOVE3Sq3n7v3nZpJfAKVqJ7f8D7HnF6\n"), first...)
	rotated := "rotated-password-0123456789abcde"
	next, err := renderHtpasswd([]Credential{{ImportUser, pwImport}, {ReaderUser, rotated}}, withStranger)
	if err != nil {
		t.Fatal(err)
	}
	old, cur := ParseHtpasswd(first), ParseHtpasswd(next)
	if cur[ImportUser] != old[ImportUser] {
		t.Error("the unchanged user's line was re-hashed")
	}
	if cur[ReaderUser] == old[ReaderUser] || !VerifyHtpasswd(next, ReaderUser, rotated) {
		t.Error("the rotated password was not re-hashed")
	}
	if _, ok := cur["intruder"]; ok || len(cur) != 2 {
		t.Errorf("users = %v", cur)
	}
}

func TestHtpasswdRejects(t *testing.T) {
	cases := []struct {
		name  string
		creds []Credential
		want  string
	}{
		{"none", nil, "no users"},
		{"colon in name", []Credential{{"a:b", pwImport}}, "invalid username"},
		{"uppercase name", []Credential{{"Matr", pwImport}}, "invalid username"},
		{"duplicate", []Credential{{ImportUser, pwImport}, {ImportUser, pwReader}}, "duplicate"},
		{"short password", []Credential{{ImportUser, "short"}}, "length"},
		{"long password", []Credential{{ImportUser, strings.Repeat("a", 73)}}, "length"},
		{"space", []Credential{{ImportUser, "password with spaces 0123"}}, "printable"},
		{"colon", []Credential{{ImportUser, "password:with:colons:0123"}}, "printable"},
		{"newline", []Credential{{ImportUser, "password-with-newline\n0123"}}, "printable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Htpasswd(tc.creds)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestGeneratePassword(t *testing.T) {
	seen := map[string]bool{}
	for range 20 {
		p, err := GeneratePassword()
		if err != nil {
			t.Fatal(err)
		}
		if len(p) != 43 || CheckPassword(p) != nil || seen[p] {
			t.Fatalf("generated password %q (len %d) invalid or repeated", p, len(p))
		}
		seen[p] = true
	}
}

func TestParseHtpasswd(t *testing.T) {
	got := ParseHtpasswd([]byte("a:hash1\r\nno-colon\nb:hash:with:colons\n\n"))
	if len(got) != 2 || got["a"] != "hash1" || got["b"] != "hash:with:colons" {
		t.Errorf("ParseHtpasswd = %v", got)
	}
	if VerifyHtpasswd([]byte("a:{SHA}plain\n"), "a", "plain") {
		t.Error("a non-bcrypt entry verified")
	}
}
