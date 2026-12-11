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
	"testing"
)

// TestHubEpochSpecIsFlat 确认 HubEpochSpec 内嵌的 EpochRef 在线上是平铺的 spec.sequence 与 spec.id
// （RFC 0002 附录 B.8），与 CRD 的 schema 一致。
func TestHubEpochSpecIsFlat(t *testing.T) {
	spec := HubEpochSpec{EpochRef: EpochRef{Sequence: 1794655800, ID: "6c1f4b2e9a7d"}}
	b, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"sequence":1794655800,"id":"6c1f4b2e9a7d"}`
	if string(b) != want {
		t.Fatalf("得到 %s，期望 %s", b, want)
	}
	var back HubEpochSpec
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back != spec {
		t.Fatalf("往返之后不同：%+v", back)
	}
}
