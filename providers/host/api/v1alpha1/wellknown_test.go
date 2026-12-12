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

package v1alpha1

import (
	"regexp"
	"testing"
)

const goodHostID = "7c1e9a4f-3b2d-4e8a-9f60-2d5c8b1a0e37"

func TestProviderIDRoundTrip(t *testing.T) {
	pid := ProviderIDForHost(goodHostID)
	if pid != "matr-host://"+goodHostID {
		t.Fatalf("ProviderIDForHost = %q", pid)
	}
	got, err := HostIDFromProviderID(pid)
	if err != nil || got != goodHostID {
		t.Fatalf("HostIDFromProviderID(%q) = %q, %v", pid, got, err)
	}
}

func TestHostIDFromProviderIDRejects(t *testing.T) {
	for _, pid := range []string{
		"",
		goodHostID,                         // 没有前缀
		"matr-host://",                     // 没有 ID
		"matr-host:///" + goodHostID,       // 多一个斜线
		"MATR-HOST://" + goodHostID,        // 前缀大小写不同
		"matr-host://" + goodHostID + "/",  // 尾随
		"matr-host://" + goodHostID + "\n", // 换行
		"matr-host://7C1E9A4F-3B2D-4E8A-9F60-2D5C8B1A0E37", // 大写
		"matr-host://7c1e9a4f3b2d4e8a9f602d5c8b1a0e37",     // 没有连字符
		"matr-host://7c1e9a4f-3b2d-4e8a-9f60-2d5c8b1a0e3g", // 非十六进制
		"aws:///us-east-1a/i-0123",
	} {
		if id, err := HostIDFromProviderID(pid); err == nil {
			t.Errorf("HostIDFromProviderID(%q) = %q，期望报错", pid, id)
		}
	}
}

// hostIDPattern 与 CRD 里 hostID、providerID 的模式相同；IsHostID 必须与它一致，Go 一侧的判断才不会放过
// apiserver 会拒绝的值，或反过来。
var hostIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// FuzzHostIDFromProviderID：providerID 也出现在成员集群的 Node 上，是不可信输入。解析成功的必须能原样
// 拼回，且取出的 ID 与 CRD 的模式一致；IsHostID 与 CRD 的模式在任何输入上都一致。
func FuzzHostIDFromProviderID(f *testing.F) {
	for _, s := range []string{
		"matr-host://" + goodHostID, goodHostID, "matr-host://", "matr-host://" + goodHostID + "x",
		"matr-host://7C1E9A4F-3B2D-4E8A-9F60-2D5C8B1A0E37", "matr-host://\x00", "",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if IsHostID(s) != hostIDPattern.MatchString(s) {
			t.Fatalf("IsHostID(%q) = %v，与 CRD 的模式不一致", s, IsHostID(s))
		}
		id, err := HostIDFromProviderID(s)
		if err != nil {
			return
		}
		if !hostIDPattern.MatchString(id) {
			t.Fatalf("从 %q 取出的 %q 不是主机 ID", s, id)
		}
		if ProviderIDForHost(id) != s {
			t.Fatalf("%q 拼不回原样：%q", s, ProviderIDForHost(id))
		}
	})
}
