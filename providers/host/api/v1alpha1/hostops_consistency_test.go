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
	"os"
	"path/filepath"
	"slices"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/yaml"

	"matrspace.com/matrspace/internal/hostops/preflight"
	"matrspace.com/matrspace/internal/hostops/remedy"
)

// 批次 1 整合的跨项核对：Host 的预检字段（X1-1）与主机上的预检和修复（X1-2，internal/hostops）各写了一份
// 取值。内核不引用本组（depguard 的 kernel 规则），所以比对放在这边的测试里。

// TestAllowedFixesMatchRemedy：Host.spec.preflight.allowedFixes 的枚举与 remedy.FixIDs 是同一个集合
// （生命周期规格 §9.5）。枚举多一项，管理员能授权一项主机上不存在的修复；少一项，主机能修的项授权不了。
func TestAllowedFixesMatchRemedy(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "config", "crd", "bases", "infrastructure.cluster.x-k8s.io_hosts.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var crd apiextensionsv1.CustomResourceDefinition
	if err := yaml.Unmarshal(b, &crd); err != nil {
		t.Fatal(err)
	}
	if len(crd.Spec.Versions) != 1 || crd.Spec.Versions[0].Schema == nil {
		t.Fatalf("hosts CRD: want exactly one version with a schema")
	}
	s := crd.Spec.Versions[0].Schema.OpenAPIV3Schema
	for _, f := range []string{"spec", "preflight", "allowedFixes"} {
		p, ok := s.Properties[f]
		if !ok {
			t.Fatalf("hosts CRD has no field %s", f)
		}
		s = &p
	}
	if s.Items == nil || s.Items.Schema == nil {
		t.Fatal("allowedFixes has no item schema")
	}
	var enum []string
	for _, v := range s.Items.Schema.Enum {
		var id string
		if err := yaml.Unmarshal(v.Raw, &id); err != nil {
			t.Fatal(err)
		}
		enum = append(enum, id)
	}
	fixes := remedy.FixIDs()
	slices.Sort(enum)
	slices.Sort(fixes)
	if !slices.Equal(enum, fixes) {
		t.Errorf("allowedFixes enum %v, remedy.FixIDs %v", enum, fixes)
	}
}

// TestPreflightValuesMatchHostops：预检结果的状态逐一相同；API 的档位都是主机上认得的档位（主机上另有
// matrctl 用的 Upgrade、Hub，不进 Host）。
func TestPreflightValuesMatchHostops(t *testing.T) {
	for _, tc := range []struct {
		api  PreflightStatus
		host preflight.Status
	}{
		{PreflightPass, preflight.StatusPass},
		{PreflightWarn, preflight.StatusWarn},
		{PreflightReject, preflight.StatusReject},
		{PreflightFixable, preflight.StatusFixable},
		{PreflightSkipped, preflight.StatusSkipped},
		{PreflightError, preflight.StatusError},
	} {
		if string(tc.api) != string(tc.host) {
			t.Errorf("status %q here, %q in internal/hostops/preflight", tc.api, tc.host)
		}
	}
	for _, tc := range []struct {
		api  PreflightProfile
		host preflight.Profile
	}{
		{PreflightProfileInstall, preflight.ProfileInstall},
		{PreflightProfileControlPlane, preflight.ProfileControlPlane},
		{PreflightProfileGPU, preflight.ProfileGPU},
	} {
		if string(tc.api) != string(tc.host) {
			t.Errorf("profile %q here, %q in internal/hostops/preflight", tc.api, tc.host)
		}
	}
}
