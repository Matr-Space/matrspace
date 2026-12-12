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
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// problemReasonRE 是 Reason 字段的 CRD 格式。常量与生成的 CRD 一致由 internal/controllers/crds 的测试核对，
// 那里还在真实的 apiserver 上写入 NewBundleProblem 的结果。
var problemReasonRE = regexp.MustCompile(BundleProblemReasonPattern)

// checkProblem 核对一条问题满足 CRD 的规则：reason 非空、不超长、合格式；message 按字符数（apiserver 的
// maxLength 这样数）不超长。
func checkProblem(t testing.TB, p BundleProblem) {
	t.Helper()
	if n := len(p.Reason); n < 1 || n > BundleProblemReasonMaxLength || !problemReasonRE.MatchString(p.Reason) {
		t.Fatalf("reason %q 过不了 CRD 校验", p.Reason)
	}
	if n := utf8.RuneCountInString(p.Message); n > BundleProblemMessageMaxLength {
		t.Fatalf("message 有 %d 个字符，超过 %d", n, BundleProblemMessageMaxLength)
	}
}

func TestNewBundleProblem(t *testing.T) {
	max64 := "A" + strings.Repeat("b", BundleProblemReasonMaxLength-1)
	cases := []struct {
		name       string
		reason     string
		message    string
		wantReason string
		wantMsg    string
	}{
		{"target reason", TargetReasonIncompatibleKubernetesVersion, "1.35.4 does not satisfy >=1.36.0-0",
			TargetReasonIncompatibleKubernetesVersion, "1.35.4 does not satisfy >=1.36.0-0"},
		{"agent reason", ReasonSignatureInvalid, "", ReasonSignatureInvalid, ""},
		{"reason from a newer agent", "SomeFutureReason", "", "SomeFutureReason", ""},
		{"replacement itself", BundleProblemReasonUnknown, "", BundleProblemReasonUnknown, ""},
		{"single letter", "X", "", "X", ""},
		{"comma, colon and underscore", "A_b,C:d_", "", "A_b,C:d_", ""},
		{"64 characters", max64, "", max64, ""},
		{"65 characters", max64 + "c", "", BundleProblemReasonUnknown, ""},
		{"1024 characters", strings.Repeat("Reason", 170) + "Okay", "", BundleProblemReasonUnknown, ""},
		{"empty", "", "", BundleProblemReasonUnknown, ""},
		{"space", "not camel", "", BundleProblemReasonUnknown, ""},
		{"leading digit", "1Reason", "", BundleProblemReasonUnknown, ""},
		{"leading underscore", "_Reason", "", BundleProblemReasonUnknown, ""},
		{"trailing colon", "Reason:", "", BundleProblemReasonUnknown, ""},
		{"trailing comma", "Reason,", "", BundleProblemReasonUnknown, ""},
		{"non-ASCII letter", "Grün", "", BundleProblemReasonUnknown, ""},
		{"newline", "Reason\nInjected", "", BundleProblemReasonUnknown, ""},

		{"256 characters", "R", strings.Repeat("m", 256), "R", strings.Repeat("m", 256)},
		{"257 characters", "R", strings.Repeat("m", 257), "R", strings.Repeat("m", 255) + "…"},
		{"256 CJK characters", "R", strings.Repeat("中", 256), "R", strings.Repeat("中", 256)},
		{"32768 CJK characters", "R", strings.Repeat("中", 32768), "R", strings.Repeat("中", 255) + "…"},
		{"invalid UTF-8", "R", strings.Repeat("\xff", 300), "R", strings.Repeat("\xff", 255) + "…"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := NewBundleProblem("edge-1", BundleProblemFailed, tc.reason, tc.message)
			if p.Cluster != "edge-1" || p.State != BundleProblemFailed {
				t.Fatalf("cluster 与 state 应原样保留：%+v", p)
			}
			if p.Reason != tc.wantReason {
				t.Errorf("reason = %q，期望 %q", p.Reason, tc.wantReason)
			}
			if p.Message != tc.wantMsg {
				t.Errorf("message 有 %d 个字符，期望 %d 个：%q", utf8.RuneCountInString(p.Message), utf8.RuneCountInString(tc.wantMsg), p.Message)
			}
			checkProblem(t, p)
		})
	}
}

// FuzzNewBundleProblem 把任意的 agent 原因与消息喂给 NewBundleProblem：结果必须过得了 CRD 的规则（经 JSON
// 编解码、非法 UTF-8 各换成一个 U+FFFD 之后也一样）；validProblemReason 与 CRD 的格式等价，合规的原因与
// 不超长的消息原样保留；对结果再整理一次不再变化。
func FuzzNewBundleProblem(f *testing.F) {
	f.Add("SignatureInvalid", "chart signature does not verify")
	f.Add("", "")
	f.Add(strings.Repeat("A", 65), strings.Repeat("中", 257))
	f.Add("Reason:", "\xff\xfe")
	f.Add("A,b:C_", strings.Repeat("x", 256))
	f.Fuzz(func(t *testing.T, reason, message string) {
		p := NewBundleProblem("c", BundleProblemHeld, reason, message)
		checkProblem(t, p)

		b, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		var decoded BundleProblem
		if err := json.Unmarshal(b, &decoded); err != nil {
			t.Fatal(err)
		}
		checkProblem(t, decoded)

		valid := len(reason) >= 1 && len(reason) <= BundleProblemReasonMaxLength && problemReasonRE.MatchString(reason)
		if validProblemReason(reason) != valid {
			t.Fatalf("validProblemReason(%q) = %v，CRD 的规则给出 %v", reason, !valid, valid)
		}
		if valid && p.Reason != reason {
			t.Fatalf("合规的 reason %q 被换成了 %q", reason, p.Reason)
		}
		if utf8.RuneCountInString(message) <= BundleProblemMessageMaxLength && p.Message != message {
			t.Fatalf("不超长的消息被改了：%q → %q", message, p.Message)
		}
		if again := NewBundleProblem(p.Cluster, p.State, p.Reason, p.Message); again != p {
			t.Fatalf("再整理一次结果变了：%+v → %+v", p, again)
		}
	})
}
