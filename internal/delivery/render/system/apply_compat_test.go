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

package system

import (
	"errors"
	"slices"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/agent/apply"
	"matrspace.com/matrspace/internal/delivery/content"
	"matrspace.com/matrspace/internal/delivery/render/tenant"
)

// TestRenderedContentPassesApplier 是批次 1 整合的跨项核对：系统类渲染器（P1.4）的每个 BundleDeployment 经
// 生成内容的编解码（P1.4 content）到达 agent 后，应用器（P1.5）的内容核对 apply.ValidateContent 要接受它，
// 而且整理之后对象不少、归属标签等于 BD 名。三处各有自己的白名单与规则：渲染器多出一种应用器不认的种类，
// 或者带上应用器拒绝的字段，成员集群上整个 BD 都不应用，单元测试各自都发现不了。
func TestRenderedContentPassesApplier(t *testing.T) {
	for _, p := range []tenant.Profile{tenant.ProfileFull, tenant.ProfileHub} {
		t.Run(string(p), func(t *testing.T) {
			out, err := Render(fixtureInput(t, p))
			if err != nil {
				t.Fatal(err)
			}
			for _, bd := range slices.Sorted(func(yield func(string) bool) {
				for k := range out {
					if !yield(k) {
						return
					}
				}
			}) {
				objs := roundTrip(t, out[bd])
				got, owner, err := apply.ValidateContent(deliveryv1alpha1.BundleClassSystem, bd, objs)
				if err != nil {
					t.Errorf("%s: the applier rejects the rendered content: %v", bd, err)
					continue
				}
				if owner != bd {
					t.Errorf("%s: owner %q, want the bundle deployment name", bd, owner)
				}
				if len(got) != len(objs) {
					t.Errorf("%s: the applier kept %d of %d objects", bd, len(got), len(objs))
				}
				for _, u := range got {
					if l := u.GetLabels()[deliveryv1alpha1.LabelOwner]; l != bd {
						t.Errorf("%s: %s/%s carries owner label %q", bd, u.GetKind(), u.GetName(), l)
					}
				}
			}
		})
	}
}

// roundTrip 把对象编码成生成内容再解码，得到 agent 看到的对象。
func roundTrip(t testing.TB, objs []*unstructured.Unstructured) []*unstructured.Unstructured {
	t.Helper()
	enc, err := content.Encode(objs)
	if err != nil {
		t.Fatal(err)
	}
	got, err := content.Decode(enc.Source(), func(name string) ([]byte, error) {
		for _, p := range enc.Parts {
			if p.Name == name {
				return p.Data, nil
			}
		}
		return nil, errors.New("missing part")
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}
