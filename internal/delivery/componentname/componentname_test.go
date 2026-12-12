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

package componentname

import (
	"errors"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/util/validation"
)

func TestValidateName(t *testing.T) {
	for _, tc := range []struct {
		name string
		ok   bool
	}{
		{"e2e-probe", true},
		{"gpu", true},
		{"a", true},
		{strings.Repeat("a", MaxNameLength), true},
		{strings.Repeat("a", MaxNameLength+1), false},
		{"", false},
		{"Gpu", false},
		{"-gpu", false},
		{"gpu-", false},
		{"gpu.x", false},
		{"observability-cluster", false},
		{"gpu_x", false},
	} {
		err := ValidateName(tc.name)
		if (err == nil) != tc.ok {
			t.Errorf("ValidateName(%q) = %v, want ok=%v", tc.name, err, tc.ok)
		}
		if err != nil && !errors.Is(err, ErrInvalidName) {
			t.Errorf("ValidateName(%q) error %v is not ErrInvalidName", tc.name, err)
		}
	}
}

func TestRelease(t *testing.T) {
	for _, tc := range []struct {
		bundle  string
		side    Side
		onHub   bool
		release string
		ns      string
		err     error
	}{
		{"e2e-probe", SideCluster, false, "e2e-probe-cluster", "matr-ext-e2e-probe", nil},
		{"e2e-probe", SideCluster, true, "e2e-probe-cluster", "matr-ext-e2e-probe-cluster", nil},
		{"e2e-probe-hub", SideHub, true, "e2e-probe-hub", "matr-ext-e2e-probe-hub", nil},
		{"observability", SideHub, false, "", "", ErrReleaseIdentity},
		{"observability", Side("both"), true, "", "", ErrReleaseIdentity},
		{"bad_name", SideCluster, false, "", "", ErrInvalidName},
	} {
		id, err := Release(tc.bundle, tc.side, tc.onHub)
		if tc.err != nil {
			if !errors.Is(err, tc.err) {
				t.Errorf("Release(%q, %q, %v) error = %v, want %v", tc.bundle, tc.side, tc.onHub, err, tc.err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("Release(%q, %q, %v): %v", tc.bundle, tc.side, tc.onHub, err)
		}
		if id.Release != tc.release || id.Namespace != tc.ns || id.Bundle != tc.bundle || id.Side != tc.side {
			t.Errorf("Release(%q, %q, %v) = %+v, want release %q ns %q", tc.bundle, tc.side, tc.onHub, id, tc.release, tc.ns)
		}
	}
}

func TestCheckRelease(t *testing.T) {
	for _, tc := range []struct {
		desc    string
		bundle  string
		release string
		ns      string
		onHub   bool
		side    Side
		ok      bool
	}{
		{"member, cluster side", "gpu", "gpu-cluster", "matr-ext-gpu", false, SideCluster, true},
		{"member, hub namespace form", "gpu", "gpu-cluster", "matr-ext-gpu-cluster", false, "", false},
		{"member, hub-side release", "gpu", "gpu", "matr-ext-gpu", false, "", false},
		{"member, kube-system", "gpu", "gpu-cluster", "kube-system", false, "", false},
		{"member, foreign release name", "gpu", "other-cluster", "matr-ext-gpu", false, "", false},
		{"hub, member side", "gpu", "gpu-cluster", "matr-ext-gpu-cluster", true, SideCluster, true},
		{"hub, hub side", "observability", "observability", "matr-ext-observability", true, SideHub, true},
		{"hub, member namespace with -cluster release", "gpu", "gpu-cluster", "matr-ext-gpu", true, "", false},
		{"hub, hub release in -cluster namespace", "gpu", "gpu", "matr-ext-gpu-cluster", true, "", false},
		{"hub, other bundle's namespace", "gpu", "gpu", "matr-ext-observability", true, "", false},
		{"invalid bundle", "Gpu", "Gpu-cluster", "matr-ext-Gpu", false, "", false},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			side, err := CheckRelease(tc.bundle, tc.release, tc.ns, tc.onHub)
			if tc.ok {
				if err != nil || side != tc.side {
					t.Fatalf("CheckRelease = (%q, %v), want (%q, nil)", side, err, tc.side)
				}
				return
			}
			if err == nil {
				t.Fatalf("CheckRelease = (%q, nil), want an error", side)
			}
			if !errors.Is(err, ErrReleaseIdentity) && !errors.Is(err, ErrInvalidName) {
				t.Fatalf("CheckRelease error %v is neither ErrReleaseIdentity nor ErrInvalidName", err)
			}
		})
	}
}

func TestBDName(t *testing.T) {
	if got := BDName("gpu"); got != "component.gpu" {
		t.Fatalf("BDName = %q", got)
	}
	for _, tc := range []struct {
		name, bundle string
		ok           bool
	}{
		{"component.gpu", "gpu", true},
		{"component.e2e-probe", "e2e-probe", true},
		{"component.", "", false},
		{"system.gpu", "", false},
		{"component.gpu.x", "", false},
		{"component.obs-cluster", "", false},
		{"Component.gpu", "", false},
	} {
		b, err := BundleFromBD(tc.name)
		if (err == nil) != tc.ok || b != tc.bundle {
			t.Errorf("BundleFromBD(%q) = (%q, %v), want (%q, ok=%v)", tc.name, b, err, tc.bundle, tc.ok)
		}
	}
}

func TestValuesSecretName(t *testing.T) {
	d := "sha256:5b0e2a91c3d4" + strings.Repeat("0", 52)
	got, err := ValuesSecretName("e2e-probe", d)
	if err != nil || got != "bdv-e2e-probe-5b0e2a91c3d4" {
		t.Fatalf("ValuesSecretName = (%q, %v)", got, err)
	}
	if err := CheckValuesSecret("e2e-probe", d, got); err != nil {
		t.Fatalf("CheckValuesSecret: %v", err)
	}
	for _, bad := range []string{"bdv-e2e-probe-5b0e2a91c3d5", "bdv-other-5b0e2a91c3d4", "matr-registry", ""} {
		if err := CheckValuesSecret("e2e-probe", d, bad); !errors.Is(err, ErrInvalidName) {
			t.Errorf("CheckValuesSecret(%q) = %v, want ErrInvalidName", bad, err)
		}
	}
	for _, bad := range []string{"sha256:XYZ", "sha512:" + strings.Repeat("0", 64), strings.Repeat("0", 64)} {
		if _, err := ValuesSecretName("e2e-probe", bad); !errors.Is(err, ErrInvalidName) {
			t.Errorf("ValuesSecretName(%q) = %v, want ErrInvalidName", bad, err)
		}
	}
}

// TestDerivedNamesFitKubernetesLimits 对最长的 Bundle 名核对推出的名字都在 Kubernetes 与 Helm 的限制之内。
func TestDerivedNamesFitKubernetesLimits(t *testing.T) {
	b := strings.Repeat("a", MaxNameLength-1) + "b"
	for _, onHub := range []bool{false, true} {
		for _, side := range []Side{SideCluster, SideHub} {
			id, err := Release(b, side, onHub)
			if err != nil {
				continue
			}
			if errs := validation.IsDNS1123Label(id.Namespace); len(errs) > 0 {
				t.Errorf("namespace %q: %v", id.Namespace, errs)
			}
			// Helm 的 release 名上限是 53 个字符（chartutil.ValidateReleaseName）。
			if len(id.Release) > 53 || !dnsLabelRE.MatchString(id.Release) {
				t.Errorf("release %q exceeds Helm's limits", id.Release)
			}
		}
	}
	if errs := validation.IsValidLabelValue(BDName(b)); len(errs) > 0 {
		t.Errorf("owner label value %q: %v", BDName(b), errs)
	}
	name, err := ValuesSecretName(b, "sha256:"+strings.Repeat("f", 64))
	if err != nil {
		t.Fatal(err)
	}
	if errs := validation.IsDNS1123Subdomain(name); len(errs) > 0 {
		t.Errorf("values secret %q: %v", name, errs)
	}
}

// FuzzCheckRelease：release 与命名空间来自 hub 写的 BundleDeployment，是不可信输入。不变式：接受的组合
// 一定等于 Release 对同一侧算出的身份，所以命名空间一定以 matr-ext-<名> 开头。
func FuzzCheckRelease(f *testing.F) {
	f.Add("component.gpu", "gpu-cluster", "matr-ext-gpu", false)
	f.Add("component.gpu", "gpu", "matr-ext-gpu", true)
	f.Add("component.e2e-probe", "e2e-probe-cluster", "matr-ext-e2e-probe-cluster", true)
	f.Add("component.x", "x-cluster", "kube-system", false)
	f.Add("component.", "", "", true)
	f.Fuzz(func(t *testing.T, bd, release, ns string, onHub bool) {
		b, err := BundleFromBD(bd)
		if err != nil {
			return
		}
		side, err := CheckRelease(b, release, ns, onHub)
		if err != nil {
			return
		}
		id, err := Release(b, side, onHub)
		if err != nil {
			t.Fatalf("accepted (%q, %q) but Release(%q, %q, %v) fails: %v", release, ns, b, side, onHub, err)
		}
		if id.Release != release || id.Namespace != ns {
			t.Fatalf("accepted (%q, %q), Release gives (%q, %q)", release, ns, id.Release, id.Namespace)
		}
		if !strings.HasPrefix(ns, NamespacePrefix+b) {
			t.Fatalf("accepted namespace %q outside %s%s", ns, NamespacePrefix, b)
		}
		if side == SideHub && !onHub {
			t.Fatalf("accepted a hub-side release on a member cluster")
		}
	})
}
