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

package version

import (
	"runtime"
	"strings"
	"testing"
)

// 测试会改包级变量，所以不并行。
func withVars(t *testing.T, v, commit, date string) {
	t.Helper()
	oldV, oldC, oldD := gitVersion, gitCommit, buildDate
	gitVersion, gitCommit, buildDate = v, commit, date
	t.Cleanup(func() {
		gitVersion, gitCommit, buildDate = oldV, oldC, oldD
	})
}

func TestGetDefaults(t *testing.T) {
	withVars(t, DefaultVersion, Unknown, Unknown)

	info := Get()
	if info.GitVersion != DefaultVersion {
		t.Errorf("GitVersion = %q，期望 %q", info.GitVersion, DefaultVersion)
	}
	// 测试二进制不带 vcs.revision（go test 不写入），所以提交是 unknown。
	if info.GitCommit != Unknown {
		t.Errorf("GitCommit = %q，期望 %q", info.GitCommit, Unknown)
	}
	if info.BuildDate != Unknown {
		t.Errorf("BuildDate = %q，期望 %q", info.BuildDate, Unknown)
	}
	if info.GoVersion != runtime.Version() {
		t.Errorf("GoVersion = %q，期望 %q", info.GoVersion, runtime.Version())
	}
	if want := runtime.GOOS + "/" + runtime.GOARCH; info.Platform != want {
		t.Errorf("Platform = %q，期望 %q", info.Platform, want)
	}
}

func TestInjectedValuesWin(t *testing.T) {
	withVars(t, "v0.3.0", "abc1234", "2026-11-14T00:00:00Z")

	info := Get()
	if info.GitVersion != "v0.3.0" {
		t.Errorf("注入的版本没有生效，得到 %q", info.GitVersion)
	}
	if info.GitCommit != "abc1234" || info.BuildDate != "2026-11-14T00:00:00Z" {
		t.Errorf("注入的提交或构建时间没有生效：%+v", info)
	}
}

func TestPrint(t *testing.T) {
	withVars(t, "v0.3.0", "abc1234", "2026-11-14T00:00:00Z")

	out := Print("matrctl")
	for _, want := range []string{"matrctl", "v0.3.0", "abc1234", "2026-11-14T00:00:00Z"} {
		if !strings.Contains(out, want) {
			t.Errorf("Print() = %q，缺少 %q", out, want)
		}
	}
}
