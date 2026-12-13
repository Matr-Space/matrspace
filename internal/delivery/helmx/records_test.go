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
	"fmt"
	"io"
	"strings"
	"testing"

	"helm.sh/helm/v4/pkg/action"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	kubefake "helm.sh/helm/v4/pkg/kube/fake"
	rcommon "helm.sh/helm/v4/pkg/release/common"
	release "helm.sh/helm/v4/pkg/release/v1"
	"helm.sh/helm/v4/pkg/storage"
	"helm.sh/helm/v4/pkg/storage/driver"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// TestRecordsAreReadByName（复核 S13 的复核）：history 按标签列出 Secret、按记录里的版本号排序，Helm 的回滚却
// 按 Secret 名 sh.helm.release.v1.<release>.v<N> 读目标，两者之间没有约束。能写组件命名空间里 Secret 的人
// 把部署着的那条复制到别的名字下、再把名为 .vN 的 Secret 改写成更早的内容（或去掉它的标签让它不出现在
// 历史里）之后，每条列出来的记录都是平台写过的内容、最新一条也正是平台最后部署的那一版，Helm 回滚到第 N 版
// 读到的却是更早的内容。checkRecords 要拒绝这样的历史（checkKeys），Reapply 交给 Helm 之前按 Helm 读的方式
// 再读一次回滚目标与当前一版（checkTarget）。
func TestRecordsAreReadByName(t *testing.T) {
	const name, ns = "probe-cluster", "matr-ext-probe"
	r := Release{Extension: "probe", Name: name, Namespace: ns}
	key := func(v int) string { return fmt.Sprintf("sh.helm.release.v1.%s.v%d", name, v) }
	record := func(version int, message string, status rcommon.Status) *release.Release {
		return &release.Release{
			Name: name, Namespace: ns, Version: version,
			Info:        &release.Info{Status: status},
			Chart:       &chart.Chart{Metadata: &chart.Metadata{APIVersion: chart.APIVersionV2, Name: "probe", Version: "0.1.0"}},
			Config:      map[string]any{"message": message},
			Manifest:    "---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: probe-config\ndata:\n  message: " + message + "\n",
			ApplyMethod: "ssa",
			Labels:      map[string]string{LabelBundleDeployment: "component.probe"},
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
	dOld, dCur := digest(t, old), digest(t, cur)
	trusted := Options{TrustedRecords: []string{dCur, dOld}}

	// setup 建出平台写下的两版（第 1 版 old-v1，第 2 版 current，部署着），再按 tamper 改动 Secret。
	setup := func(t *testing.T, tamper func(t *testing.T, cs *fake.Clientset, drv *driver.Secrets)) (*storage.Storage, []*release.Release) {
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
		cfg := &action.Configuration{Releases: st, KubeClient: &kubefake.PrintingKubeClient{Out: io.Discard}}
		hist, err := history(cfg, name)
		if err != nil {
			t.Fatal(err)
		}
		return st, hist
	}
	withVersion := func(rel *release.Release, v int) *release.Release {
		cp := *rel
		cp.Version = v
		return &cp
	}
	// 复核时的复现：把部署着的第 2 版复制到 .v2-copy（解出来仍是第 2 版），再把 .v2 改写成第 1 版。
	copyAndOverwrite := func(t *testing.T, cs *fake.Clientset, drv *driver.Secrets) {
		t.Helper()
		if err := drv.Create(key(2)+"-copy", cur); err != nil {
			t.Fatal(err)
		}
		if err := drv.Update(key(2), old); err != nil {
			t.Fatal(err)
		}
	}
	unlabel := func(t *testing.T, cs *fake.Clientset, k string) {
		t.Helper()
		s, err := cs.CoreV1().Secrets(ns).Get(context.Background(), k, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		s.Labels = nil
		if _, err := cs.CoreV1().Secrets(ns).Update(context.Background(), s, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		desc   string
		tamper func(t *testing.T, cs *fake.Clientset, drv *driver.Secrets)
		// records 为空时 checkRecords 通过，否则是它的错误里要有的文字（ReasonReleaseRecordChanged）。
		records string
		// target 为空时 checkTarget(2, current) 通过，否则同上。
		target string
	}{
		{desc: "records written by Helm"},
		{
			desc:    "deployed record copied under another name, .v2 overwritten with revision 1",
			tamper:  copyAndOverwrite,
			records: "several Helm records claim revision(s) 1",
			target:  "Secret sh.helm.release.v1.probe-cluster.v2",
		},
		{
			desc: "the same with .v1 deleted, so that no two records share a revision",
			tamper: func(t *testing.T, cs *fake.Clientset, drv *driver.Secrets) {
				copyAndOverwrite(t, cs, drv)
				if _, err := drv.Delete(key(1)); err != nil {
					t.Fatal(err)
				}
			},
			// 第 1 版只剩 .v2 里那一条（名为 .v1 的 Secret 不存在），第 2 版在 .v2-copy 里：两个版本号都对不上。
			records: "the Secret named for Helm revision(s) 1, 2",
			target:  "Secret sh.helm.release.v1.probe-cluster.v2",
		},
		{
			// .v2 改写成版本号也是 2 的更早内容并去掉标签：它不出现在历史里，历史里没有重复的版本号，每条都可信。
			desc: "unlabeled .v2 holding older content as revision 2",
			tamper: func(t *testing.T, cs *fake.Clientset, drv *driver.Secrets) {
				if err := drv.Create(key(2)+"-copy", cur); err != nil {
					t.Fatal(err)
				}
				if err := drv.Update(key(2), withVersion(old, 2)); err != nil {
					t.Fatal(err)
				}
				unlabel(t, cs, key(2))
			},
			records: "the Secret named for Helm revision(s) 2",
			target:  "Secret sh.helm.release.v1.probe-cluster.v2",
		},
		{
			// 同样的内容出现两次：Helm 自己从不这样写，Last 在两者之间随意挑一条，一律拒绝。
			desc: "identical copy of the deployed record under another name",
			tamper: func(t *testing.T, cs *fake.Clientset, drv *driver.Secrets) {
				if err := drv.Create(key(2)+"-copy", cur); err != nil {
					t.Fatal(err)
				}
			},
			records: "several Helm records claim revision(s) 2",
		},
		{
			desc: "older content copied as a deployed revision 3",
			tamper: func(t *testing.T, cs *fake.Clientset, drv *driver.Secrets) {
				cp := withVersion(old, 3)
				cp.Info = &release.Info{Status: rcommon.StatusDeployed}
				if err := drv.Create(key(3), cp); err != nil {
					t.Fatal(err)
				}
			},
			// 每条都是平台写过的内容、Secret 名与版本号对得上：checkRecords 通过（升级回当前的输入正是恢复的
			// 办法），Reapply 要再应用的第 2 版却不是 Helm 眼里的当前一版。
			target: "the record Helm takes as the current revision",
		},
		{
			desc: "deployed record marked failed",
			tamper: func(t *testing.T, cs *fake.Clientset, drv *driver.Secrets) {
				cp := *cur
				cp.Info = &release.Info{Status: rcommon.StatusFailed}
				if err := drv.Update(key(2), &cp); err != nil {
					t.Fatal(err)
				}
			},
			target: "Secret sh.helm.release.v1.probe-cluster.v2",
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			st, hist := setup(t, tc.tamper)
			check := func(what string, err error, want string) {
				t.Helper()
				if want == "" {
					if err != nil {
						t.Fatalf("%s = %v, want it to pass", what, err)
					}
					return
				}
				if ReasonOf(err) != ReasonReleaseRecordChanged || !strings.Contains(err.Error(), want) {
					t.Fatalf("%s = %v, want %s mentioning %q", what, err, ReasonReleaseRecordChanged, want)
				}
			}
			check("checkRecords", checkRecords(st, r, hist, trusted), tc.records)
			check("checkTarget", checkTarget(st, r, 2, dCur), tc.target)
			// 没有 TrustedRecords 时 checkRecords 不核对（bootstrap），checkTarget 照样核对：Reapply 不依赖前者。
			if err := checkRecords(st, r, hist, Options{}); err != nil {
				t.Fatalf("checkRecords without trusted records = %v", err)
			}
		})
	}

	// 复核时的复现里，按标签列出来的最新一条正是平台最后部署的那一版：只比它（S13 的第一版修正）挡不住。
	t.Run("the listed latest record still matches", func(t *testing.T) {
		_, hist := setup(t, func(t *testing.T, cs *fake.Clientset, drv *driver.Secrets) {
			copyAndOverwrite(t, cs, drv)
			if _, err := drv.Delete(key(1)); err != nil {
				t.Fatal(err)
			}
		})
		last := lastOf(hist)
		if d, err := RecordDigest(last); err != nil || d != dCur || last.Version != 2 {
			t.Fatalf("latest listed record = revision %d %s, %v (want revision 2 %s)", last.Version, d, err, dCur)
		}
	})
}
