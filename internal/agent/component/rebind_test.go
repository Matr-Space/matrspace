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

package component

import (
	"slices"
	"testing"
)

// TestTrustedAfter（复核 S13 的复核）：一次 Helm 动作之后只认读回的记录里动作之前就可信的与 Helm 在动作里写下的；
// 动作之前没有可信的记录时无从区分、全部记下；交集为空时不能落成“空”（空表示不核对）。
func TestTrustedAfter(t *testing.T) {
	for _, tc := range []struct {
		desc                   string
		digests, before, wrote []string
		want                   []string
	}{
		{desc: "first install: everything read back", digests: []string{"b", "a"}, want: []string{"b", "a"}},
		{desc: "after a read failure: everything read back", digests: []string{"x"}, wrote: []string{"y"}, want: []string{"x"}},
		{desc: "upgrade", digests: []string{"a", "b", "c"}, before: []string{"a", "b"}, wrote: []string{"c"}, want: []string{"a", "b", "c"}},
		{desc: "pruned records drop out", digests: []string{"b", "c"}, before: []string{"a", "b"}, wrote: []string{"c"}, want: []string{"b", "c"}},
		{desc: "a record planted during the action", digests: []string{"a", "c", "evil"}, before: []string{"a"}, wrote: []string{"c"}, want: []string{"a", "c"}},
		{desc: "duplicates collapse", digests: []string{"a", "a", "c"}, before: []string{"a"}, wrote: []string{"c", "c"}, want: []string{"a", "c"}},
		{
			desc:    "only planted records left: fail closed",
			digests: []string{"evil"}, before: []string{"a"}, wrote: []string{"c"},
			want: []string{"a", "c"},
		},
		{desc: "nothing read back", before: []string{"a"}, wrote: []string{"c"}},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			got := trustedAfter(tc.digests, tc.before, tc.wrote)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("trustedAfter(%v, %v, %v) = %v, want %v", tc.digests, tc.before, tc.wrote, got, tc.want)
			}
			if len(tc.digests) > 0 && len(got) == 0 {
				t.Fatal("records were read back, but nothing is trusted: the next action would not check them")
			}
		})
	}
}
