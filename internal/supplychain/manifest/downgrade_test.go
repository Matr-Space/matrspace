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

package manifest_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/opencontainers/go-digest"

	"matrspace.com/matrspace/internal/supplychain/manifest"
)

func TestCheckDowngrade(t *testing.T) {
	// 实现规格 supplychain §17.1 的顺序，加上决定 K-69 的构建与候选命名：每个都高于前一个。
	order := []string{
		"v0.3.0-alpha.1", "v0.3.0-alpha.1.1", "v0.3.0-alpha.1.12", "v0.3.0-beta.1", "v0.3.0-beta.1.3",
		"v0.3.0-beta.2", "v0.3.0-rc.1", "v0.3.0-rc.1.1", "v0.3.0-rc.2", "v0.3.0", "v0.3.1", "v0.6.0-alpha.1", "v0.6.0",
	}
	for i, hi := range order {
		for j, cand := range order {
			err := manifest.CheckDowngrade(hi, cand)
			switch {
			case j >= i && err != nil:
				t.Errorf("CheckDowngrade(%s, %s) = %v, want ok", hi, cand, err)
			case j < i && !errors.Is(err, manifest.ErrDowngrade):
				t.Errorf("CheckDowngrade(%s, %s) = %v, want ErrDowngrade", hi, cand, err)
			}
		}
	}
	// 没有记录（alpha.1 装的主机）：一律通过。
	if err := manifest.CheckDowngrade("", "v0.3.0-alpha.1"); err != nil {
		t.Fatal(err)
	}
	// 为什么 K-69 不许 dev 命名：它排在 beta.1 之上，装过之后 beta.1 被当作降级。
	if err := manifest.CheckDowngrade("v0.3.0-dev.0", "v0.3.0-beta.1"); !errors.Is(err, manifest.ErrDowngrade) {
		t.Fatalf("dev.0 vs beta.1: %v", err)
	}
	// 写法不对的版本不放行。
	for _, c := range [][2]string{{"", "v0.3"}, {"", "0.3.0"}, {"", "v0.3.0+meta"}, {"v0.3", "v0.3.0"}, {"garbage", "v0.3.0"}} {
		if err := manifest.CheckDowngrade(c[0], c[1]); err == nil || errors.Is(err, manifest.ErrDowngrade) {
			t.Errorf("CheckDowngrade(%q, %q) = %v, want a version error", c[0], c[1], err)
		}
	}
}

func TestStateAccept(t *testing.T) {
	now := time.Date(2027, 2, 1, 10, 0, 0, 500, time.UTC)
	d1, d2, d3 := digest.FromString("1"), digest.FromString("2"), digest.FromString("3")
	var s manifest.State
	s, err := s.Accept("v0.3.0-rc.1", d1, false, now)
	if err != nil || s.HighestVersion != "v0.3.0-rc.1" || s.ManifestDigest != d1 || !s.AcceptedAt.Equal(now.Truncate(time.Second)) {
		t.Fatalf("first accept: %+v %v", s, err)
	}
	s, err = s.Accept("v0.3.0", d2, false, now)
	if err != nil || s.HighestVersion != "v0.3.0" || s.ManifestDigest != d2 {
		t.Fatalf("upgrade: %+v %v", s, err)
	}
	// 重装同一版本。
	if s2, err := s.Accept("v0.3.0", d2, false, now); err != nil || s2 != s {
		t.Fatalf("reinstall: %+v %v", s2, err)
	}
	// 降级：没有放行时拒绝；放行时通过，但最高版本不降。
	if _, err := s.Accept("v0.3.0-rc.1", d1, false, now); !errors.Is(err, manifest.ErrDowngrade) {
		t.Fatalf("downgrade: %v", err)
	}
	s2, err := s.Accept("v0.3.0-rc.1", d1, true, now)
	if err != nil || s2 != s {
		t.Fatalf("allowed downgrade changed the state: %+v %v", s2, err)
	}
	if _, err := s.Accept("v0.3.1", "sha256:bad", false, now); err == nil {
		t.Fatal("bad digest accepted")
	}
	if _, err := s.Accept("v0.3.1", d3, false, now); err != nil {
		t.Fatal(err)
	}
}

func TestStateFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "release-state.json")
	// 没有文件：没有记录。
	s, err := manifest.ReadState(path)
	if err != nil || s != (manifest.State{}) {
		t.Fatalf("missing file: %+v %v", s, err)
	}
	want := manifest.State{HighestVersion: "v0.3.0", ManifestDigest: digest.FromString("m"), AcceptedAt: time.Date(2027, 2, 1, 10, 0, 0, 0, time.UTC)}
	if err := manifest.WriteState(path, want); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("state file mode: %v %v", fi, err)
	}
	got, err := manifest.ReadState(path)
	if err != nil || got != want {
		t.Fatalf("read back: %+v %v", got, err)
	}
	// 覆盖写也是原子的：目录里不留临时文件。
	if err := manifest.WriteState(path, want); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Fatalf("directory = %v", entries)
	}

	corrupt := func(name, content string, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	body := `{"highestVersion":"v0.3.0","manifestDigest":"` + digest.FromString("m").String() + `","acceptedAt":"2027-02-01T10:00:00Z"}`
	cases := map[string]string{
		"empty":          corrupt("empty", "", 0o600),
		"not json":       corrupt("garbage", "{", 0o600),
		"unknown field":  corrupt("unknown", strings.Replace(body, `"acceptedAt"`, `"x":1,"acceptedAt"`, 1), 0o600),
		"trailing data":  corrupt("trailing", body+"{}", 0o600),
		"bad version":    corrupt("version", strings.Replace(body, "v0.3.0", "0.3", 1), 0o600),
		"bad digest":     corrupt("digest", strings.Replace(body, digest.FromString("m").String(), "sha256:x", 1), 0o600),
		"world writable": corrupt("writable", body, 0o666),
		"group writable": corrupt("gwritable", body, 0o620),
		"directory":      filepath.Dir(path),
		"too large":      corrupt("large", body+strings.Repeat(" ", 70<<10), 0o600),
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	cases["symlink"] = link
	for name, p := range cases {
		if _, err := manifest.ReadState(p); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// 记录为空的状态文件（只有零值）可以读。
	ok := corrupt("zero", `{"highestVersion":"","manifestDigest":"","acceptedAt":"0001-01-01T00:00:00Z"}`, 0o600)
	if s, err := manifest.ReadState(ok); err != nil || s.HighestVersion != "" {
		t.Fatalf("zero state: %+v %v", s, err)
	}
}
