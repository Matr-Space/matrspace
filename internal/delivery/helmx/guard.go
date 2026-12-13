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
	"fmt"
	"slices"
	"strings"
	"sync"

	"helm.sh/helm/v4/pkg/action"
	hrelease "helm.sh/helm/v4/pkg/release"
	release "helm.sh/helm/v4/pkg/release/v1"
	"helm.sh/helm/v4/pkg/storage"
	"helm.sh/helm/v4/pkg/storage/driver"
)

// recordGuard 是 Helm 动作期间包在 release 存储驱动外面的一层（复核 S13 的复核）。
//
// checkRecords 只在动作开始之前核对一次，Helm 随后自己再读记录：升级开始时读当前一版（据以算要删的对象），
// 升级失败或被取消时列历史、按 Secret 名读回滚目标，再按它建对象、跑钩子——这发生在等待就绪（至多
// Timeout）之后；漂移纠正与卸载同样按读到的记录动手。能写 release 命名空间里 Secret 的人可以趁这段时间
// 塞进或改写记录，执行身份却是 cluster-admin 一级的 matr-installer。recordGuard 在 Helm 每次读的那一刻按
// 同样的规则核对（TrustedRecords 为空时不核对，与 checkRecords 一致）：
//   - 列出来的（Query、List）每条记录都属于这个 release，内容可信（TrustedRecords，或本次动作里 Helm 自己
//     写下的），版本号不重复；
//   - 按 Secret 名读到的（Get）记录正是名字里的那个版本号、内容可信，并且与最近一次列出来（或 Helm 最近
//     一次写下）的同一版内容相同。
//
// 核对不过时这一次读返回 ReasonReleaseRecordChanged 的错误，Helm 随即停下（升级失败的回滚不做、卸载不删），
// 动作返回这个原因（failure）。
//
// recordGuard 同时记下本次动作里 Helm 写下的每条记录的内容摘要（Result.Written）：调用方读回记录时只认动作
// 之前就可信的与这些，动作结束到读回之间别人写进的记录不会因此变成可信（见 component 的 rebind）。Helm 写下
// 的内容要么来自调用方交来的 chart 与 values，要么是它刚读到、已经核对过的记录的副本，所以可以记作可信。
type recordGuard struct {
	driver.Driver
	release   string
	namespace string
	verify    bool

	mu      sync.Mutex
	trusted map[string]bool
	written []string
	// listed 是最近一次完整列出的历史（以及之后 Helm 写下的）每个版本号的内容摘要，Get 读到的必须与它一致。
	listed map[int]string
	err    error
}

// guardRecords 把 cfg 的存储驱动换成 recordGuard 并返回它。调用方在自己的核对（checkRecords、checkTarget）
// 之后、交给 Helm 之前调用：核对本身读的是原来的驱动。
func guardRecords(cfg *action.Configuration, r Release, o Options) *recordGuard {
	g := &recordGuard{
		Driver:    cfg.Releases.Driver,
		release:   r.Name,
		namespace: r.Namespace,
		verify:    len(o.TrustedRecords) > 0,
		trusted:   make(map[string]bool, len(o.TrustedRecords)),
		listed:    map[int]string{},
	}
	for _, d := range o.TrustedRecords {
		g.trusted[d] = true
	}
	cfg.Releases.Driver = g
	return g
}

// recordKey 是 Helm 存第 version 版记录的 Secret 名（storage.makeKey 未导出，格式相同）。
func recordKey(name string, version int) string {
	return fmt.Sprintf("%s.%s.v%d", storage.HelmStorageType, name, version)
}

func asRelease(rls hrelease.Releaser) (*release.Release, bool) {
	switch r := rls.(type) {
	case *release.Release:
		return r, r != nil
	case release.Release:
		return &r, true
	}
	return nil, false
}

// reject 记下第一次核对失败并返回它。调用方持有 g.mu。
func (g *recordGuard) reject(format string, a ...any) error {
	args := append([]any{g.namespace, g.release}, a...)
	args = append(args, g.release, g.namespace, g.release, g.namespace)
	e := newError(ReasonReleaseRecordChanged, "release %s/%s: "+format+
		"; Helm records were written outside the platform during the action, so the platform stopped Helm from acting on them: "+
		"check `helm history %s -n %s` and the Secrets labeled owner=helm,name=%s in %s, delete the records you do not recognize, then the next retry proceeds",
		args...)
	if g.err == nil {
		g.err = e
	}
	return e
}

func (g *recordGuard) Create(key string, rls hrelease.Releaser) error {
	if err := g.Driver.Create(key, rls); err != nil {
		return err
	}
	g.wrote(rls)
	return nil
}

func (g *recordGuard) Update(key string, rls hrelease.Releaser) error {
	if err := g.Driver.Update(key, rls); err != nil {
		return err
	}
	g.wrote(rls)
	return nil
}

// wrote 记下 Helm 刚写下的记录。摘要按存储驱动的编码规范化（producedDigest），与之后读回的相同。
func (g *recordGuard) wrote(rls hrelease.Releaser) {
	g.mu.Lock()
	defer g.mu.Unlock()
	rel, ok := asRelease(rls)
	if !ok {
		_ = g.reject("Helm wrote an unsupported release record %T", rls)
		return
	}
	d, err := producedDigest(rel)
	if err != nil {
		_ = g.reject("cannot digest the record Helm wrote (revision %d): %v", rel.Version, err)
		return
	}
	g.trusted[d] = true
	if !slices.Contains(g.written, d) {
		g.written = append(g.written, d)
	}
	if rel.Name == g.release {
		g.listed[rel.Version] = d
	}
}

func (g *recordGuard) Get(key string) (hrelease.Releaser, error) {
	rls, err := g.Driver.Get(key)
	if err != nil || !g.verify || !strings.HasPrefix(key, storage.HelmStorageType+"."+g.release+".v") {
		return rls, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	rel, ok := asRelease(rls)
	if !ok {
		return nil, g.reject("Secret %s holds an unsupported release record %T", key, rls)
	}
	if rel.Name != g.release || key != recordKey(g.release, rel.Version) {
		return nil, g.reject("Secret %s holds revision %d of release %q, not the record its name says", key, rel.Version, rel.Name)
	}
	d, err := RecordDigest(rel)
	if err != nil {
		return nil, g.reject("cannot digest the record in Secret %s: %v", key, err)
	}
	if !g.trusted[d] {
		return nil, g.reject("Secret %s (revision %d) holds content the platform did not write", key, rel.Version)
	}
	if l, ok := g.listed[rel.Version]; ok && l != d {
		return nil, g.reject("Secret %s holds other content than the record listed as revision %d", key, rel.Version)
	}
	return rls, nil
}

func (g *recordGuard) Query(labels map[string]string) ([]hrelease.Releaser, error) {
	rls, err := g.Driver.Query(labels)
	if err != nil || !g.verify || labels["name"] != g.release {
		return rls, err
	}
	// 只按 name 与 owner 查的是完整的历史（storage.History、Last）；另带 status 的（Deployed）是其中一部分。
	full := len(labels) == 2 && labels["owner"] == "helm"
	if err := g.checkListed(rls, full); err != nil {
		return nil, err
	}
	return rls, nil
}

func (g *recordGuard) List(filter func(hrelease.Releaser) bool) ([]hrelease.Releaser, error) {
	rls, err := g.Driver.List(filter)
	if err != nil || !g.verify {
		return rls, err
	}
	var ours []hrelease.Releaser
	for _, x := range rls {
		if rel, ok := asRelease(x); ok && rel.Name == g.release {
			ours = append(ours, x)
		}
	}
	if err := g.checkListed(ours, false); err != nil {
		return nil, err
	}
	return rls, nil
}

// checkListed 核对一次列出来的记录；full 为真时它们就是完整的历史，取代 listed。
func (g *recordGuard) checkListed(rls []hrelease.Releaser, full bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	seen := make(map[int]string, len(rls))
	for _, x := range rls {
		rel, ok := asRelease(x)
		if !ok {
			return g.reject("listed an unsupported release record %T", x)
		}
		if rel.Name != g.release {
			return g.reject("a record labeled for this release holds release %q (revision %d)", rel.Name, rel.Version)
		}
		d, err := RecordDigest(rel)
		if err != nil {
			return g.reject("cannot digest listed revision %d: %v", rel.Version, err)
		}
		if !g.trusted[d] {
			return g.reject("listed revision %d holds content the platform did not write", rel.Version)
		}
		if _, dup := seen[rel.Version]; dup {
			return g.reject("several listed records claim revision %d", rel.Version)
		}
		if l, ok := g.listed[rel.Version]; ok && !full && l != d {
			return g.reject("listed revision %d changed during the action", rel.Version)
		}
		seen[rel.Version] = d
	}
	if full {
		g.listed = seen
		return nil
	}
	for v, d := range seen {
		g.listed[v] = d
	}
	return nil
}

// failure 返回动作期间第一次核对失败；没有时为 nil。
func (g *recordGuard) failure() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.err
}

// writtenDigests 返回本次动作里 Helm 写下的记录内容摘要，排序去重。
func (g *recordGuard) writtenDigests() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := slices.Clone(g.written)
	slices.Sort(out)
	return out
}

// stopped 在动作失败后把 recordGuard 的核对失败并到 Helm 的错误上：Helm 读记录时被挡下，它自己的错误
// 文本只说读失败或回滚失败，原因要是 ReasonReleaseRecordChanged。what 说明是什么动作；没有核对失败时原样
// 返回 err。
func (g *recordGuard) stopped(what string, err error) error {
	gerr := g.failure()
	if gerr == nil || err == nil {
		return err
	}
	return &Error{Reason: ReasonReleaseRecordChanged, Err: fmt.Errorf("%s stopped: %w (Helm: %w)", what, gerr, err)}
}
