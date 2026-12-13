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
	"flag"
	"slices"
	"testing"
	"time"

	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/controllers"
	"matrspace.com/matrspace/internal/rbac/names"
	"matrspace.com/matrspace/internal/registration/token"
	"matrspace.com/matrspace/internal/scheme"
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
		"no short retention": func(o *Options) {
			o.UnauthenticatedDenialRetention = 0
		},
		"short retention longer than the retention": func(o *Options) {
			o.UnauthenticatedDenialRetention = EnrollmentRetention + time.Second
		},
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

	o, err := options(nil, controllers.DefaultOptions())
	if err != nil || o.KubeSystemUIDs != nil {
		t.Fatalf("without a source: %+v, %v", o.KubeSystemUIDs, err)
	}
	RegisterKubeSystemUIDSource(func(ctrl.Manager) (KubeSystemUIDReader, error) { return staticUID("x"), nil })
	if o, err := options(nil, controllers.DefaultOptions()); err != nil || o.KubeSystemUIDs == nil {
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
	if _, err := options(nil, controllers.DefaultOptions()); err == nil {
		t.Error("a failing source did not fail the setup")
	}
}

// --agent-certificate-validity（matr-controller-manager 的参数，internal/controllers.Options）经登记表的 SetupFunc
// 一直带到 Enrollment 控制器，签出的证书按它定有效期；越界的值让 Manager 起不来，不悄悄退回默认值（批次 1 的
// P1.1b 跟进）。
func TestAgentCertificateValidityFlag(t *testing.T) {
	saved := uidSource
	t.Cleanup(func() { uidSource = saved })
	uidSource = nil

	parse := func(args ...string) controllers.Options {
		t.Helper()
		co := controllers.DefaultOptions()
		fs := flag.NewFlagSet("matr-controller-manager", flag.ContinueOnError)
		co.BindFlags(fs)
		if err := fs.Parse(args); err != nil {
			t.Fatal(err)
		}
		return co
	}
	if o, err := options(nil, parse()); err != nil || o.AgentCertificateValidity != 30*24*time.Hour {
		t.Fatalf("without the flag: validity %s, %v; want the 30-day default", o.AgentCertificateValidity, err)
	}
	for _, bad := range []string{"144h", "2184h"} {
		if _, err := options(nil, parse("--agent-certificate-validity="+bad)); err == nil {
			t.Errorf("--agent-certificate-validity=%s was accepted", bad)
		}
	}

	o, err := options(nil, parse("--agent-certificate-validity=168h"))
	if err != nil || o.AgentCertificateValidity != 7*24*time.Hour {
		t.Fatalf("--agent-certificate-validity=168h: validity %s, %v", o.AgentCertificateValidity, err)
	}
	// 构造 Manager 不连 apiserver（REST 映射是惰性的），只为拿到登记表里的 SetupFunc 用的那个构造函数。
	s, err := scheme.New()
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := ctrl.NewManager(&rest.Config{Host: "https://127.0.0.1:1"}, ctrl.Options{
		Scheme: s, Metrics: metricsserver.Options{BindAddress: "0"}, HealthProbeBindAddress: "0",
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := newEnrollmentReconciler(mgr, o)
	if err != nil {
		t.Fatal(err)
	}
	if r.AgentCertificateValidity != 7*24*time.Hour {
		t.Fatalf("the reconciler got validity %s, want 168h", r.AgentCertificateValidity)
	}

	// 签出的证书按这个有效期：集群没有更短的 certificateValidity 时 NotAfter = 现在 + 7 天。
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	f := newFixture(t, c)
	f.r.AgentCertificateValidity = r.AgentCertificateValidity
	tok, ts := issueToken(t, token.KindJoin, c, f.now.Add(-time.Minute), token.DefaultTTL)
	key := newKey(t)
	e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
	f.create(ts, e)
	if leaf := verifyIssued(t, f, f.reconcile(e), key); !leaf.NotAfter.Equal(f.now.Add(7 * 24 * time.Hour)) {
		t.Fatalf("NotAfter %s, want now + 7d", leaf.NotAfter)
	}
}
