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
	"reflect"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
)

// TestAddToScheme 确认本组的类型都能注册进 runtime.Scheme，GVK 正确，且没有漏测的类型。
func TestAddToScheme(t *testing.T) {
	const wantGroupVersion = "infrastructure.cluster.x-k8s.io/v1alpha1"
	if got := GroupVersion.String(); got != wantGroupVersion {
		t.Fatalf("GroupVersion = %q，期望 %q", got, wantGroupVersion)
	}

	s := runtime.NewScheme()
	if err := AddToScheme(s); err != nil {
		t.Fatalf("AddToScheme 失败：%v", err)
	}

	objects := map[string]runtime.Object{
		"Host":                        &Host{},
		"HostList":                    &HostList{},
		"HostPool":                    &HostPool{},
		"HostPoolList":                &HostPoolList{},
		"HostAction":                  &HostAction{},
		"HostActionList":              &HostActionList{},
		"HostCluster":                 &HostCluster{},
		"HostClusterList":             &HostClusterList{},
		"HostClusterTemplate":         &HostClusterTemplate{},
		"HostClusterTemplateList":     &HostClusterTemplateList{},
		"HostMachine":                 &HostMachine{},
		"HostMachineList":             &HostMachineList{},
		"HostMachineTemplate":         &HostMachineTemplate{},
		"HostMachineTemplateList":     &HostMachineTemplateList{},
		"HostRemediation":             &HostRemediation{},
		"HostRemediationList":         &HostRemediationList{},
		"HostRemediationTemplate":     &HostRemediationTemplate{},
		"HostRemediationTemplateList": &HostRemediationTemplateList{},
		"HostTask":                    &HostTask{},
		"HostTaskList":                &HostTaskList{},
	}

	for kind, obj := range objects {
		gvks, _, err := s.ObjectKinds(obj)
		if err != nil {
			t.Errorf("%s 没有注册：%v", kind, err)
			continue
		}
		want := GroupVersion.WithKind(kind)
		if len(gvks) != 1 || gvks[0] != want {
			t.Errorf("%s 的 GVK = %v，期望 %v", kind, gvks, want)
		}
		if copied := obj.DeepCopyObject(); !reflect.DeepEqual(copied, obj) {
			t.Errorf("%s 的 DeepCopyObject 结果与原对象不同", kind)
		}
	}

	// 本包注册的类型都要出现在上表里，新增类型时同步加进来。
	// addGroupVersion 注册的公共类型（ListOptions 等）不属于本包，跳过。
	pkgPath := reflect.TypeFor[Host]().PkgPath()
	for kind, typ := range s.KnownTypes(GroupVersion) {
		if typ.PkgPath() != pkgPath {
			continue
		}
		if _, ok := objects[kind]; !ok {
			t.Errorf("%s 已注册进 Scheme，但不在本测试的清单里", kind)
		}
	}
}
