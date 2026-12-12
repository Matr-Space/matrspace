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
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/go-logr/logr"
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
type View struct {
	Source Source
	// Desired 是合并了同一来源全部分片之后的目标内容。
	Desired []*unstructured.Unstructured
	// Previous 是这些分片上次交给应用器的内容。
	Previous []*unstructured.Unstructured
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
	// Admit 在来源锁内、计划之前调用，返回这次不动的命名空间及原因（RFC 0002 §6.5 的冲突）：命名空间本身与
	// 其中的对象不写、不删、不停用，清单里关于它们的记录原样保留。tenantsync 用它实现命名空间规则表。
	Admit func(ctx context.Context, v View) (hold map[string]string, err error)
}

// Failure 是一个没有写成的对象。
type Failure struct {
	// Object 是 ObjectRef.String() 的写法；与对象无关的失败是 BundleDeployment 名。
	Object  string
	Message string
}

// Result 是一次应用的结果。
type Result struct {
	// Applied 为真表示两步都做完、除冲突外没有失败（TightenOnly 时是第一步做完）。Deleting 时表示清理完成，
	// 拉取模块可以移除终结器。
	Applied bool
	// Objects 是这个 BundleDeployment 内容里的对象数；Failed 是没有写成的个数（含冲突）。
	Objects, Failed int
	// Failures 是冲突之外的失败，按对象排序。
	Failures []Failure
	// Conflicts 是冲突：server-side apply 的字段冲突（租户类不强制接管），以及 Admit 挡下的命名空间。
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

// Init 读回本地清单，并从集群里已应用的 system.impersonation 算出各通道的组清单。在第一次应用之前调用一次。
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

// Apply 应用 b。
func (a *Applier) Apply(ctx context.Context, b Bundle) (Result, error) {
	return a.Sync(ctx, Request{Bundle: b})
}

// Delete 清理带删除时间戳的 b：内容按空处理。Result.Applied 为真时清理完成。
func (a *Applier) Delete(ctx context.Context, b Bundle) (Result, error) {
	return a.Sync(ctx, Request{Bundle: b, Deleting: true})
}

// ErrNoRecord 表示清单里没有这个 BundleDeployment 的记录。
var ErrNoRecord = errors.New("no inventory record")

// ReplayRequest 由清单里的记录组成重放的请求：漂移修正按本地保存的最近一版内容全量重放（RFC 0002 §6.8、
// §6.9），断连期间同样可用。
func (a *Applier) ReplayRequest(uid types.UID, mode Mode) (Request, error) {
	r, ok := a.opts.Inventory.Get(uid)
	if !ok {
		return Request{}, ErrNoRecord
	}
	if r.Corrupt {
		return Request{}, fmt.Errorf("inventory record of %s is unreadable", r.Name)
	}
	objs, err := r.ContentObjects()
	if err != nil {
		return Request{}, err
	}
	return Request{Bundle: Bundle{UID: r.UID, Name: r.Name, Class: r.Class, Epoch: r.Epoch, Generation: r.Generation,
		Digest: r.Digest, Objects: objs}, Mode: mode}, nil
}

// Replay 按清单重放 uid 的最近一版内容。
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
// 第二步，最后更新清单。返回的错误只表示这次没能开始或没能记账（内容不合契约、读不到现状、写不了清单）；
// 对象级的失败在 Result 里。
func (a *Applier) Sync(ctx context.Context, req Request) (Result, error) {
	b := req.Bundle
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
		hold, err = req.Admit(ctx, View{Source: src, Desired: desired, Previous: previous, Recorded: recorded})
		if err != nil {
			return Result{}, err
		}
	}
	held := func(namespace, kind, group, name string) bool {
		if group == "" && kind == kindNamespace {
			_, ok := hold[name]
			return ok
		}
		_, ok := hold[namespace]
		return namespace != "" && ok
	}
	desired = slices.DeleteFunc(desired, func(u *unstructured.Unstructured) bool {
		r := RefOf(u)
		return held(r.Namespace, r.Kind, r.Group, r.Name)
	})
	previous = slices.DeleteFunc(previous, func(u *unstructured.Unstructured) bool {
		r := RefOf(u)
		return held(r.Namespace, r.Kind, r.Group, r.Name)
	})
	active := slices.DeleteFunc(slices.Clone(recorded), func(r ObjectRef) bool { return held(r.Namespace, r.Kind, r.Group, r.Name) })

	liveMap, err := a.readLive(ctx, cl, owner, active, desired)
	if err != nil {
		return Result{}, err
	}
	steps, err := Plan(PlanInput{Live: values(liveMap), Previous: previous, Desired: desired})
	if err != nil {
		return Result{}, err
	}

	// 先写意图：这次可能新建的对象在写进集群之前记进清单。
	next := rec
	next.UID, next.Name, next.Class, next.Source, next.FieldManager = b.UID, b.Name, b.Class, owner, src.FieldManager()
	if req.Deleting {
		// 删除中的分片不再有内容：清理没做完时留下的记录不能被漂移修正拿去重放。
		next.Content = nil
	} else {
		next.Epoch, next.Generation, next.Digest = b.Epoch, b.Generation, b.Digest
		if next.Content, err = encodeContent(own); err != nil {
			return Result{}, err
		}
	}
	next.Objects = unionRefs(rec.Objects, refsOf(own))
	if err := inv.Put(ctx, next); err != nil {
		return Result{}, err
	}

	st := &runState{objects: liveMap, done: map[objKey]bool{}, skip: map[objKey]bool{}}
	impersonation := owner == deliveryv1alpha1.SystemImpersonation
	if impersonation {
		// 收窄先于 RBAC：组清单先收到新旧两版的交集，再写第一步。
		a.narrowGroups(desired, values(liveMap))
	}
	ok := a.run(ctx, cl, src, force, steps.Narrow, st)
	if ok && req.Mode == ModeNormal {
		if a.afterNarrow != nil {
			a.afterNarrow()
		}
		ok = a.run(ctx, cl, src, force, steps.Widen, st)
	}
	for _, r := range steps.Release {
		st.done[r.key()] = true
		delete(st.objects, r.key())
	}
	if impersonation {
		a.setGroups(values(st.objects))
	}

	res := st.result(len(own))
	res.Applied = ok
	if err := a.record(ctx, next, siblings, own, desired, hold, st, ok && req.Mode == ModeNormal, req.Deleting); err != nil {
		return res, err
	}
	return res, nil
}

// syncEmpty 处理既没有来源、也没有对象的应用：只记下版本，删除时去掉记录。
func (a *Applier) syncEmpty(ctx context.Context, req Request) (Result, error) {
	b, inv := req.Bundle, a.opts.Inventory
	if req.Deleting {
		return Result{Applied: true}, inv.Delete(ctx, b.UID)
	}
	rec, _ := inv.Get(b.UID)
	rec.UID, rec.Name, rec.Class = b.UID, b.Name, b.Class
	rec.Epoch, rec.Generation, rec.Digest = b.Epoch, b.Generation, b.Digest
	rec.AppliedGeneration, rec.AppliedDigest = b.Generation, b.Digest
	e := b.Epoch
	rec.AppliedEpoch = &e
	rec.Content = nil
	if req.Mode != ModeNormal {
		return Result{Applied: true}, nil
	}
	return Result{Applied: true}, inv.Put(ctx, rec)
}

// merge 合并同一来源的分片：目标 = 本分片的新内容 ∪ 其余分片记录里的内容（同一对象以本分片为准）。
func merge(own []*unstructured.Unstructured, rec Record, siblings []Record) (desired, previous []*unstructured.Unstructured, recorded []ObjectRef, err error) {
	seen := map[objKey]bool{}
	desired = append(desired, own...)
	for _, u := range own {
		seen[keyOf(u)] = true
	}
	prevSeen := map[objKey]bool{}
	addPrev := func(r Record, intoDesired bool) error {
		objs, err := r.ContentObjects()
		if err != nil {
			return err
		}
		for _, u := range objs {
			k := keyOf(u)
			if !prevSeen[k] {
				prevSeen[k] = true
				previous = append(previous, u)
			}
			if intoDesired && !seen[k] {
				seen[k] = true
				desired = append(desired, u.DeepCopy())
			}
		}
		return nil
	}
	if err := addPrev(rec, false); err != nil {
		return nil, nil, nil, err
	}
	recorded = slices.Clone(rec.Objects)
	for _, s := range siblings {
		if err := addPrev(s, true); err != nil {
			return nil, nil, nil, err
		}
		recorded = unionRefs(recorded, s.Objects)
	}
	return desired, previous, recorded, nil
}

// record 在应用之后更新清单：本分片记下这次内容里的对象，加上仍在集群里、还没清理掉的旧对象；其余分片去掉
// 这次清理掉的对象。挡下的命名空间里的记录原样保留。
func (a *Applier) record(ctx context.Context, next Record, siblings []Record, own, desired []*unstructured.Unstructured,
	hold map[string]string, st *runState, complete, deleting bool) error {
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
		if _, ok := hold[r.Namespace]; ok && r.Namespace != "" {
			return r, true
		}
		if _, ok := hold[r.Name]; ok && r.Group == "" && r.Kind == kindNamespace {
			return r, true
		}
		if st.done[k] {
			return r, false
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

// runState 是执行中的状态：objects 是目前集群里本来源的对象（随写入与删除更新），done 是这次已经清理掉
// （删除、停用、放手）的对象，skip 是这次已经冲突、后面不再碰的对象。
type runState struct {
	objects   map[objKey]*unstructured.Unstructured
	done      map[objKey]bool
	skip      map[objKey]bool
	failures  []Failure
	conflicts []Failure
}

func (s *runState) result(objects int) Result {
	byObject := func(a, b Failure) int {
		if a.Object < b.Object {
			return -1
		}
		if a.Object > b.Object {
			return 1
		}
		return 0
	}
	slices.SortFunc(s.failures, byObject)
	slices.SortFunc(s.conflicts, byObject)
	return Result{Objects: objects, Failed: len(s.failures) + len(s.conflicts), Failures: s.failures, Conflicts: s.conflicts}
}

// conflictError 表示对象被别的来源或别的管理者占着：不强写、不重试，报告 Conflict。
type conflictError struct{ msg string }

func (e *conflictError) Error() string { return e.msg }

// run 依次执行 ops。冲突的对象记下后跳过它后面的操作；其余错误记为失败，返回 false，但继续执行彼此独立的
// 其余操作，一次应用能报告出全部失败。
func (a *Applier) run(ctx context.Context, cl client.Client, src Source, force bool, ops []Op, st *runState) bool {
	ok := true
	for _, op := range ops {
		k := op.Ref.key()
		if st.skip[k] {
			continue
		}
		err := a.exec(ctx, cl, src, force, op, st)
		if err == nil {
			continue
		}
		var ce *conflictError
		if errors.As(err, &ce) || (op.Action == ActionApply || op.Action == ActionDisable) && apierrors.IsConflict(err) {
			st.skip[k] = true
			st.conflicts = append(st.conflicts, Failure{Object: op.Ref.String(), Message: truncate(err.Error())})
			continue
		}
		ok = false
		st.failures = append(st.failures, Failure{Object: op.Ref.String(), Message: truncate(fmt.Sprintf("%s: %v", op.Action, err))})
		a.opts.Log.V(1).Info("apply operation failed", "source", src.Owner, "action", op.Action, "object", op.Ref.String(), "err", err.Error())
	}
	return ok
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
		} else {
			st.objects[k] = obj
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

// ssa 以 src 的字段管理者 server-side apply obj。
//
// 租户类不强制接管（RFC 0002 §6.3）：两个来源（两个企业空间，或企业空间与 tenant.roles）写到同一个字段上时报冲突，
// 不强写。占着字段的若全是平台应用器之外的管理者（成员集群管理员的 kubectl edit、命名空间里的用户先建了同名的
// 绑定），那是漂移或抢注，不是来源之间的冲突：这时强制写回，漂移修正才修得回来（RFC 0002 §6.9“被人放宽的规则
// 改回”），命名空间里的用户也不能靠先建同名对象让平台的绑定一直卡在冲突里。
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
	a.opts.Log.Info("taking back fields written outside the platform", "source", src.Owner, "object", RefOf(obj).String(), "managers", managers)
	return cl.Apply(ctx, client.ApplyConfigurationFromUnstructured(obj), client.FieldOwner(src.FieldManager()), client.ForceOwnership)
}

// platformManager 报告字段管理者是不是平台应用器的某个来源（matr-agent/<来源>）；认不出的名字按平台处理，不强写。
func platformManager(m string) bool {
	return m == "" || strings.HasPrefix(m, names.AgentFieldManager(""))
}

// conflictManagers 从 server-side apply 的 409 里取出占着字段的字段管理者（kube-apiserver 的写法：每个原因
// type 为 FieldManagerConflict，message 为 conflict with "<管理者>"[ using <版本>]）。认不出的原因记为空串。
func conflictManagers(err error) []string {
	var st apierrors.APIStatus
	if !errors.As(err, &st) || st.Status().Details == nil {
		return nil
	}
	var out []string
	for _, c := range st.Status().Details.Causes {
		if c.Type != metav1.CauseTypeFieldManagerConflict {
			continue
		}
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
