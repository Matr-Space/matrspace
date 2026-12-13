//go:build integration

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

package supplychain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/manifest/manifesttest"
	"matrspace.com/matrspace/internal/supplychain/mirror"
	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/sign"
)

// zot 回收的时间参数（实现规格 supplychain §17.2）：回收延迟、回收周期与保留策略的延迟都是 1 分钟，推送之后至少等
// gcSurvivalWait 再核对。zot 每个仓库的回收任务另有至多 30 秒的随机延迟（zot v2.1.24 pkg/storage/gc 的
// MaxSchedulerDelay 默认值），所以 4 分钟里至少跑过两轮、每一样东西都已超过延迟。
const (
	gcDelay        = time.Minute
	gcSurvivalWait = 4 * time.Minute
	// gcDeadline 是等对照组删掉预期内容的上限：到这时还没删，说明回收根本没跑，存活的结论就没有意义，用例失败。
	gcDeadline = 8 * time.Minute
	gcPoll     = 10 * time.Second
	// gcRepo 是额外内容所在的仓库（前缀之下，受 matrspace/** 的保留策略管）。
	gcRepo = "gc/extras"
)

// gcExtras 是推进去观察回收的额外内容，都在 <前缀>/gc/extras 里，内容带随机字节、互不共用 blob：
//   - untagged：只按 digest 推、不打标签、不在任何 index 里的镜像 manifest；
//   - movedIndex 与它的两个子项：先打标签 moving，再被 currentIndex 抢走这个标签，于是成了未打标签的 index（mirror
//     push --overwrite-tags 之后旧版本的形状）；movedIndex 上另有一个签名 referrer；
//   - currentIndex 与它的一个子项：标签 moving 现在指向它；
//   - orphan：只上传、没有任何 manifest 引用的 blob。它在两边都应被回收，证明回收确实在跑（包括平台的配置）。
type gcExtras struct {
	untagged      ocispec.Descriptor
	movedIndex    ocispec.Descriptor
	movedChildren []ocispec.Descriptor
	movedSig      ocispec.Descriptor
	currentIndex  ocispec.Descriptor
	currentChild  ocispec.Descriptor
	orphan        ocispec.Descriptor
}

func pushGCExtras(t testing.TB, reg *testRegistry, kp *sign.Keypair) gcExtras {
	t.Helper()
	ctx := context.Background()
	ep := reg.endpoint(t, reg.importer)
	r, err := ep.Repo(gcRepo)
	if err != nil {
		t.Fatal(err)
	}
	img := func(label string) ocispec.Descriptor {
		t.Helper()
		layer, err := oci.TarGz([]oci.File{{Name: label, Mode: 0o644, Data: randomBytes(t, 32)}}, manifesttest.Epoch)
		if err != nil {
			t.Fatal(err)
		}
		ld, err := oci.PushBlob(ctx, r, ocispec.MediaTypeImageLayerGzip, layer)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := json.Marshal(ocispec.Image{Platform: ocispec.Platform{OS: "linux", Architecture: "amd64"},
			Config: ocispec.ImageConfig{Labels: map[string]string{"com.matrspace.test": label + "-" + fmt.Sprintf("%x", randomBytes(t, 8))}},
			RootFS: ocispec.RootFS{Type: "layers"}})
		if err != nil {
			t.Fatal(err)
		}
		cd, err := oci.PushBlob(ctx, r, ocispec.MediaTypeImageConfig, cfg)
		if err != nil {
			t.Fatal(err)
		}
		d, err := oci.PushManifest(ctx, r, ocispec.Manifest{Config: cd, Layers: []ocispec.Descriptor{ld}})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	var x gcExtras
	x.untagged = img("untagged")
	x.movedChildren = []ocispec.Descriptor{img("moved-a"), img("moved-b")}
	if x.movedIndex, err = oci.PushIndex(ctx, r, ocispec.Index{Manifests: x.movedChildren,
		Annotations: map[string]string{"com.matrspace.test": "moved-" + fmt.Sprintf("%x", randomBytes(t, 8))}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Tag(ctx, x.movedIndex, "moving"); err != nil {
		t.Fatal(err)
	}
	r = reopen(t, ep, gcRepo, x.movedIndex)
	if x.movedSig, err = sign.SignArtifact(ctx, r, x.movedIndex, kp); err != nil {
		t.Fatal(err)
	}
	x.currentChild = img("current")
	if x.currentIndex, err = oci.PushIndex(ctx, r, ocispec.Index{Manifests: []ocispec.Descriptor{x.currentChild},
		Annotations: map[string]string{"com.matrspace.test": "current-" + fmt.Sprintf("%x", randomBytes(t, 8))}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Tag(ctx, x.currentIndex, "moving"); err != nil {
		t.Fatal(err)
	}
	if x.orphan, err = oci.PushBlob(ctx, r, "application/octet-stream", randomBytes(t, 64)); err != nil {
		t.Fatal(err)
	}
	// 推送的结果要先是预期的形状：moving 指向 currentIndex，movedIndex 仍可按 digest 取到。
	if d, err := ep.Resolve(ctx, gcRepo, "moving"); err != nil || d.Digest != x.currentIndex.Digest {
		t.Fatalf("%s: tag moving → %v (%v), want %s", reg.kind, d.Digest, err, x.currentIndex.Digest)
	}
	return x
}

// node 是仓库里的一样东西：manifest、index 或 blob。
type node struct {
	repo string
	desc ocispec.Descriptor
	// via 说明它是怎么走到的，用于失败信息。
	via string
}

func (n node) String() string {
	return fmt.Sprintf("%s@%s (%s, %s)", n.repo, n.desc.Digest, n.desc.MediaType, n.via)
}

func isManifestType(mt string) bool {
	switch mt {
	case ocispec.MediaTypeImageManifest, ocispec.MediaTypeImageIndex, manifest.MediaTypeDockerManifest,
		"application/vnd.docker.distribution.manifest.list.v2+json":
		return true
	}
	return false
}

// inventory 从 roots 出发走遍图：manifest 与 index 的后继（config、层、子项）以及每个 manifest 的 referrer（经
// Referrers API 与回退标签），返回走到的每一样东西。这是“平台内容”的完整清单，回收之后逐个确认还在。
func inventory(t testing.TB, ep oci.Endpoint, roots []node) []node {
	t.Helper()
	ctx := context.Background()
	seen := map[string]bool{}
	var out []node
	queue := slices.Clone(roots)
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		key := n.repo + "@" + n.desc.Digest.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, n)
		if !isManifestType(n.desc.MediaType) {
			continue
		}
		r, err := ep.Repo(n.repo)
		if err != nil {
			t.Fatal(err)
		}
		succ, err := content.Successors(ctx, r, n.desc)
		if err != nil {
			t.Fatalf("successors of %s: %v", n, err)
		}
		for _, s := range succ {
			queue = append(queue, node{n.repo, s, "successor of " + n.desc.Digest.String()})
		}
		rr, err := ep.Discover(ctx, n.repo, n.desc)
		if err != nil {
			t.Fatalf("referrers of %s: %v", n, err)
		}
		for _, ref := range rr.All() {
			queue = append(queue, node{n.repo, ref, "referrer of " + n.desc.Digest.String()})
		}
	}
	return out
}

// releaseRoots 是版本里每个制品与版本清单本身。
func releaseRoots(r *manifesttest.Release) []node {
	roots := []node{{manifest.Repository, r.Descriptor, "release manifest " + r.Manifest.Version}}
	for _, a := range r.Manifest.Artifacts {
		roots = append(roots, node{a.Repository, a.Descriptor(), "artifact " + a.Name})
	}
	return roots
}

func extrasRoots(x gcExtras) []node {
	return []node{
		{gcRepo, x.untagged, "untagged manifest"},
		{gcRepo, x.movedIndex, "index whose tag moved away"},
		{gcRepo, x.currentIndex, "index tagged moving"},
	}
}

// exists 查一样东西还在不在：manifest 按 digest HEAD /manifests，blob HEAD /blobs。只有“不存在”算 false，其余错误
// 让用例失败（连接断了不能当成被回收了）。
func exists(t testing.TB, ep oci.Endpoint, n node) bool {
	t.Helper()
	r, err := ep.Repo(n.repo)
	if err != nil {
		t.Fatal(err)
	}
	ok, err := r.Exists(context.Background(), n.desc)
	if err != nil {
		t.Fatalf("exists %s: %v", n, err)
	}
	return ok
}

// TestZotRetentionGC：按实现规格 §12.2 渲染的配置（registry.RenderZotConfig，只把回收延迟、周期与保留延迟缩到 1 分钟）
// 下，推送之后约 4 分钟，matrspace/** 下的每个 manifest、index 子项、referrer（签名与 SBOM）与 blob 都还在，版本照样
// 深度核对通过（实现规格 §17.2 第 4 条；补上验证 10 §8 没测的回收）。同时跑一个对照组：同样的配置去掉保留策略
// （zot 的默认：删除未打标签的 manifest），同样的内容推进去——
//   - 对照组里未打标签的 manifest、被抢走标签的 index 与它的子项都被回收：这正是保留策略存在的原因，也证明 4 分钟
//     里回收确实跑过，否则“都还在”的结论没有意义；
//   - 两边那个没有任何引用的 blob 都被回收：平台的配置下回收同样在跑，存活的东西不是因为回收没开。
//
// 按 zot v2.1.24 的源码（pkg/storage/gc），被打了标签的 index 引用的子项、subject 还在的 referrer 即使没有保留策略也
// 不会被回收；保留策略额外保住的是未打标签的 manifest 与 index（例如 --overwrite-tags 之后的旧版本，成员集群可能还
// 按旧 digest 拉取）以及它们的子项。
func TestZotRetentionGC(t *testing.T) {
	t.Parallel()
	requireDocker(t)
	gc := func(purpose string, mutate func(testing.TB, map[string]any)) zotOptions {
		return zotOptions{purpose: purpose, gcDelay: gcDelay, gcInterval: gcDelay, retentionDelay: gcDelay, mutate: mutate}
	}
	ours := startZot(t, gc("gc-ours", func(t testing.TB, cfg map[string]any) {
		// 平台的配置只改了三个时间参数：其余与生产完全相同。
		st := cfg["storage"].(map[string]any)
		if st["gc"] != true || st["gcDelay"] != "1m" || st["gcInterval"] != "1m" || st["retention"].(map[string]any)["delay"] != "1m" {
			t.Fatalf("rendered storage config: %v", st)
		}
	}))
	control := startZot(t, gc("gc-control", func(t testing.TB, cfg map[string]any) {
		ret := cfg["storage"].(map[string]any)["retention"].(map[string]any)
		if _, ok := ret["policies"]; !ok {
			t.Fatalf("rendered config has no retention policies: %v", ret)
		}
		delete(ret, "policies")
	}))

	r := manifesttest.Build(t, t.TempDir(), manifesttest.Options{})
	kp := manifesttest.NewKeypair(t)
	for _, reg := range []*testRegistry{ours, control} {
		pushRelease(t, reg, r)
	}
	oursX, controlX := pushGCExtras(t, ours, kp), pushGCExtras(t, control, kp)
	pushedAt := time.Now()

	// 回收之前的完整清单（平台的配置那一边）。
	oursEP := ours.endpoint(t, ours.reader)
	before := inventory(t, oursEP, append(releaseRoots(r), extrasRoots(oursX)...))
	var manifests, blobs, referrers int
	for _, n := range before {
		switch {
		case strings.HasPrefix(n.via, "referrer of"):
			referrers++
		case isManifestType(n.desc.MediaType):
			manifests++
		default:
			blobs++
		}
	}
	if referrers < len(r.Manifest.Artifacts)+1 || manifests < len(r.Manifest.Artifacts) {
		t.Fatalf("inventory too small: %d manifests, %d referrers, %d blobs", manifests, referrers, blobs)
	}
	t.Logf("inventory under %s/** before GC: %d manifests and indexes, %d referrers, %d blobs", ours.prefix, manifests, referrers, blobs)

	controlEP := control.endpoint(t, control.reader)
	gone := []node{
		{gcRepo, controlX.untagged, "untagged manifest"},
		{gcRepo, controlX.movedIndex, "index whose tag moved away"},
		{gcRepo, controlX.movedChildren[0], "child of the index whose tag moved away"},
		{gcRepo, controlX.movedChildren[1], "child of the index whose tag moved away"},
		{gcRepo, controlX.orphan, "unreferenced blob"},
	}
	oursOrphan := node{gcRepo, oursX.orphan, "unreferenced blob"}

	// 等：对照组删掉预期内容、平台这边删掉无引用的 blob，且距推送已满 gcSurvivalWait。
	for {
		var pending []string
		for _, n := range gone {
			if exists(t, controlEP, n) {
				pending = append(pending, "control: "+n.via)
			}
		}
		if exists(t, oursEP, oursOrphan) {
			pending = append(pending, "ours: "+oursOrphan.via)
		}
		elapsed := time.Since(pushedAt)
		if len(pending) == 0 && elapsed >= gcSurvivalWait {
			break
		}
		if elapsed > gcDeadline {
			t.Fatalf("after %s zot has not collected: %s; GC is not running, so survival proves nothing", elapsed.Round(time.Second), strings.Join(pending, ", "))
		}
		time.Sleep(gcPoll)
	}
	t.Logf("checking survival %s after the last push", time.Since(pushedAt).Round(time.Second))

	// 平台的配置：清单里的每一样都还在（无引用的 blob 不在清单里）。
	var missing []string
	for _, n := range before {
		if !exists(t, oursEP, n) {
			missing = append(missing, n.String())
		}
	}
	if len(missing) > 0 {
		t.Fatalf("zot with the rendered retention policy collected %d of %d objects under %s/**:\n%s",
			len(missing), len(before), ours.prefix, strings.Join(missing, "\n"))
	}
	verifyRelease(t, ours, ours.reader, r)

	// 对照组的其余部分：仍被引用的东西 zot 自己不删（打了标签的 index 与子项，以及版本内容），只记日志，不作断言——
	// 那是 zot 默认行为的细节，不是平台要保证的东西。
	for _, n := range []node{{gcRepo, controlX.currentIndex, "index tagged moving"}, {gcRepo, controlX.currentChild, "its child"}} {
		t.Logf("control: %s present after GC: %v", n.via, exists(t, controlEP, n))
	}
	if err := verifyReleaseErr(t, control, r); err != nil {
		t.Logf("control: deep verify of the release after GC: %v", err)
	} else {
		t.Log("control: deep verify of the release after GC passed (zot keeps tagged content and referrers whose subject exists)")
	}

	// 回收在平台的配置下也确实处理过平台的仓库（zot 每处理一个仓库记一行 garbage collected blobs）。
	if logs := ours.c.logs(t); !strings.Contains(logs, "garbage collected blobs") {
		t.Fatal("zot with the rendered config logged no garbage collection run")
	}
}

// verifyReleaseErr 同 verifyRelease，但只返回错误，不让用例失败（对照组用）。
func verifyReleaseErr(t testing.TB, reg *testRegistry, r *manifesttest.Release) error {
	t.Helper()
	vr, err := mirror.Verify(context.Background(), reg.endpoint(t, reg.reader), mirror.VerifyOptions{Version: r.Manifest.Version,
		Packages: mirror.Selection{Mode: mirror.ScopeAll}, StrictTags: true, Roots: r.Roots})
	if err != nil {
		return err
	}
	if !vr.OK {
		return errors.New("report not OK:\n" + dump(vr))
	}
	return nil
}
