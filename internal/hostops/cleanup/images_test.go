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

package cleanup

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// 回收删 containerd k8s.io 名字空间里的全部镜像并同步做垃圾回收（RFC 0004 §11.2，决定 L-28；检查点 1
// 的 S16）。原来只删安装清单里登记的镜像（StageArtifacts 暂存的平台镜像），kubelet 为租户的 Pod 拉下的
// 私有镜像留在主机上，残留扫描也只看登记的那几个，报告“干净”；下一个认领这台主机的集群就能不带拉取
// 凭据运行它们，或者读出镜像层。

const (
	// tenantImage 是前一个租户从私有仓库按 digest 拉下的镜像（从不登记）。
	tenantImage = "registry.a.example/secret-app@sha256:1111111111111111111111111111111111111111111111111111111111111111"
	// tenantImageID 是 CRI 给同一个镜像另记的、以镜像 ID 为名的记录。
	tenantImageID = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
)

// tenantNode 是 ciliumNode 加上前一个租户的镜像，以及一次中断的拉取留下的租约（它引用着一层没拉完的内容）。
func tenantNode(t *testing.T) *fakeHost {
	t.Helper()
	h := ciliumNode(t)
	h.images = append(h.images, tenantImage, tenantImageID)
	h.imageBlobs[tenantImage] = []string{"sha256:secret-manifest", "sha256:secret-config", "sha256:secret-layer"}
	h.imageBlobs[tenantImageID] = h.imageBlobs[tenantImage]
	h.leases = []string{"pull-1700000000-abcd"}
	h.leaseBlobs["pull-1700000000-abcd"] = []string{"sha256:secret-partial"}
	h.blobs = append(h.blobs, "sha256:secret-manifest", "sha256:secret-config", "sha256:secret-layer", "sha256:secret-partial")
	return h
}

// TestRunReclaimRemovesEveryImage 是 S16 的回归用例：回收之后 k8s.io 名字空间里没有任何镜像（租户的私有
// 镜像、CRI 的镜像 ID 记录、没登记的、登记的），租约删掉，内容库在垃圾回收之后为空，残留扫描干净。顺序：
// 先删镜像与租约，最后才回收一次，回收用的租约不留下。计划里的 Images 仍只是登记的那几个（成功之后
// 注销它们）。
func TestRunReclaimRemovesEveryImage(t *testing.T) {
	h := tenantNode(t)
	p := mustPlan(t, nodeOptions(t, Reclaim))
	if slices.Contains(p.Images, tenantImage) || len(p.Images) != 2 {
		t.Fatalf("plan Images = %v; only the registered images are planned for unregistration", p.Images)
	}
	rep, _ := runPlan(t, h, p)
	if err := rep.Err(); err != nil {
		t.Fatalf("Reset(Reclaim): %v\nsteps: %+v", err, rep.Steps)
	}
	assertNoViolations(t, h)
	if len(h.images) != 0 || len(h.leases) != 0 || len(h.blobs) != 0 || h.gcRuns != 1 {
		t.Errorf("images %v, leases %v, blobs %v, %d garbage collections", h.images, h.leases, h.blobs, h.gcRuns)
	}

	idx := func(prefix string) int {
		return slices.IndexFunc(h.commands(), func(c string) bool { return strings.HasPrefix(c, "/usr/local/bin/ctr --namespace k8s.io "+prefix) })
	}
	delImage, delLease, create, gc := idx("images delete "+tenantImage), idx("leases delete pull-"), idx("leases create --id "+gcLease), idx("leases delete --sync "+gcLease)
	if delImage < 0 || delLease < 0 || create < 0 || gc < 0 || delImage > delLease || delLease > create || create > gc {
		t.Errorf("command order: delete image %d, delete lease %d, create GC lease %d, sync delete %d", delImage, delLease, create, gc)
	}
	for _, s := range rep.Steps {
		if s.Step == StepImages && !slices.ContainsFunc(s.Notes, func(n string) bool { return strings.Contains(n, "removed 5 images and 1 leases") }) {
			t.Errorf("Images notes = %q", s.Notes)
		}
	}
}

// TestRunReclaimCollectsGarbageOnRerun：上一次回收删完了镜像却没回收完（中断、超时）时，重跑的回收没有
// 镜像可删，照样同步回收一次，磁盘上的内容不留下；上一次留下的回收租约先被删掉，所以建得出来。
func TestRunReclaimCollectsGarbageOnRerun(t *testing.T) {
	h := tenantNode(t)
	p := mustPlan(t, nodeOptions(t, Reclaim))
	if rep, _ := runPlan(t, h, p); rep.Err() != nil {
		t.Fatal(rep.Err())
	}
	h.blobs = []string{"sha256:secret-layer"} // 没回收完的一层
	h.leases = []string{gcLease}              // 上一次建了、没来得及删的回收租约
	rep, _ := runPlan(t, h, p)
	if err := rep.Err(); err != nil {
		t.Fatalf("second Reset(Reclaim): %v", err)
	}
	if len(h.blobs) != 0 || len(h.leases) != 0 || h.gcRuns != 2 {
		t.Errorf("blobs %v, leases %v, %d garbage collections", h.blobs, h.leases, h.gcRuns)
	}
	assertNoViolations(t, h)
}

// TestRunReclaimGarbageCollectionFails：同步回收失败时 Images 一步失败；镜像记录已经删了，但内容还在，
// 残留扫描列出内容，Reset 失败（不能只凭镜像列表为空就说清理干净了）。
func TestRunReclaimGarbageCollectionFails(t *testing.T) {
	h := tenantNode(t)
	h.failures["/usr/local/bin/ctr --namespace k8s.io leases delete --sync"] = "ctr: context deadline exceeded"
	rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, Reclaim)))
	err := rep.Err()
	if !errors.Is(err, ErrStepFailed) || !errors.Is(err, ErrResidue) {
		t.Fatalf("Err = %v", err)
	}
	if len(h.images) != 0 {
		t.Errorf("images = %v", h.images)
	}
	if !slices.Contains(rep.Residue, Finding{Check: "content", Name: "sha256:secret-layer"}) {
		t.Errorf("residue = %v", rep.Residue)
	}
	for _, s := range rep.Steps {
		if s.Step == StepImages && !strings.Contains(s.Error, "garbage collection") {
			t.Errorf("Images error = %q", s.Error)
		}
	}
}

// TestRunReclaimOptionLikeImageName：以 - 开头的镜像名不交给 ctr（会被当成选项）；这一步失败，镜像留下并
// 列为残留。名字里带空格的原样作为一个参数删掉。
func TestRunReclaimOptionLikeImageName(t *testing.T) {
	h := tenantNode(t)
	h.images = append(h.images, "--all", "planted name with spaces")
	rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, Reclaim)))
	if !errors.Is(rep.Err(), ErrStepFailed) || !errors.Is(rep.Err(), ErrResidue) {
		t.Fatalf("Err = %v", rep.Err())
	}
	assertNoViolations(t, h)
	if !slices.Equal(h.images, []string{"--all"}) {
		t.Errorf("images = %v", h.images)
	}
	if !slices.Contains(rep.Residue, Finding{Check: "image", Name: "--all"}) {
		t.Errorf("residue = %v", rep.Residue)
	}
	for _, s := range rep.Steps {
		if s.Step == StepImages && !strings.Contains(s.Error, `unexpected image name "--all"`) {
			t.Errorf("Images error = %q", s.Error)
		}
	}
}

// TestRunReclaimCtrMissing：containerd 装着而 ctr 不在时镜像删不了、也核对不了：Images 一步失败，残留扫描
// 报告核对不了，Reset 失败，而不是像没装运行时的主机那样跳过（TestRunNoRuntime）。
func TestRunReclaimCtrMissing(t *testing.T) {
	h := tenantNode(t)
	h.missing[ctrBinary] = true
	rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, Reclaim)))
	if !errors.Is(rep.Err(), ErrStepFailed) || !errors.Is(rep.Err(), ErrResidue) {
		t.Fatalf("Err = %v", rep.Err())
	}
	for _, s := range rep.Steps {
		if s.Step == StepImages && !strings.Contains(s.Error, "/usr/local/bin/containerd is installed but /usr/local/bin/ctr is not") {
			t.Errorf("Images error = %q", s.Error)
		}
	}
	probes := 0
	for _, f := range rep.Residue {
		if f.Check == "probe" && strings.Contains(f.Name, "is installed but") {
			probes++
		}
	}
	if probes != 2 {
		t.Errorf("residue = %v; want the image and content checks reported as unverifiable", rep.Residue)
	}
}

// TestResidueRetriesCtr：containerd 刚重启、还不接受请求时，回收的镜像与内容核对重试，不把“查不到”当成
// 残留；一直查不到才算。
func TestResidueRetriesCtr(t *testing.T) {
	h := tenantNode(t)
	h.flaky["/usr/local/bin/ctr --namespace k8s.io content list"] = probeAttempts - 1
	rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, Reclaim)), func(e *Env) { e.ProbeRetryInterval = time.Millisecond })
	if err := rep.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
	h.flaky["/usr/local/bin/ctr --namespace k8s.io images list"] = probeAttempts + 1 // 步骤里一次，扫描里 probeAttempts 次
	rep, _ = runPlan(t, h, mustPlan(t, nodeOptions(t, Reclaim)), func(e *Env) { e.ProbeRetryInterval = time.Millisecond })
	if len(rep.Residue) != 1 || rep.Residue[0].Check != "probe" {
		t.Errorf("residue = %v", rep.Residue)
	}
}
