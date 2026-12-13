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

package registration

import (
	"errors"
	"slices"
	"testing"
	"time"

	ctrl "sigs.k8s.io/controller-runtime"

	"matrspace.com/matrspace/internal/controllers"
	"matrspace.com/matrspace/internal/rbac/names"
)

func TestDefaultOptions(t *testing.T) {
	t.Setenv("POD_NAMESPACE", "")
	o := DefaultOptions()
	if o.PlatformNamespace != names.PlatformNamespace || o.AgentCertificateValidity != 30*24*time.Hour {
		t.Fatalf("DefaultOptions = %+v", o)
	}
	if err := o.Validate(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("POD_NAMESPACE", "matr-custom")
	if DefaultOptions().PlatformNamespace != "matr-custom" {
		t.Fatal("POD_NAMESPACE is not the platform namespace")
	}
	for name, mut := range map[string]func(*Options){
		"empty namespace":   func(o *Options) { o.PlatformNamespace = "" },
		"validity too long": func(o *Options) { o.AgentCertificateValidity = 91 * 24 * time.Hour },
		"validity too short": func(o *Options) {
			o.AgentCertificateValidity = 6 * 24 * time.Hour
		},
		"negative workers": func(o *Options) { o.MaxConcurrentReconciles = -1 },
	} {
		o := DefaultOptions()
		mut(&o)
		if o.Validate() == nil {
			t.Errorf("%s: Validate succeeded", name)
		}
	}
}

// 本包在登记表里只占一个名字（登记表的名单由 internal/controllers/all 的测试固定）。
func TestRegisteredOnce(t *testing.T) {
	got := controllers.Registered()
	if !slices.Contains(got, ControllerName) {
		t.Fatalf("%s is not registered: %v", ControllerName, got)
	}
	for _, n := range []string{TokenControllerName, PKIPublisherName, GatewayCertRotatorName} {
		if slices.Contains(got, n) {
			t.Errorf("%s takes its own registry entry", n)
		}
	}
}

func TestKubeSystemUIDSource(t *testing.T) {
	saved := uidSource
	t.Cleanup(func() { uidSource = saved })
	uidSource = nil

	o, err := options(nil)
	if err != nil || o.KubeSystemUIDs != nil {
		t.Fatalf("without a source: %+v, %v", o.KubeSystemUIDs, err)
	}
	RegisterKubeSystemUIDSource(func(ctrl.Manager) (KubeSystemUIDReader, error) { return staticUID("x"), nil })
	if o, err := options(nil); err != nil || o.KubeSystemUIDs == nil {
		t.Fatalf("with a source: %+v, %v", o.KubeSystemUIDs, err)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("a second registration did not panic")
			}
		}()
		RegisterKubeSystemUIDSource(func(ctrl.Manager) (KubeSystemUIDReader, error) { return nil, nil })
	}()
	uidSource = func(ctrl.Manager) (KubeSystemUIDReader, error) { return nil, errors.New("no kubeconfig") }
	if _, err := options(nil); err == nil {
		t.Error("a failing source did not fail the setup")
	}
}
