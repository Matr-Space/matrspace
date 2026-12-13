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
	"slices"
	"strings"
	"testing"

	"helm.sh/helm/v4/pkg/action"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	rcommon "helm.sh/helm/v4/pkg/release/common"
	release "helm.sh/helm/v4/pkg/release/v1"
	"helm.sh/helm/v4/pkg/storage"
	"helm.sh/helm/v4/pkg/storage/driver"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// TestRecordGuard（复核 S13 的复核）：checkRecords 只在动作开始之前核对一次，Helm 随后自己再读记录（升级失败
// 的回滚在等待就绪之后才列历史、按 Secret 名读目标）。recordGuard 在 Helm 每次读的那一刻按同样的规则核对，
// 并记下 Helm 自己写下的记录。
func TestRecordGuard(t *testing.T) {
	const name, ns = "probe-cluster", "matr-ext-probe"
	r := Release{Extension: "probe", Name: name, Namespace: ns}
	record := func(version int, message string, status rcommon.Status) *release.Release {
		return &release.Release{
			Name: name, Namespace: ns, Version: version,
			Info:        &release.Info{Status: status},
			Chart:       &chart.Chart{Metadata: &chart.Metadata{APIVersion: chart.APIVersionV2, Name: "probe", Version: "0.1.0"}},
			Config:      map[string]any{"message": message},
			Manifest:    "---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: probe-config\ndata:\n  message: " + message + "\n",
			ApplyMethod: "ssa",
		}
	}
	digest := func(t *testing.T, rel *release.Release) string {
		t.Helper()
		d, err := producedDigest(rel)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	old, cur := record(1, "old-v1", rcommon.StatusSuperseded), record(2, "current", rcommon.StatusDeployed)
	trusted := []string{digest(t, old), digest(t, cur)}

	// setup 建出平台写下的两版，按 tamper 改动 Secret，再把存储驱动换成 recordGuard（核对 trust 时）。
	setup := func(t *testing.T, trust []string, tamper func(t *testing.T, cs *fake.Clientset, drv *driver.Secrets)) (*storage.Storage, *recordGuard) {
		t.Helper()
		cs := fake.NewClientset()
		drv := driver.NewSecrets(cs.CoreV1().Secrets(ns))
		st := storage.Init(drv)
		for _, rel := range []*release.Release{old, cur} {
			cp := *rel
			if err := st.Create(&cp); err != nil {
				t.Fatal(err)
			}
		}
		if tamper != nil {
			tamper(t, cs, drv)
		}
		cfg := &action.Configuration{Releases: st}
		return st, guardRecords(cfg, r, Options{TrustedRecords: trust})
	}
	changed := func(t *testing.T, what string, err error, want string) {
		t.Helper()
		if ReasonOf(err) != ReasonReleaseRecordChanged || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s = %v, want %s mentioning %q", what, err, ReasonReleaseRecordChanged, want)
		}
	}

	t.Run("records written by Helm", func(t *testing.T) {
		st, g := setup(t, trusted, nil)
		if _, err := st.History(name); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Last(name); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Get(name, 2); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Deployed(name); err != nil {
			t.Fatal(err)
		}
		if g.failure() != nil || len(g.writtenDigests()) != 0 {
			t.Fatalf("guard = %v, written %v", g.failure(), g.writtenDigests())
		}
	})

	t.Run("a record planted during the action", func(t *testing.T) {
		// 升级等待就绪时有人塞进一条版本号更大、状态 superseded 的记录：失败回滚会选它作目标。
		st, g := setup(t, trusted, nil)
		evil := record(7, "smuggled", rcommon.StatusSuperseded)
		if err := g.Driver.Create(recordKey(name, 7), evil); err != nil {
			t.Fatal(err)
		}
		_, err := st.History(name)
		changed(t, "history", err, "listed revision 7 holds content the platform did not write")
		_, err = st.Get(name, 7)
		changed(t, "get", err, "holds content the platform did not write")
		if ReasonOf(g.failure()) != ReasonReleaseRecordChanged {
			t.Fatalf("failure = %v", g.failure())
		}
	})

	t.Run("a Secret holding another revision than its name", func(t *testing.T) {
		st, _ := setup(t, trusted, func(t *testing.T, _ *fake.Clientset, drv *driver.Secrets) {
			if err := drv.Create(recordKey(name, 2)+"-copy", cur); err != nil {
				t.Fatal(err)
			}
			if err := drv.Update(recordKey(name, 2), old); err != nil {
				t.Fatal(err)
			}
			if _, err := drv.Delete(recordKey(name, 1)); err != nil {
				t.Fatal(err)
			}
		})
		if _, err := st.History(name); err != nil {
			t.Fatalf("history (every listed record is trusted, versions unique) = %v", err)
		}
		_, err := st.Get(name, 2)
		changed(t, "get", err, "holds revision 1")
	})

	t.Run("an unlabeled Secret holding other trusted content", func(t *testing.T) {
		st, _ := setup(t, trusted, func(t *testing.T, cs *fake.Clientset, drv *driver.Secrets) {
			if err := drv.Create(recordKey(name, 2)+"-copy", cur); err != nil {
				t.Fatal(err)
			}
			patched := *old
			patched.Version = 2
			if err := drv.Update(recordKey(name, 2), &patched); err != nil {
				t.Fatal(err)
			}
			s, err := cs.CoreV1().Secrets(ns).Get(context.Background(), recordKey(name, 2), metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			s.Labels = nil
			if _, err := cs.CoreV1().Secrets(ns).Update(context.Background(), s, metav1.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
		})
		if _, err := st.Last(name); err != nil {
			t.Fatalf("last = %v", err)
		}
		_, err := st.Get(name, 2)
		changed(t, "get", err, "other content than the record listed as revision 2")
	})

	t.Run("two records claiming one revision", func(t *testing.T) {
		st, _ := setup(t, trusted, func(t *testing.T, _ *fake.Clientset, drv *driver.Secrets) {
			if err := drv.Create(recordKey(name, 2)+"-copy", cur); err != nil {
				t.Fatal(err)
			}
		})
		_, err := st.Last(name)
		changed(t, "last", err, "several listed records claim revision 2")
	})

	t.Run("records Helm writes become trusted for the rest of the action", func(t *testing.T) {
		st, g := setup(t, trusted, nil)
		next := record(3, "next", rcommon.StatusPendingUpgrade)
		if err := st.Create(next); err != nil {
			t.Fatal(err)
		}
		next.Info.Status = rcommon.StatusDeployed
		if err := st.Update(next); err != nil {
			t.Fatal(err)
		}
		if _, err := st.History(name); err != nil {
			t.Fatalf("history after Helm wrote revision 3 = %v", err)
		}
		if _, err := st.Get(name, 3); err != nil {
			t.Fatalf("get revision 3 = %v", err)
		}
		if w := g.writtenDigests(); !slices.Equal(w, []string{digest(t, next)}) {
			t.Fatalf("written = %v, want the digest of revision 3 once", w)
		}
		// 之后别人改写这一条：内容不再是 Helm 写下的。
		edited := *next
		edited.Manifest += "---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: smuggled\n"
		if err := g.Driver.Update(recordKey(name, 3), &edited); err != nil {
			t.Fatal(err)
		}
		_, err := st.Get(name, 3)
		changed(t, "get after an edit", err, "holds content the platform did not write")
	})

	t.Run("no trusted records: nothing is checked, writes are still recorded", func(t *testing.T) {
		st, g := setup(t, nil, func(t *testing.T, _ *fake.Clientset, drv *driver.Secrets) {
			if err := drv.Create(recordKey(name, 7), record(7, "smuggled", rcommon.StatusSuperseded)); err != nil {
				t.Fatal(err)
			}
		})
		if _, err := st.History(name); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Get(name, 7); err != nil {
			t.Fatal(err)
		}
		if err := st.Create(record(8, "next", rcommon.StatusDeployed)); err != nil {
			t.Fatal(err)
		}
		if g.failure() != nil || len(g.writtenDigests()) != 1 {
			t.Fatalf("guard without trusted records = %v, written %v", g.failure(), g.writtenDigests())
		}
	})

	t.Run("other releases are not checked", func(t *testing.T) {
		st, g := setup(t, trusted, func(t *testing.T, _ *fake.Clientset, drv *driver.Secrets) {
			other := record(1, "other", rcommon.StatusDeployed)
			other.Name = "other"
			if err := drv.Create(recordKey("other", 1), other); err != nil {
				t.Fatal(err)
			}
		})
		if _, err := st.History("other"); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Get("other", 1); err != nil {
			t.Fatal(err)
		}
		if _, err := st.ListReleases(); err != nil {
			t.Fatal(err)
		}
		if g.failure() != nil {
			t.Fatal(g.failure())
		}
	})

	t.Run("stopped", func(t *testing.T) {
		_, g := setup(t, trusted, nil)
		helmErr := newError(ReasonHelmFailed, "upgrade failed")
		if err := g.stopped("upgrade", helmErr); !errors.Is(err, helmErr) || ReasonOf(err) != ReasonHelmFailed {
			t.Fatalf("stopped without a failure = %v", err)
		}
		_ = g.reject("listed revision %d holds content the platform did not write", 7)
		if err := g.stopped("upgrade", nil); err != nil {
			t.Fatalf("stopped on success = %v", err)
		}
		err := g.stopped("upgrade", helmErr)
		if ReasonOf(err) != ReasonReleaseRecordChanged || !strings.Contains(err.Error(), "upgrade failed") || !strings.Contains(err.Error(), "revision 7") {
			t.Fatalf("stopped = %v", err)
		}
	})
}
