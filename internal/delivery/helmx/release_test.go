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

package helmx

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"helm.sh/helm/v4/pkg/chart/common"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/kube"
	rcommon "helm.sh/helm/v4/pkg/release/common"
	release "helm.sh/helm/v4/pkg/release/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
)

func TestManagedFieldsManagerIsFixed(t *testing.T) {
	if kube.ManagedFieldsManager != FieldManagerHelm {
		t.Fatalf("kube.ManagedFieldsManager = %q, want %q (decision X3-D7)", kube.ManagedFieldsManager, FieldManagerHelm)
	}
}

func TestOptionsTimeout(t *testing.T) {
	for _, tc := range []struct {
		in   time.Duration
		want time.Duration
		ok   bool
	}{
		{0, DefaultTimeout, true},
		{2 * time.Minute, 2 * time.Minute, true},
		{MaxTimeout, MaxTimeout, true},
		{MaxTimeout + time.Second, 0, false},
		{-time.Second, 0, false},
	} {
		got, err := Options{Timeout: tc.in}.timeout()
		if (err == nil) != tc.ok || got != tc.want {
			t.Errorf("timeout(%s) = (%s, %v), want (%s, ok=%v)", tc.in, got, err, tc.want, tc.ok)
		}
	}
	if (Options{}).wait() != kube.StatusWatcherStrategy {
		t.Error("default wait strategy is not the kstatus watcher")
	}
}

func TestPendingError(t *testing.T) {
	r := Release{Extension: "gpu", Name: "gpu-cluster", Namespace: "matr-ext-gpu"}
	for st, pending := range map[rcommon.Status]bool{
		rcommon.StatusPendingInstall:  true,
		rcommon.StatusPendingUpgrade:  true,
		rcommon.StatusPendingRollback: true,
		rcommon.StatusUninstalling:    true,
		rcommon.StatusDeployed:        false,
		rcommon.StatusFailed:          false,
		rcommon.StatusSuperseded:      false,
		rcommon.StatusUninstalled:     false,
	} {
		err := pendingError(r, &release.Release{Name: r.Name, Version: 3, Info: &release.Info{Status: st}})
		if (err != nil) != pending {
			t.Errorf("status %s: pendingError = %v, want pending=%v", st, err, pending)
			continue
		}
		if err != nil {
			if ReasonOf(err) != ReasonHelmPending {
				t.Errorf("status %s: reason %q", st, ReasonOf(err))
			}
			// 消息要点名 release 与恢复命令（决定 X3-D12）。
			for _, s := range []string{"matr-ext-gpu/gpu-cluster", "helm rollback gpu-cluster -n matr-ext-gpu", "helm uninstall"} {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("status %s: message %q lacks %q", st, err, s)
				}
			}
		}
	}
	if pendingError(r, nil) != nil {
		t.Error("no release reported as pending")
	}
}

func TestReleaseValidate(t *testing.T) {
	for _, tc := range []struct {
		r  Release
		ok bool
	}{
		{Release{Extension: "gpu", Name: "gpu-cluster", Namespace: "matr-ext-gpu"}, true},
		{Release{Extension: "gpu", Name: "gpu-cluster", Namespace: "matr-ext-gpu", PodSecurity: "privileged"}, true},
		{Release{Extension: "gpu", Name: "gpu-cluster", Namespace: "kube-system"}, false},
		{Release{Extension: "gpu", Name: "gpu-cluster", Namespace: "matr-ext-"}, false},
		{Release{Extension: "gpu", Name: "", Namespace: "matr-ext-gpu"}, false},
		{Release{Extension: "Gpu", Name: "x", Namespace: "matr-ext-gpu"}, false},
		{Release{Extension: "gpu", Name: "gpu-cluster", Namespace: "matr-ext-gpu", PodSecurity: "none"}, false},
	} {
		if err := tc.r.validate(); (err == nil) != tc.ok {
			t.Errorf("%+v: validate = %v, want ok=%v", tc.r, err, tc.ok)
		}
	}
}

func TestInstallOrUpgradeRejectsBadChartsBeforeTouchingTheCluster(t *testing.T) {
	r := Release{Extension: "gpu", Name: "gpu-cluster", Namespace: "matr-ext-gpu"}
	o := Options{Config: func(context.Context) (*rest.Config, error) {
		t.Fatal("the cluster was contacted")
		return nil, nil
	}}
	for _, ch := range []*chart.Chart{nil, {}, {Metadata: &chart.Metadata{APIVersion: chart.APIVersionV1, Name: "x", Version: "1.0.0"}}} {
		_, err := InstallOrUpgrade(context.Background(), r, ch, nil, o)
		if ReasonOf(err) != ReasonChartInvalid {
			t.Errorf("chart %+v: error = %v, want %s", ch, err, ReasonChartInvalid)
		}
	}
	ok := &chart.Chart{Metadata: &chart.Metadata{APIVersion: chart.APIVersionV2, Name: "x", Version: "1.0.0"}, Templates: []*common.File{}}
	if _, err := InstallOrUpgrade(context.Background(), r, ok, nil, Options{Timeout: time.Hour, Config: o.Config}); err == nil {
		t.Error("a timeout above the maximum was accepted")
	}
}

func TestManifestObjects(t *testing.T) {
	manifest := `---
# Source: e2e-probe/templates/rbac.yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: r
---
# Source: e2e-probe/templates/cm.yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: c
  namespace: matr-ext-e2e-probe
---
# Source: e2e-probe/templates/empty.yaml
---
apiVersion: e2e.matrspace.com/v1alpha1
kind: Probe
metadata:
  name: p
`
	refs, err := ManifestObjects(manifest)
	if err != nil {
		t.Fatal(err)
	}
	want := []ObjectRef{
		{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRole", Name: "r"},
		{APIVersion: "v1", Kind: "ConfigMap", Namespace: "matr-ext-e2e-probe", Name: "c"},
		{APIVersion: "e2e.matrspace.com/v1alpha1", Kind: "Probe", Name: "p"},
	}
	if len(refs) != len(want) {
		t.Fatalf("refs = %v", refs)
	}
	for i := range want {
		if refs[i] != want[i] {
			t.Errorf("ref %d = %+v, want %+v", i, refs[i], want[i])
		}
	}
	if _, err := ManifestObjects("apiVersion: v1\nkind: [\n"); err == nil {
		t.Error("malformed manifest accepted")
	}
}

// TestRESTGetter 核对 RESTClientGetter：命名空间来自 release，发现信息每个 getter 各一份（新装的 CRD 对下一个
// 动作可见），调用方 rest.Config 里的令牌传输层与限速、UA 都生效。
func TestRESTGetter(t *testing.T) {
	var mu sync.Mutex
	var auth, ua []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auth = append(auth, r.Header.Get("Authorization"))
		ua = append(ua, r.Header.Get("User-Agent"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api":
			_, _ = w.Write([]byte(`{"kind":"APIVersions","versions":["v1"]}`))
		case "/apis":
			_, _ = w.Write([]byte(`{"kind":"APIGroupList","groups":[]}`))
		case "/api/v1":
			_, _ = w.Write([]byte(`{"kind":"APIResourceList","groupVersion":"v1","resources":[{"name":"configmaps","namespaced":true,"kind":"ConfigMap","verbs":["get"]}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base := &rest.Config{Host: srv.URL}
	base.Wrap(func(rt http.RoundTripper) http.RoundTripper {
		return roundTripFunc(func(r *http.Request) (*http.Response, error) {
			r = r.Clone(r.Context())
			r.Header.Set("Authorization", "Bearer installer-token")
			return rt.RoundTrip(r)
		})
	})
	g1 := newRESTGetter(base, "matr-ext-gpu", "matr-agent/test component")
	if ns, _, err := g1.ToRawKubeConfigLoader().Namespace(); err != nil || ns != "matr-ext-gpu" {
		t.Fatalf("namespace = %q, %v", ns, err)
	}
	raw, err := g1.ToRawKubeConfigLoader().RawConfig()
	if err != nil || raw.Contexts[raw.CurrentContext].Namespace != "matr-ext-gpu" {
		t.Fatalf("raw config = %+v, %v", raw, err)
	}
	cfg, _ := g1.ToRESTConfig()
	if cfg.QPS != getterQPS || cfg.Burst != getterBurst || cfg.UserAgent != "matr-agent/test component" {
		t.Fatalf("rest config QPS %v burst %d UA %q", cfg.QPS, cfg.Burst, cfg.UserAgent)
	}
	cfg.Host = "changed"
	if again, _ := g1.ToRESTConfig(); again.Host != srv.URL {
		t.Fatal("ToRESTConfig returned a shared config")
	}
	m1, err := g1.ToRESTMapper()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m1.RESTMapping(schema.GroupKind{Kind: "ConfigMap"}, "v1"); err != nil {
		t.Fatalf("mapping: %v", err)
	}
	d1, _ := g1.ToDiscoveryClient()
	g2 := newRESTGetter(base, "matr-ext-gpu", "")
	d2, _ := g2.ToDiscoveryClient()
	if d1 == d2 {
		t.Fatal("two getters share a discovery cache")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(auth) == 0 {
		t.Fatal("no requests reached the server")
	}
	for i := range auth {
		if auth[i] != "Bearer installer-token" {
			t.Errorf("request %d Authorization = %q", i, auth[i])
		}
		if ua[i] != "matr-agent/test component" {
			t.Errorf("request %d User-Agent = %q", i, ua[i])
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReasonOf(t *testing.T) {
	if ReasonOf(errors.New("plain")) != "" {
		t.Error("plain error has a reason")
	}
	e := &Error{Reason: ReasonRolledBack, Revision: 4, Err: errors.New("x")}
	if ReasonOf(errors.Join(errors.New("wrap"), e)) != ReasonRolledBack {
		t.Error("joined error lost its reason")
	}
	if e.Error() != "RolledBack: x" || (&Error{Reason: ReasonHelmFailed}).Error() != ReasonHelmFailed {
		t.Errorf("Error() = %q", e.Error())
	}
}
