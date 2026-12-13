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

package apply

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/go-logr/logr"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

// Bundle 是交给应用器的一个 BundleDeployment：身份、版本与已经取回并核对过摘要的内容（拉取模块用
// internal/delivery/content 解出）。
type Bundle struct {
	UID        types.UID
	Name       string
	Class      deliveryv1alpha1.BundleClass
	Epoch      opsv1alpha1.EpochRef
	Generation int64
	Digest     string
	Objects    []*unstructured.Unstructured
}

// BundleFrom 由 BundleDeployment 与它解出的内容组成 Bundle。
func BundleFrom(bd *deliveryv1alpha1.BundleDeployment, objs []*unstructured.Unstructured) Bundle {
	b := Bundle{UID: bd.UID, Name: bd.Name, Class: bd.Spec.Class, Epoch: bd.Spec.Epoch, Generation: bd.Generation, Objects: objs}
	if g := bd.Spec.Source.Generated; g != nil {
		b.Digest = g.Digest
	}
	return b
}

// Mode 是一次应用的范围。
type Mode int

const (
	// ModeNormal 做两步。
	ModeNormal Mode = iota
	// ModeTightenOnly 只做第一步（删除、收窄、补回限制），用于断连超过最长离线时间之后的漂移修正：被人删掉的
	// 配额与 NetworkPolicy 重新建出，被人放宽的规则改回，被人删掉的角色与绑定不重建（RFC 0002 §6.9）。
	ModeTightenOnly
)

// View 是一次应用开始时、在来源锁内看到的输入，交给 Request.Admit 核对。
//
// 这里有意不给“上次的内容”：清单里的内容在应用之前就先写成了新一版（先写意图），上一次没做完时它不是集群里
// 的样子。一个命名空间还归不归本来源，要看集群里的对象本身（归属标签与字段归属，见 OwnsLabel）。
type View struct {
	Source Source
	// Desired 是合并了同一来源全部分片之后的目标内容。
	Desired []*unstructured.Unstructured
	// Recorded 是清单里这个来源的全部对象。
	Recorded []ObjectRef
}

// Request 是一次应用。
type Request struct {
	Bundle Bundle
	// Deleting 为真表示这个 BundleDeployment 带删除时间戳：内容按空处理（同一来源其余分片里的对象不动），
	// 清理完成后去掉它的清单记录（RFC 0002 §6.3 的删除、§6.5“整个分片被删除”）。
	Deleting bool
	Mode     Mode
	// Admit 在来源锁内、计划之前调用，返回这次不动的命名空间及原因（RFC 0002 §6.5 的冲突）：命名空间本身不写、
	// 不删、不停用，其中的对象也不写，清单里关于它们的记录原样保留；只有删除整个分片时，本分片记着、其余分片
	// 不再列的授权与配额照样删掉（删它们只会收窄权限，留下的同名绑定会被以后同名的组继承，RFC 0002 §6.9）。
	// 每个挡下的、本分片内容或记录里有的命名空间在 Result.Conflicts 里报一条。
	//
	// 租户类必须带 Admit（tenantsync 的命名空间规则表），否则 Sync 返回 ErrNoNamespacePolicy：没有它，租户内容
	// 会写进别人认领的或没有归属的命名空间。
	Admit func(ctx context.Context, v View) (hold map[string]string, err error)
}

// ErrNoNamespacePolicy 表示租户类的请求没有带命名空间规则表（Request.Admit）。租户类内容经 tenantsync 应用。
var ErrNoNamespacePolicy = errors.New("apply: tenant content needs the namespace rule table (Request.Admit); apply it through tenantsync")

// ErrRecordUnreadable 表示本地清单里这个 BundleDeployment 的记录确定读不回来（Record.Corrupt）：它应用过哪些
// 对象不知道，不能把“读不到”当成“没有”（RFC 0002 §6.9）——删除时不报告清理完成，终结器要留着；应用时不拿新
// 记录取代它，否则它记着、还没清理的对象就丢了。
var ErrRecordUnreadable = errors.New("inventory record unreadable")

// Failure 是一个没有写成的对象。
type Failure struct {
	// Object 是 ObjectRef.String() 的写法；与对象无关的失败是 BundleDeployment 名。
	Object  string
	Message string
}

// Result 是一次应用的结果。
type Result struct {
	// Applied 为真表示这次要做的都做完、除冲突外没有失败（TightenOnly 时只是第一步做完）。Deleting 时表示清理
	// 完成，拉取模块可以移除终结器。
	Applied bool
	// Complete 为真表示两步都做完（Applied 且不是 TightenOnly）：只有这时这一版才算已应用，FillStatus 才写
	// appliedGeneration、appliedDigest 与 Ready。
	Complete bool
	// Objects 是这个 BundleDeployment 内容里的对象数；Failed 是没有写成的个数（含冲突）。
	Objects, Failed int
	// Failures 是冲突之外的失败，按对象排序。
	Failures []Failure
	// Conflicts 是冲突：server-side apply 的字段冲突（租户类不强制接管）、租户类内容点名而集群里已有、不带本来源
	// 标记的对象（不接管），以及 Admit 挡下的命名空间。
	Conflicts []Failure
	// NamespacesDeleting、NamespacesDeleted 是租户分片里显式删除的命名空间的进度，由 tenantsync 填写。
	NamespacesDeleting, NamespacesDeleted []string
}

// Options 是应用器的组成部分。
type Options struct {
	// System 是 matr-applier-system 身份的客户端，Tenant 是 matr-applier-tenant 身份的客户端（RFC 0002 §7.1；
	// hub 上是 matr-system 里的同名身份，K-31）。客户端要带能按需刷新的 RESTMapper。
	System, Tenant client.Client
	// Inventory 是本地清单，用之前先 Init。
	Inventory *Inventory
	Log       logr.Logger
}

// Applier 是应用器。方法可以并发调用：同一来源的应用串行，不同来源并行。
type Applier struct {
	opts Options

	mu      sync.Mutex
	sources map[string]*sync.Mutex

	groupsMu sync.RWMutex
	groups   map[names.Channel]GroupSet // nil：还不知道

	// afterNarrow 只给测试用：第一步做完、第二步开始之前调用，测试在这里读中间状态。
	afterNarrow func()
}

// New 返回应用器。
func New(o Options) (*Applier, error) {
	if o.System == nil || o.Tenant == nil || o.Inventory == nil {
		return nil, errors.New("apply: System, Tenant and Inventory are required")
	}
	return &Applier{opts: o, sources: map[string]*sync.Mutex{}}, nil
}

// Inventory 返回本地清单（只读用途：拉取模块据此判断代数倒退与孤儿）。
func (a *Applier) Inventory() *Inventory { return a.opts.Inventory }

// Init 读回本地清单（Inventory.Load，会 fence、接手清单），并从集群里已应用的 system.impersonation 算出各通道
// 的组清单。拿到主身份之后、第一次应用之前调用；Init 成功之前什么都不应用（先写意图时清单返回 ErrNotLoaded，
// Sync 不写集群）。
//
// Init 失败时在进程内带退避重试，不要退出进程：读清单遇到暂时性错误（apiserver 抖动、503、超时）时装载按设计
// 失败（把完好的记录当成读不回来，它记着的待清理对象就没有人管了，S9），退出进程只会把一次抖动变成崩溃循环。
// 只在持有主身份时调用（包括重试）：Init 换掉清单的写入者，另一个仍在工作的 agent 由此被接手。Sync 返回
// ErrFenced 时本实例已被接手（新选出的 agent 在它之后 Init 过），应当停下（交出主身份或退出进程），不要再 Init
// 抢回来。
func (a *Applier) Init(ctx context.Context) error {
	if err := a.opts.Inventory.Load(ctx); err != nil {
		return err
	}
	for _, r := range a.opts.Inventory.Records() {
		if r.Source != deliveryv1alpha1.SystemImpersonation || r.Corrupt {
			continue
		}
		live, err := a.readLive(ctx, a.opts.System, r.Source, r.Objects, nil)
		if err != nil {
			// 读不到现状时用清单里的内容：它可能比现状宽，宽出来的组在 impersonation 时被拒绝，失败方向是关闭。
			a.opts.Log.Error(err, "cannot read applied impersonation shards; using the inventory content")
			objs, cerr := r.ContentObjects()
			if cerr != nil {
				return cerr
			}
			a.setGroups(objs)
			continue
		}
		a.setGroups(values(live))
	}
	return nil
}

// Apply 应用 b。租户类要带命名空间规则表，经 tenantsync 应用；这里只接系统类，租户类返回 ErrNoNamespacePolicy。
func (a *Applier) Apply(ctx context.Context, b Bundle) (Result, error) {
	return a.Sync(ctx, Request{Bundle: b})
}

// Delete 清理带删除时间戳的 b：内容按空处理。Result.Applied 为真时清理完成。租户类同 Apply，经 tenantsync。
func (a *Applier) Delete(ctx context.Context, b Bundle) (Result, error) {
	return a.Sync(ctx, Request{Bundle: b, Deleting: true})
}

// ErrNoRecord 表示清单里没有这个 BundleDeployment 的记录。
var ErrNoRecord = errors.New("no inventory record")

// ErrRecordDeleting 表示这条记录属于一个正在删除的 BundleDeployment：它没有内容可重放，清理由拉取模块重试
// Delete 完成。
var ErrRecordDeleting = errors.New("inventory record belongs to a bundle deployment being deleted")

// ReplayRequest 由清单里的记录组成重放的请求：漂移修正按本地保存的最近一版内容全量重放（RFC 0002 §6.8、
// §6.9），断连期间同样可用。租户类的请求要再带上 Admit（tenantsync.Replay）。
func (a *Applier) ReplayRequest(uid types.UID, mode Mode) (Request, error) {
	r, ok := a.opts.Inventory.Get(uid)
	if !ok {
		return Request{}, ErrNoRecord
	}
	if r.Corrupt {
		return Request{}, fmt.Errorf("%w: %s", ErrRecordUnreadable, r.Name)
	}
	if r.Deleting {
		return Request{}, fmt.Errorf("%w: %s", ErrRecordDeleting, r.Name)
	}
	objs, err := r.ContentObjects()
	if err != nil {
		return Request{}, err
	}
	return Request{Bundle: Bundle{UID: r.UID, Name: r.Name, Class: r.Class, Epoch: r.Epoch, Generation: r.Generation,
		Digest: r.Digest, Objects: objs}, Mode: mode}, nil
}

// Replay 按清单重放 uid 的最近一版内容。租户类同 Apply，经 tenantsync。
func (a *Applier) Replay(ctx context.Context, uid types.UID, mode Mode) (Result, error) {
	req, err := a.ReplayRequest(uid, mode)
	if err != nil {
		return Result{}, err
	}
	return a.Sync(ctx, req)
}

func (a *Applier) lockSource(owner string) func() {
	a.mu.Lock()
	m, ok := a.sources[owner]
	if !ok {
		m = &sync.Mutex{}
		a.sources[owner] = m
	}
	a.mu.Unlock()
	m.Lock()
	return m.Unlock
}

func (a *Applier) clientFor(class deliveryv1alpha1.BundleClass) (client.Client, bool) {
	if class == deliveryv1alpha1.BundleClassSystem {
		return a.opts.System, true
	}
	return a.opts.Tenant, false
}

// Sync 做一次应用：核对内容，合并同一来源的分片，读现状，Admit，计划，先把要写的对象记进清单，第一步，
// 第二步，最后更新清单。返回的错误只表示这次没能开始或没能记账（租户类没有带 Admit、内容不合契约、读不到现状、
// 写不了清单、记录读不回来、清单已被接手 ErrFenced）；对象级的失败在 Result 里。
func (a *Applier) Sync(ctx context.Context, req Request) (Result, error) {
	b := req.Bundle
	if b.Class == deliveryv1alpha1.BundleClassTenant && req.Admit == nil {
		return Result{}, ErrNoNamespacePolicy
	}
	inv := a.opts.Inventory
	cl, force := a.clientFor(b.Class)

	var own []*unstructured.Unstructured
	owner := ""
	if !req.Deleting {
		var err error
		own, owner, err = ValidateContent(b.Class, b.Name, b.Objects)
		if err != nil {
			return Result{Objects: len(b.Objects), Failed: len(b.Objects), Failures: []Failure{{Object: b.Name, Message: err.Error()}}}, err
		}
	}
	if owner == "" {
		rec, _ := inv.Get(b.UID)
		owner = rec.Source
	}
	if owner == "" {
		// 从来没有应用出过对象、这次也没有对象（空的企业空间分片、system.registration 等）。
		return a.syncEmpty(ctx, req)
	}
	unlock := a.lockSource(owner)
	defer unlock()

	rec, hadRec := inv.Get(b.UID)
	if hadRec && rec.Corrupt {
		// 装载时确定读不回来（分片缺失、摘要不符、解不开）。先重读一次：装载与另一个写入者换记录撞在一起时，
		// 读到的是已经被换掉的分片，重读就好了。重读遇到暂时性错误返回错误，这次不应用，下次重试。
		if err := inv.reload(ctx); err != nil {
			return Result{}, fmt.Errorf("re-read the inventory record of %s: %w", b.Name, err)
		}
		rec, hadRec = inv.Get(b.UID)
	}
	if hadRec && rec.Corrupt {
		// 仍然读不回来：它应用过哪些对象不知道。删除时清理不了，也不能报告清理完成，否则拉取模块会移除终结器、
		// 对象永远留下；应用时也不能拿新记录取代它，否则它记着、还没清理的对象（内容里已经删掉、上次没删成的
		// 绑定，包括 cluster-admin 的）从此没有人记得，状态却报告就绪。按来源标签列出对象来重建清理范围不行：
		// RFC 0002 §6.8 只清理记在清单里、且带本来源标记的对象。两种情况都要人工确认（RFC 0002 §6.9“读不到
		// 不等于没有”）。
		what := "applied over"
		if req.Deleting {
			what = "cleaned up"
		}
		err := fmt.Errorf("%w: %s; the objects it applied are unknown, so it is not %s until the record is repaired "+
			"(remove the objects labeled %s=%s that no other bundle deployment lists, then the record)",
			ErrRecordUnreadable, b.Name, what, deliveryv1alpha1.LabelOwner, owner)
		return Result{Objects: len(b.Objects), Failed: len(b.Objects), Failures: []Failure{{Object: b.Name, Message: truncate(err.Error())}}}, err
	}
	if hadRec && rec.Source != "" && rec.Source != owner {
		err := invalidf("%s used to apply as %q, now as %q", b.Name, rec.Source, owner)
		return Result{Failures: []Failure{{Object: b.Name, Message: err.Error()}}}, err
	}
	var siblings []Record
	for _, r := range inv.Records() {
		if r.Source != owner || r.UID == b.UID {
			continue
		}
		if r.Class != b.Class || (workspaceShard(b.Name) && workspaceName(r.Name) != workspaceName(b.Name)) {
			err := invalidf("%s claims source %q already used by %s", b.Name, owner, r.Name)
			return Result{Failures: []Failure{{Object: b.Name, Message: err.Error()}}}, err
		}
		if !r.Corrupt {
			siblings = append(siblings, r)
		}
	}
	src := Source{Owner: owner, Class: b.Class}

	desired, previous, recorded, err := merge(own, rec, siblings)
	if err != nil {
		return Result{}, err
	}
	var hold map[string]string
	if req.Admit != nil {
		hold, err = req.Admit(ctx, View{Source: src, Desired: desired, Recorded: recorded})
		if err != nil {
			return Result{}, err
		}
	}
	held := func(k objKey) bool {
		_, ok := hold[k.scope()]
		return ok && k.scope() != ""
	}
	// 删除整个分片时，挡下的命名空间里本分片记着、其余分片不再列的对象以后没有人清理：按停用的规则处理（授权与
	// 配额删掉，其余从清单里放手），命名空间本身不动。
	orphan := map[objKey]bool{}
	orphaned := map[string]bool{}
	if req.Deleting && len(hold) > 0 {
		others := map[objKey]bool{}
		for _, u := range desired {
			others[keyOf(u)] = true
		}
		for _, s := range siblings {
			for _, r := range s.Objects {
				others[r.key()] = true
			}
		}
		for _, r := range rec.Objects {
			if k := r.key(); held(k) && !k.isNamespace() && !others[k] {
				orphan[k] = true
				orphaned[k.namespace] = true
			}
		}
	}
	desired = slices.DeleteFunc(desired, func(u *unstructured.Unstructured) bool { return held(keyOf(u)) })
	previous = slices.DeleteFunc(previous, func(u *unstructured.Unstructured) bool { return held(keyOf(u)) })
	active := slices.DeleteFunc(slices.Clone(recorded), func(r ObjectRef) bool { return held(r.key()) && !orphan[r.key()] })

	liveMap, err := a.readLive(ctx, cl, owner, active, desired)
	if err != nil {
		return Result{}, err
	}
	// 租户类不接管别人的对象：内容里点名、集群里已有、却不带本来源标记的对象（命名空间里的用户抢先建的同名
	// 绑定、成员集群管理员去掉了标记的配额、别的企业空间的对象）各报一条冲突，这次不进计划——不在第一步对它
	// 求交集收窄，也不在第二步强制写。护栏 1 本来就拒绝租户应用身份改不带 tenant.* 来源标签的对象；交给
	// apiserver 去拒绝，403 会被当成失败（RFC 0002 §7.2 护栏 1 对应用器的要求：不接管，按冲突上报）。命名空间
	// 不在此列：它们归命名空间规则表管（Request.Admit），看的是归属标签 matrspace.com/owner。
	foreign := map[objKey]Failure{}
	if b.Class == deliveryv1alpha1.BundleClassTenant {
		foreign = foreignObjects(owner, desired, liveMap)
		for k := range foreign {
			delete(liveMap, k)
		}
		isForeign := func(u *unstructured.Unstructured) bool { _, ok := foreign[keyOf(u)]; return ok }
		desired = slices.DeleteFunc(desired, isForeign)
		previous = slices.DeleteFunc(previous, isForeign)
	}
	steps, err := Plan(PlanInput{Live: values(liveMap), Previous: previous, Desired: desired, FieldManager: src.FieldManager(), Orphaned: orphaned})
	if err != nil {
		return Result{}, err
	}

	// 先写意图：这次可能新建的对象在写进集群之前记进清单。
	next := rec
	next.UID, next.Name, next.Class, next.Source, next.FieldManager = b.UID, b.Name, b.Class, owner, src.FieldManager()
	next.Deleting = req.Deleting
	if req.Deleting {
		// 删除中的分片不再有内容：同一来源其余分片的合并、组索引与漂移修正都不再算它。
		next.Content, next.Pending = nil, nil
	} else {
		next.Epoch, next.Generation, next.Digest = b.Epoch, b.Generation, b.Digest
		if next.Content, err = encodeContent(own); err != nil {
			return Result{}, err
		}
		next.Pending = pendingRefs(rec, own)
	}
	next.Objects = unionRefs(rec.Objects, refsOf(own))
	if err := inv.Put(ctx, next); err != nil {
		return Result{}, err
	}

	st := newRunState(liveMap, b.Class == deliveryv1alpha1.BundleClassTenant)
	for k, f := range foreign {
		st.unfinished[k] = true
		if ns := k.scope(); ns != "" {
			st.troubled[ns] = true
		}
		st.conflicts = append(st.conflicts, f)
	}
	if b.Class == deliveryv1alpha1.BundleClassTenant {
		// Admit 读过命名空间之后、读现状之前，命名空间可能已被别人认领（两个分片在释放与重新认领时同时列着它）。
		// 计划把已有命名空间里的配额等约束放在第一步、早于命名空间本身的写入，所以按现状再核对一次归属值：
		// 不一致的命名空间连同其中的对象这次一律不写。
		for _, d := range desired {
			k := keyOf(d)
			l := liveMap[k]
			if !k.isNamespace() || l == nil {
				continue
			}
			if got, want := l.GetLabels()[names.LabelNamespaceOwner], d.GetLabels()[names.LabelNamespaceOwner]; got != "" && got != want {
				st.skip[k], st.unfinished[k], st.troubled[k.name] = true, true, true
				st.blocked[k.name] = blockedNamespace{conflict: true}
				st.conflicts = append(st.conflicts, Failure{Object: RefOf(d).String(),
					Message: fmt.Sprintf("namespace is claimed by %s, not by %s; nothing is written into it", got, want)})
			}
		}
	}
	impersonation := owner == deliveryv1alpha1.SystemImpersonation
	if impersonation {
		// 收窄先于 RBAC：组清单先收到新旧两版的交集，再写第一步。
		a.narrowGroups(desired, values(liveMap))
	}
	st.narrowing = true
	ok := a.run(ctx, cl, src, force, steps.Narrow, st)
	st.narrowing = false
	if ok && req.Mode == ModeNormal {
		// 第一步在某个命名空间里有对象级的失败（只有租户类，见 run）：那个命名空间的第二步这次不做，其余命名空间
		// 照做。一个命名空间里的收窄没做完，放宽同一命名空间里的绑定可能比新旧两版都宽。别的命名空间里，给那里
		// 没收回访问的主体新增或放宽访问的操作也不做（st.held，见 widensHeld）：否则内容把一个组的绑定从这个命名
		// 空间挪到另一个时，旧的删不掉、新的照建，这个组两边都有。
		for ns := range st.local {
			st.deferred[ns] = true
		}
		if a.afterNarrow != nil {
			a.afterNarrow()
		}
		ok = a.run(ctx, cl, src, force, steps.Widen, st)
	}
	// 放手的对象随所在命名空间：命名空间停用或删除做成了才放手；删除分片时挡下的命名空间，其中的删除都做成了
	// 才放手。没做成的留在清单里，重试时还能清理。
	for _, r := range steps.Release {
		ns := r.Namespace
		if st.done[objKey{kind: kindNamespace, name: ns}] || orphaned[ns] && !st.troubled[ns] {
			st.done[r.key()] = true
			delete(st.objects, r.key())
		}
	}
	if impersonation {
		a.setGroups(values(st.objects))
	}

	// 挡下的命名空间：本分片内容或记录里有的各报一条冲突（内容里删掉了、记录里还有的也报，删除分片时也报）；
	// 内容里落在其中的对象记为没有写成。其余分片的由它们自己报告。
	mine := map[string]bool{}
	for _, r := range rec.Objects {
		mine[r.key().scope()] = true
	}
	heldObjects := 0
	for _, u := range own {
		k := keyOf(u)
		mine[k.scope()] = true
		if held(k) {
			heldObjects++
			st.unfinished[k] = true
		}
	}
	nsConflicts := 0
	for _, ns := range sortedKeys(hold) {
		if ns != "" && mine[ns] {
			nsConflicts++
			st.conflicts = append(st.conflicts, Failure{Object: ObjectRef{Version: "v1", Kind: kindNamespace, Name: ns}.String(), Message: truncate(hold[ns])})
		}
	}

	res := st.result(len(own))
	// Failed 数的是没有写成的内容对象：一条命名空间冲突代表其中全部内容对象。
	res.Failed += heldObjects - nsConflicts
	// 对象级的失败不挡住别的命名空间（ok 仍为真），但这一版仍算没做完。
	res.Applied = ok && len(res.Failures) == 0
	res.Complete = res.Applied && req.Mode == ModeNormal
	if err := a.record(ctx, next, siblings, own, desired, held, st, res.Complete, req.Deleting); err != nil {
		return res, err
	}
	return res, nil
}

// syncEmpty 处理既没有来源、也没有对象的应用：只记下版本，删除时去掉记录。
func (a *Applier) syncEmpty(ctx context.Context, req Request) (Result, error) {
	b, inv := req.Bundle, a.opts.Inventory
	res := Result{Applied: true, Complete: req.Mode == ModeNormal}
	if req.Deleting {
		return res, inv.Delete(ctx, b.UID)
	}
	rec, _ := inv.Get(b.UID)
	rec.UID, rec.Name, rec.Class = b.UID, b.Name, b.Class
	rec.Epoch, rec.Generation, rec.Digest = b.Epoch, b.Generation, b.Digest
	rec.AppliedGeneration, rec.AppliedDigest = b.Generation, b.Digest
	e := b.Epoch
	rec.AppliedEpoch = &e
	rec.Content, rec.Pending = nil, nil
	if req.Mode != ModeNormal {
		return res, nil
	}
	return res, inv.Put(ctx, rec)
}

// merge 合并同一来源的分片：目标 = 本分片的新内容 ∪ 其余分片记录里的内容（同一对象以本分片为准）。
//
// previous 是计划判断“内容没变、不必再写”的基准：只取记录里已经确认写成的对象（不在 Record.Pending 里的）。
// 先写意图之后、没做完之前的内容只是目标，集群里可能还是旧版或新旧之间的样子；拿它当基准，重试时新版去掉的
// 字段（标签、选择器里的键）会被当作已经去掉。任何一条记录把一个对象记为待定，它就没有基准。
func merge(own []*unstructured.Unstructured, rec Record, siblings []Record) (desired, previous []*unstructured.Unstructured, recorded []ObjectRef, err error) {
	seen := map[objKey]bool{}
	desired = append(desired, own...)
	for _, u := range own {
		seen[keyOf(u)] = true
	}
	base := map[objKey]*unstructured.Unstructured{}
	unknown := map[objKey]bool{}
	add := func(r Record, intoDesired bool) error {
		objs, err := r.ContentObjects()
		if err != nil {
			return err
		}
		pending := make(map[objKey]bool, len(r.Pending))
		for _, p := range r.Pending {
			pending[p.key()] = true
		}
		for _, u := range objs {
			k := keyOf(u)
			switch {
			case pending[k]:
				unknown[k] = true
			case base[k] == nil:
				base[k] = u
			}
			if intoDesired && !seen[k] {
				seen[k] = true
				desired = append(desired, u.DeepCopy())
			}
		}
		return nil
	}
	if err := add(rec, false); err != nil {
		return nil, nil, nil, err
	}
	recorded = slices.Clone(rec.Objects)
	for _, s := range siblings {
		if err := add(s, true); err != nil {
			return nil, nil, nil, err
		}
		recorded = unionRefs(recorded, s.Objects)
	}
	for k, u := range base {
		if !unknown[k] {
			previous = append(previous, u)
		}
	}
	slices.SortFunc(previous, func(x, y *unstructured.Unstructured) int { return compareRefs(RefOf(x), RefOf(y)) })
	return desired, previous, recorded, nil
}

// pendingRefs 返回 own 里还没有确认写成的对象：上一条记录里已经待定的，加上内容与上一版不同的（新增的也算）。
// 上一版读不出来时全部待定。
func pendingRefs(rec Record, own []*unstructured.Unstructured) []ObjectRef {
	last := map[objKey]*unstructured.Unstructured{}
	if objs, err := rec.ContentObjects(); err == nil {
		for _, u := range objs {
			last[keyOf(u)] = u
		}
	}
	was := make(map[objKey]bool, len(rec.Pending))
	for _, r := range rec.Pending {
		was[r.key()] = true
	}
	var out []ObjectRef
	for _, u := range own {
		k := keyOf(u)
		if l := last[k]; was[k] || l == nil || !sameContent(l, u) {
			out = append(out, RefOf(u))
		}
	}
	slices.SortFunc(out, compareRefs)
	return out
}

// record 在应用之后更新清单：本分片记下这次内容里的对象，加上仍在集群里、还没清理掉的旧对象；其余分片去掉
// 这次清理掉的对象。挡下的命名空间里没有清理掉的记录原样保留。Pending 在两步都做完时清空，再记上这次没有
// 写成的内容对象。
func (a *Applier) record(ctx context.Context, next Record, siblings []Record, own, desired []*unstructured.Unstructured,
	held func(objKey) bool, st *runState, complete, deleting bool) error {
	inv := a.opts.Inventory
	ownKeys := map[objKey]bool{}
	for _, u := range own {
		ownKeys[keyOf(u)] = true
	}
	desiredKeys := map[objKey]bool{}
	for _, u := range desired {
		desiredKeys[keyOf(u)] = true
	}
	keep := func(r ObjectRef) (ObjectRef, bool) {
		k := r.key()
		if st.done[k] {
			return r, false
		}
		if held(k) {
			return r, true
		}
		if u, ok := st.objects[k]; ok {
			r.UID = u.GetUID()
			if r.Version == "" {
				r.Version = u.GroupVersionKind().Version
			}
			return r, true
		}
		// 不在集群里：内容里还有的留着（下次重试），没有的去掉。
		return r, ownKeys[k]
	}
	var objs []ObjectRef
	for _, r := range next.Objects {
		k := r.key()
		if !ownKeys[k] && desiredKeys[k] {
			continue // 由同一来源的其余分片记着
		}
		if r, ok := keep(r); ok {
			objs = append(objs, r)
		}
	}
	slices.SortFunc(objs, compareRefs)
	next.Objects = objs

	pending := map[objKey]bool{}
	if !complete {
		for _, r := range next.Pending {
			pending[r.key()] = true
		}
	}
	for k := range st.unfinished {
		pending[k] = true
	}
	next.Pending = nil
	for _, u := range own {
		if pending[keyOf(u)] {
			next.Pending = append(next.Pending, RefOf(u))
		}
	}
	slices.SortFunc(next.Pending, compareRefs)
	if complete {
		next.AppliedGeneration, next.AppliedDigest = next.Generation, next.Digest
		e := next.Epoch
		next.AppliedEpoch = &e
	}
	for _, s := range siblings {
		changed := false
		s.Objects = slices.DeleteFunc(s.Objects, func(r ObjectRef) bool {
			if st.done[r.key()] {
				changed = true
				return true
			}
			return false
		})
		if changed {
			if err := inv.Put(ctx, s); err != nil {
				return err
			}
		}
	}
	if deleting && complete {
		return inv.Delete(ctx, next.UID)
	}
	return inv.Put(ctx, next)
}

// runState 是执行中的状态。
type runState struct {
	// objects 是目前集群里本来源的对象（随写入与删除更新）。
	objects map[objKey]*unstructured.Unstructured
	// done 是这次已经清理掉（删除、停用、放手）的对象；skip 是这次已经冲突或被挡下、后面不再碰的对象。
	done, skip map[objKey]bool
	// unfinished 是这次没有写成（失败、冲突、被挡下）的对象，记进清单的 Pending。
	unfinished map[objKey]bool
	// blocked 是这次 Namespace 本身没有写成（应用、停用、删除失败或冲突）的命名空间：其中的对象这次两步都不再
	// 写、不再删。Admit 读过之后别的来源抢先建了这个命名空间时，这样不会把本来源的绑定写进别人的命名空间
	// （RFC 0002 §6.5“任何应用顺序都不越界”）。
	blocked map[string]blockedNamespace
	// troubled 是这次有对象没有处理成的命名空间：它不停用，其中其余对象也不从清单里放手，命名空间留着归属标签，
	// 重试时还能在护栏 1 之内把剩下的绑定删掉。
	troubled map[string]bool
	// tenant 为真时（租户类）命名空间是隔离的单位：命名空间里一个对象被拒绝（准入策略、RBAC、校验），只影响
	// 这个命名空间，见 run。local 是这样失败过的命名空间；deferred 是第二步因此不做的命名空间（第一步之后从
	// local 抄来）。
	tenant          bool
	local, deferred map[string]bool
	// narrowing 为真时 run 在做第一步。held 是第一步因只影响所在命名空间的失败（见 run）而没有收回的访问的主体，
	// 值是那个命名空间：第二步不在别处给它们新增或放宽访问（见 widensHeld）。
	narrowing bool
	held      map[subjectKey]string

	failures, conflicts []Failure
}

// blockedNamespace 记命名空间本身没有写成的原因：conflict 为冲突，local 为只影响这个命名空间的失败（见 run）。
type blockedNamespace struct{ conflict, local bool }

func newRunState(live map[objKey]*unstructured.Unstructured, tenant bool) *runState {
	return &runState{objects: live, done: map[objKey]bool{}, skip: map[objKey]bool{}, unfinished: map[objKey]bool{},
		blocked: map[string]blockedNamespace{}, troubled: map[string]bool{}, tenant: tenant,
		local: map[string]bool{}, deferred: map[string]bool{}, held: map[subjectKey]string{}}
}

func (s *runState) result(objects int) Result {
	byObject := func(a, b Failure) int { return strings.Compare(a.Object, b.Object) }
	slices.SortFunc(s.failures, byObject)
	slices.SortFunc(s.conflicts, byObject)
	return Result{Objects: objects, Failed: len(s.failures) + len(s.conflicts), Failures: s.failures, Conflicts: s.conflicts}
}

// conflictError 表示对象被别的来源或别的管理者占着：不强写、不重试，报告 Conflict。
type conflictError struct{ msg string }

func (e *conflictError) Error() string { return e.msg }

// run 依次执行 ops。冲突的对象记下后跳过它后面的操作；其余错误记为失败，返回 false，但继续执行彼此独立的
// 其余操作，一次应用能报告出全部失败。命名空间之间的依赖：Namespace 本身没有写成时，其中的对象不再处理；
// 命名空间里有对象没有删成时，不停用这个命名空间（停用去掉归属标签之后，护栏 1 不再允许租户应用身份在其中
// 删除，剩下的绑定就再也清不掉了）。
//
// 租户类里，命名空间里的一个对象被 apiserver 确定地拒绝（403：准入策略、RBAC；422：校验）是这个命名空间自己
// 的事：记为失败，这个命名空间的第二步不做（Sync 据 st.local 设 st.deferred），但不返回 false，别的命名空间的
// 第二步照做。这类拒绝每次重试都一样，按整个来源算，一个命名空间里的一个对象就让整个企业空间在这个集群上
// 再也加不了新环境、新绑定。集群级对象（ClusterRole 的收窄、ClusterRoleBinding）与暂时性错误仍按整个来源算：
// 前者别的命名空间里的绑定会引用到，后者重试就好。
//
// 这是对 RFC 0002 §6.8“成功后第二步才做新增与放宽”的修订（不是 RFC 没写到的选择）：租户类的“先收窄后新增”
// 按命名空间成立。为了不让访问借此挪到别处，第一步在命名空间 A 里这样没做成的收窄（删绑定、绑定去掉主体、
// Role 收窄）把没收回访问的主体记进 st.held；第二步在别的命名空间里给这些主体新增或放宽访问的操作（新增
// 或放宽绑定、放宽它们绑着的角色）同样不做、记为失败，A 里的收窄做成之后的重试再做。
func (a *Applier) run(ctx context.Context, cl client.Client, src Source, force bool, ops []Op, st *runState) bool {
	ok := true
	for _, op := range ops {
		k := op.Ref.key()
		if st.skip[k] {
			continue
		}
		ns := k.scope()
		if ns != "" && st.deferred[ns] {
			st.skip[k], st.unfinished[k], st.troubled[ns] = true, true, true
			st.failures = append(st.failures, Failure{Object: op.Ref.String(),
				Message: fmt.Sprintf("skipped: step 1 did not finish in namespace %s, so nothing is widened in it in this attempt", ns)})
			continue
		}
		if b, blocked := st.blocked[ns]; blocked && !k.isNamespace() {
			st.skip[k], st.unfinished[k], st.troubled[ns] = true, true, true
			f := Failure{Object: op.Ref.String(), Message: fmt.Sprintf("skipped: namespace %s was not written in this attempt", ns)}
			switch {
			case b.conflict:
				st.conflicts = append(st.conflicts, f)
			case b.local:
				st.local[ns] = true
				st.hold(op)
				st.failures = append(st.failures, f)
			default:
				ok = false
				st.failures = append(st.failures, f)
			}
			continue
		}
		if who, where := st.widensHeld(op); who != "" {
			st.skip[k], st.unfinished[k] = true, true
			if ns != "" {
				st.troubled[ns] = true
			}
			st.failures = append(st.failures, Failure{Object: op.Ref.String(), Message: fmt.Sprintf(
				"held back: it would widen the access of %s, which step 1 did not take away in namespace %s in this attempt", who, where)})
			continue
		}
		if op.Action == ActionDisable && st.troubled[ns] {
			// 只关乎这个命名空间：它留着归属标签与剩下的对象，别的命名空间不受影响。原因若是整个来源的失败，
			// ok 已经为假。
			if st.tenant {
				st.local[ns] = true
			} else {
				ok = false
			}
			st.skip[k], st.unfinished[k] = true, true
			st.failures = append(st.failures, Failure{Object: op.Ref.String(),
				Message: "not disabled: objects in it were not removed; it keeps its owner label so that a retry can still remove them"})
			continue
		}
		err := a.exec(ctx, cl, src, force, op, st)
		if err == nil {
			continue
		}
		st.unfinished[k] = true
		if ns != "" {
			st.troubled[ns] = true
		}
		var ce *conflictError
		conflict := errors.As(err, &ce) || (op.Action == ActionApply || op.Action == ActionDisable) && apierrors.IsConflict(err)
		local := !conflict && st.tenant && ns != "" && refused(err)
		if k.isNamespace() {
			st.blocked[ns] = blockedNamespace{conflict: conflict, local: local}
		}
		if conflict {
			st.skip[k] = true
			st.conflicts = append(st.conflicts, Failure{Object: op.Ref.String(), Message: truncate(err.Error())})
			continue
		}
		if local {
			// 同一对象在第二步的操作（交集之后的新内容、roleRef 变了之后的重建）这次也不做，不再重复报告。
			st.local[ns], st.skip[k] = true, true
			st.hold(op)
		} else {
			ok = false
		}
		st.failures = append(st.failures, Failure{Object: op.Ref.String(), Message: truncate(fmt.Sprintf("%s: %v", op.Action, err))})
		a.opts.Log.V(1).Info("apply operation failed", "source", src.Owner, "action", op.Action, "object", op.Ref.String(), "err", err.Error())
	}
	return ok
}

// refused 报告 err 是 apiserver 对这个对象的确定拒绝（重试也一样）：403（准入策略、RBAC、正在删除的命名空间）
// 或 422（校验）。
func refused(err error) bool {
	return apierrors.IsForbidden(err) || apierrors.IsInvalid(err)
}

// bindingFields 是 RoleBinding 与 ClusterRoleBinding 里 hold 与 widensHeld 关心的两个字段。
type bindingFields struct {
	RoleRef  rbacv1.RoleRef   `json:"roleRef"`
	Subjects []rbacv1.Subject `json:"subjects"`
}

// bindingOf 解出 u（RoleBinding 或 ClusterRoleBinding）的 roleRef 与主体；u 为空或不是绑定时第二个返回值为假。
func bindingOf(u *unstructured.Unstructured) (bindingFields, bool) {
	var b bindingFields
	if u == nil || !isBinding(categoryOf(u.GroupVersionKind().Group, u.GetKind())) || fromUnstructured(u, &b) != nil {
		return bindingFields{}, false
	}
	return b, true
}

func isBinding(c category) bool { return c == catRoleBinding || c == catClusterRoleBinding }

// hold 记下第一步的操作 op 因只影响所在命名空间的失败没有做成时，没有收回的访问的主体（见 run）：删除绑定或
// 去掉绑定里的主体时是集群里现有、op 要写的配置里没有的主体；收窄 Role 时是这个命名空间里绑着它的主体。
func (s *runState) hold(op Op) {
	if !s.narrowing {
		return
	}
	k, ns := op.Ref.key(), op.Ref.Namespace
	switch c := categoryOf(op.Ref.Group, op.Ref.Kind); {
	case isBinding(c):
		cur, ok := bindingOf(s.objects[k])
		if !ok {
			return
		}
		next, _ := bindingOf(op.Object) // 删除时没有配置：现有的主体都没收回
		for _, sub := range cur.Subjects {
			if !subjectsSubset([]rbacv1.Subject{sub}, next.Subjects) {
				s.holdSubject(sub, ns)
			}
		}
	case c == catRole:
		for _, sub := range s.boundTo(rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: op.Ref.Kind, Name: op.Ref.Name}, ns) {
			s.holdSubject(sub, ns)
		}
	}
}

func (s *runState) holdSubject(sub rbacv1.Subject, ns string) {
	if _, ok := s.held[keyOfSubject(sub)]; !ok {
		s.held[keyOfSubject(sub)] = ns
	}
}

// boundTo 返回本来源现有的绑定里绑着 ref 的主体，按主体排序（失败消息每次相同，状态不来回变）。ns 不为空时
// 只看这个命名空间里的 RoleBinding（ref 是 Role）。
func (s *runState) boundTo(ref rbacv1.RoleRef, ns string) []rbacv1.Subject {
	var out []rbacv1.Subject
	for k, u := range s.objects {
		if ns != "" && k.namespace != ns {
			continue
		}
		if b, ok := bindingOf(u); ok && b.RoleRef == ref {
			out = append(out, b.Subjects...)
		}
	}
	slices.SortFunc(out, func(a, b rbacv1.Subject) int {
		x, y := keyOfSubject(a), keyOfSubject(b)
		return cmp.Or(cmp.Compare(x.kind, y.kind), cmp.Compare(x.apiGroup, y.apiGroup), cmp.Compare(x.namespace, y.namespace), cmp.Compare(x.name, y.name))
	})
	return out
}

// widensHeld 报告第二步的操作 op 会不会给 st.held 里的主体新增或放宽访问：新增或改写的绑定里有集群里现有的
// 同一绑定（roleRef 相同）还没有的这类主体，或者放宽的 Role、ClusterRole 被本来源的绑定绑给了这类主体。会时
// 返回主体与它没收回访问的命名空间。
func (s *runState) widensHeld(op Op) (who, where string) {
	if s.narrowing || len(s.held) == 0 || op.Action != ActionApply {
		return "", ""
	}
	held := func(subs []rbacv1.Subject) (string, string) {
		for _, sub := range subs {
			if ns, ok := s.held[keyOfSubject(sub)]; ok {
				if sub.Kind == rbacv1.ServiceAccountKind {
					return sub.Kind + " " + sub.Namespace + "/" + sub.Name, ns
				}
				return sub.Kind + " " + sub.Name, ns
			}
		}
		return "", ""
	}
	switch c := categoryOf(op.Ref.Group, op.Ref.Kind); {
	case isBinding(c):
		next, ok := bindingOf(op.Object)
		if !ok {
			return "", ""
		}
		added := next.Subjects
		if cur, had := bindingOf(s.objects[op.Ref.key()]); had && cur.RoleRef == next.RoleRef {
			added = slices.DeleteFunc(slices.Clone(next.Subjects), func(sub rbacv1.Subject) bool {
				return subjectsSubset([]rbacv1.Subject{sub}, cur.Subjects)
			})
		}
		return held(added)
	case c == catRole || c == catClusterRole:
		return held(s.boundTo(rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: op.Ref.Kind, Name: op.Ref.Name}, op.Ref.Namespace))
	}
	return "", ""
}

// foreignObjects 返回租户类内容 desired 里、集群里已有却不带本来源标记 owner 的对象（命名空间除外），值是要
// 报告的冲突。
func foreignObjects(owner string, desired []*unstructured.Unstructured, live map[objKey]*unstructured.Unstructured) map[objKey]Failure {
	out := map[objKey]Failure{}
	for _, d := range desired {
		k := keyOf(d)
		l := live[k]
		if l == nil || k.isNamespace() || l.GetLabels()[deliveryv1alpha1.LabelOwner] == owner {
			continue
		}
		out[k] = Failure{Object: RefOf(d).String(), Message: truncate(foreignMessage(l, owner))}
	}
	return out
}

// foreignMessage 说明 live 为什么不是本来源 owner 的对象：带着别的来源标记，或没有标记（列出写过它的字段管理者）。
func foreignMessage(live *unstructured.Unstructured, owner string) string {
	if v := live.GetLabels()[deliveryv1alpha1.LabelOwner]; v != "" {
		return fmt.Sprintf("object exists labeled %s=%s, not %s; it is not taken over", deliveryv1alpha1.LabelOwner, v, owner)
	}
	var managers []string
	for _, m := range live.GetManagedFields() {
		if !slices.Contains(managers, m.Manager) {
			managers = append(managers, m.Manager)
		}
	}
	slices.Sort(managers)
	return fmt.Sprintf("object exists without %s=%s (written by %s); it is not taken over",
		deliveryv1alpha1.LabelOwner, owner, strings.Join(managers, ", "))
}

func (a *Applier) exec(ctx context.Context, cl client.Client, src Source, force bool, op Op, st *runState) error {
	k := op.Ref.key()
	switch op.Action {
	case ActionApply, ActionDisable:
		if op.Action == ActionDisable && op.Live.GetLabels()[deliveryv1alpha1.LabelOwner] != src.Owner {
			return &conflictError{fmt.Sprintf("namespace is not marked %s=%s; not disabling it", deliveryv1alpha1.LabelOwner, src.Owner)}
		}
		obj := op.Object.DeepCopy()
		if op.Action == ActionApply {
			setOwnerLabel(obj, src.Owner)
		}
		if err := a.ssa(ctx, cl, src, force, obj); err != nil {
			return err
		}
		if op.Action == ActionDisable {
			delete(st.objects, k)
			st.done[k] = true
			return nil
		}
		st.objects[k] = obj
		// obj 已是 apiserver 的响应。命名空间写完要确实带着内容给出的归属值，才往里面写对象：写入与 Admit 读之间
		// 隔着一段时间，这里是最后一道核对。
		if k.isNamespace() {
			if want, got := op.Object.GetLabels()[names.LabelNamespaceOwner], obj.GetLabels()[names.LabelNamespaceOwner]; got != want {
				return &conflictError{fmt.Sprintf("namespace carries %s=%q after the apply, not %q; nothing is written into it", names.LabelNamespaceOwner, got, want)}
			}
		}
		return nil

	case ActionDelete:
		if op.Live.GetLabels()[deliveryv1alpha1.LabelOwner] != src.Owner {
			return &conflictError{fmt.Sprintf("object exists without %s=%s; not deleting it", deliveryv1alpha1.LabelOwner, src.Owner)}
		}
		if err := deleteExact(ctx, cl, op.Live); err != nil {
			return err
		}
		delete(st.objects, k)
		st.done[k] = true
		return nil

	case ActionDeleteNamespace:
		cur := st.objects[k]
		if cur == nil {
			st.done[k] = true
			return nil
		}
		if !deletionRequested(cur) {
			return fmt.Errorf("namespace does not carry %s: %s yet", names.AnnotationNamespaceDeletion, names.NamespaceDeletionRequested)
		}
		if err := deleteExact(ctx, cl, cur); err != nil {
			return err
		}
		delete(st.objects, k)
		st.done[k] = true
		return nil
	}
	return fmt.Errorf("unknown action %q", op.Action)
}

// claimField 是 server-side apply 冲突原因里命名空间归属标签的字段路径。
var claimField = ".metadata.labels." + names.LabelNamespaceOwner

// ssa 以 src 的字段管理者 server-side apply obj。
//
// 租户类不强制接管（RFC 0002 §6.3）：两个来源（两个企业空间，或企业空间与 tenant.roles）写到同一个字段上时报冲突，
// 不强写。占着字段的若全是平台应用器之外的管理者（成员集群管理员的 kubectl edit），而对象本身带着本来源的标记，
// 那是漂移，不是来源之间的冲突：这时强制写回，漂移修正才修得回来（RFC 0002 §6.9“被人放宽的规则改回”）。对象
// 不带本来源标记（命名空间里的用户抢先建的同名绑定）时不强写、报冲突：那不是平台的对象，护栏 1 也不许租户应用
// 身份接管它（Sync 在计划之前就把这类对象剔除了，这里核对的是读现状之后才被人建出来的）。命名空间不看来源标记，
// 但归属标签例外：占着它的不论是谁，都说明命名空间在 Admit 读过之后被别人认领了（手工认领、导入工具），那是
// 别人的命名空间，报冲突。
func (a *Applier) ssa(ctx context.Context, cl client.Client, src Source, force bool, obj *unstructured.Unstructured) error {
	opts := []client.ApplyOption{client.FieldOwner(src.FieldManager())}
	if force {
		opts = append(opts, client.ForceOwnership)
	}
	// 出错时响应不会写进 obj，重试仍用原来的配置。
	err := cl.Apply(ctx, client.ApplyConfigurationFromUnstructured(obj), opts...)
	if force || !apierrors.IsConflict(err) {
		return err
	}
	managers := conflictManagers(err)
	if len(managers) == 0 || slices.ContainsFunc(managers, platformManager) {
		return &conflictError{fmt.Sprintf("fields are owned by another source (%s): %v", strings.Join(managers, ", "), err)}
	}
	if slices.Contains(conflictFields(err), claimField) {
		return &conflictError{fmt.Sprintf("namespace was claimed outside the platform (%s owns %s): %v", strings.Join(managers, ", "), names.LabelNamespaceOwner, err)}
	}
	if !keyOf(obj).isNamespace() {
		cur := &unstructured.Unstructured{}
		cur.SetGroupVersionKind(obj.GroupVersionKind())
		if err := cl.Get(ctx, client.ObjectKeyFromObject(obj), cur); err != nil {
			return fmt.Errorf("read %s before taking back its fields: %w", RefOf(obj), err)
		}
		if cur.GetLabels()[deliveryv1alpha1.LabelOwner] != src.Owner {
			return &conflictError{foreignMessage(cur, src.Owner)}
		}
	}
	a.opts.Log.Info("taking back fields written outside the platform", "source", src.Owner, "object", RefOf(obj).String(), "managers", managers)
	return cl.Apply(ctx, client.ApplyConfigurationFromUnstructured(obj), client.FieldOwner(src.FieldManager()), client.ForceOwnership)
}

// platformManager 报告字段管理者是不是平台应用器的某个来源（matr-agent/<来源>）；认不出的名字按平台处理，不强写。
func platformManager(m string) bool {
	return m == "" || strings.HasPrefix(m, names.AgentFieldManager(""))
}

// conflictCauses 返回 server-side apply 的 409 里的字段冲突原因。
func conflictCauses(err error) []metav1.StatusCause {
	var st apierrors.APIStatus
	if !errors.As(err, &st) || st.Status().Details == nil {
		return nil
	}
	var out []metav1.StatusCause
	for _, c := range st.Status().Details.Causes {
		if c.Type == metav1.CauseTypeFieldManagerConflict {
			out = append(out, c)
		}
	}
	return out
}

// conflictManagers 从 server-side apply 的 409 里取出占着字段的字段管理者（kube-apiserver 的写法：每个原因
// type 为 FieldManagerConflict，message 为 conflict with "<管理者>"[ using <版本>]）。认不出的原因记为空串。
func conflictManagers(err error) []string {
	var out []string
	for _, c := range conflictCauses(err) {
		name := ""
		if rest, ok := strings.CutPrefix(c.Message, "conflict with "); ok {
			if q, err := strconv.QuotedPrefix(rest); err == nil {
				name, _ = strconv.Unquote(q)
			}
		}
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// conflictFields 从 server-side apply 的 409 里取出冲突的字段路径（kube-apiserver 的写法：.metadata.labels.<键>）。
func conflictFields(err error) []string {
	var out []string
	for _, c := range conflictCauses(err) {
		out = append(out, c.Field)
	}
	return out
}

// deleteExact 删除 live 这一个对象（UID 前置条件）：不存在或已被同名的新对象取代时什么也不做。
func deleteExact(ctx context.Context, cl client.Client, live *unstructured.Unstructured) error {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(live.GroupVersionKind())
	obj.SetNamespace(live.GetNamespace())
	obj.SetName(live.GetName())
	var opts []client.DeleteOption
	if uid := live.GetUID(); uid != "" {
		opts = append(opts, client.Preconditions{UID: &uid})
	}
	opts = append(opts, client.PropagationPolicy(metav1.DeletePropagationBackground))
	err := cl.Delete(ctx, obj, opts...)
	if apierrors.IsNotFound(err) || apierrors.IsConflict(err) {
		return nil
	}
	return err
}

// maxGetsPerKind 是一个种类里逐个 GET 的上限：内容里点名、集群里还没带本来源标记的对象（第一次应用、接管）
// 超过它时改为不带选择器列一次。
const maxGetsPerKind = 20

// readLive 读现状：清单里记着、集群里带本来源标记的对象（按种类各列一次，标签选择器），加上内容里点名的
// 对象（不论标记：第一次应用时还没有标记，计划要以集群里已有的写法为基准）。
func (a *Applier) readLive(ctx context.Context, cl client.Client, owner string, recorded []ObjectRef,
	desired []*unstructured.Unstructured) (map[objKey]*unstructured.Unstructured, error) {
	type want struct {
		ref     ObjectRef
		desired bool
	}
	byGVK := map[schema.GroupVersionKind]map[objKey]*want{}
	add := func(r ObjectRef, d bool) {
		gvk := r.GVK()
		gvk.Version = "v1" // 白名单里的种类都只有 v1；清单里早期记录的版本缺省时也按 v1 读
		if byGVK[gvk] == nil {
			byGVK[gvk] = map[objKey]*want{}
		}
		w, ok := byGVK[gvk][r.key()]
		if !ok {
			w = &want{ref: r}
			byGVK[gvk][r.key()] = w
		}
		w.desired = w.desired || d
	}
	for _, r := range recorded {
		add(r, false)
	}
	for _, u := range desired {
		add(RefOf(u), true)
	}

	out := map[objKey]*unstructured.Unstructured{}
	gvks := make([]schema.GroupVersionKind, 0, len(byGVK))
	for g := range byGVK {
		gvks = append(gvks, g)
	}
	slices.SortFunc(gvks, func(x, y schema.GroupVersionKind) int {
		return compareRefs(ObjectRef{Group: x.Group, Kind: x.Kind}, ObjectRef{Group: y.Group, Kind: y.Kind})
	})
	for _, gvk := range gvks {
		wants := byGVK[gvk]
		items, err := list(ctx, cl, gvk, client.MatchingLabels{deliveryv1alpha1.LabelOwner: owner})
		if err != nil {
			return nil, err
		}
		for _, u := range items {
			if _, ok := wants[keyOf(u)]; ok {
				out[keyOf(u)] = u
			}
		}
		var missing []ObjectRef
		for k, w := range wants {
			if w.desired && out[k] == nil {
				missing = append(missing, w.ref)
			}
		}
		if len(missing) > maxGetsPerKind {
			all, err := list(ctx, cl, gvk)
			if err != nil {
				return nil, err
			}
			for _, u := range all {
				if w, ok := wants[keyOf(u)]; ok && w.desired && out[keyOf(u)] == nil {
					out[keyOf(u)] = u
				}
			}
			continue
		}
		for _, r := range missing {
			u := &unstructured.Unstructured{}
			u.SetGroupVersionKind(gvk)
			err := cl.Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: r.Name}, u)
			switch {
			case apierrors.IsNotFound(err):
			case err != nil:
				return nil, fmt.Errorf("read %s: %w", r, err)
			default:
				out[r.key()] = u
			}
		}
	}
	return out, nil
}

func list(ctx context.Context, cl client.Client, gvk schema.GroupVersionKind, opts ...client.ListOption) ([]*unstructured.Unstructured, error) {
	l := &unstructured.UnstructuredList{}
	l.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
	if err := cl.List(ctx, l, opts...); err != nil {
		return nil, fmt.Errorf("list %s: %w", gvk.Kind, err)
	}
	out := make([]*unstructured.Unstructured, len(l.Items))
	for i := range l.Items {
		u := &l.Items[i]
		u.SetGroupVersionKind(gvk)
		out[i] = u
	}
	return out, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func values(m map[objKey]*unstructured.Unstructured) []*unstructured.Unstructured {
	out := make([]*unstructured.Unstructured, 0, len(m))
	for _, u := range m {
		out = append(out, u)
	}
	slices.SortFunc(out, func(x, y *unstructured.Unstructured) int { return compareRefs(RefOf(x), RefOf(y)) })
	return out
}

func refsOf(objs []*unstructured.Unstructured) []ObjectRef {
	out := make([]ObjectRef, len(objs))
	for i, u := range objs {
		out[i] = RefOf(u)
	}
	return out
}

// unionRefs 返回 a ∪ b（按键去重，a 里的写法优先）。
func unionRefs(a, b []ObjectRef) []ObjectRef {
	seen := make(map[objKey]bool, len(a)+len(b))
	out := make([]ObjectRef, 0, len(a)+len(b))
	for _, l := range [][]ObjectRef{a, b} {
		for _, r := range l {
			if !seen[r.key()] {
				seen[r.key()] = true
				out = append(out, r)
			}
		}
	}
	return out
}

// maxMessageBytes 是 status.failures[].message 的上限（BundleDeployment 的 CRD 校验）。
const maxMessageBytes = 512

// truncate 把 s 截到 maxMessageBytes 字节以内，不截断 UTF-8 字符。
func truncate(s string) string {
	if len(s) <= maxMessageBytes {
		return s
	}
	const ell = "…"
	cut := maxMessageBytes - len(ell)
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut] + ell
}
