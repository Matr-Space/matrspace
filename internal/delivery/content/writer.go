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

package content

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
)

// FieldManager 是 Writer 写 BundleDeployment 与 ConfigMap 时默认的字段管理者（集成计划 K-23：内容控制器
// 的字段管理者）。
const FieldManager = "matr-content-controller"

// AnnotationPreviousParts 记在 BundleDeployment 上：上一版内容（agent 已应用的那一版）的摘要与片名。
// 值是 JSON：{"digest":"sha256:…","configMaps":["bdc-…",…]}。Writer 靠它实现“保留两版”（RFC 0002 §6.4）：
// 新一版下发到 agent 报告应用之前，已应用的一版的片不回收。
const AnnotationPreviousParts = "delivery.matrspace.com/previous-parts"

// Writer 的错误。
var (
	// ErrNoHubEpoch 表示 HubEpoch/current 不存在：BundleDeployment 必须带纪元（RFC 0002 §6.3、§12.1），
	// 纪元由安装或集群控制器创建，调用方稍后重试。
	ErrNoHubEpoch = errors.New("HubEpoch/current does not exist")
	// ErrBeingDeleted 表示 BundleDeployment 正在删除（等 agent 清理后移除终结器），删除完成之前不能写新内容。
	ErrBeingDeleted = errors.New("the bundle deployment is being deleted")
	// ErrPartTerminating 表示同名的片 ConfigMap 正在删除，等它消失后重试。
	ErrPartTerminating = errors.New("a content ConfigMap with the same name is being deleted")
	// ErrNoReader 表示 Writer.Reader 为空（调用方的缺陷，见 Writer.Reader）。
	ErrNoReader = errors.New("content.Writer needs an uncached Reader (mgr.GetAPIReader())")
)

// Writer 把生成内容写进 hub 上集群命名空间里的 BundleDeployment 与不可变 ConfigMap（MC-09；K-21）。
//
// 写入的顺序保证 agent 不会读到指向不存在的片的 BundleDeployment（首次创建除外，见 Sync）：先建好新片，
// 再改 BundleDeployment，最后回收不再需要的片。
//
// 回收规则（RFC 0002 §6.4“保留两版”）：保留当前 spec 引用的片；若 agent 已应用的是上一版（status.appliedDigest
// 等于 AnnotationPreviousParts 记的摘要）且不是当前版，另保留上一版的片。一版正在下发、尚未应用就被更新的
// 一版取代时，它的片随即回收。agent 报告应用了当前版之后，上一版的片回收，注解删除。所以调用方要在
// BundleDeployment 的 status 变化时再调一次 Sync（内容控制器 watch BundleDeployment）。
//
// 同一命名空间里两个 BundleDeployment 的某一片内容相同时，它们共用同一个 ConfigMap（名字只由片摘要决定）：
// ConfigMap 带每个引用它的 BundleDeployment 的 ownerReference；回收时只去掉自己的那条，没有别的属主时才删。
// BundleDeployment 被删除后，Kubernetes 的垃圾回收按 ownerReference 删掉只属于它的片。
//
// 权限（hub 的 controller-manager）：集群命名空间里 configmaps 的 get、list、create、patch、delete（按集群
// 命名空间的 RoleBinding，K-36）；bundledeployments 的 get、create、update；hubepochs 的 get。Client 带缓存时
// 另要 bundledeployments 与 hubepochs 的 list、watch（内容控制器本来就 watch 它们）。
//
// 每次 Sync 读 ConfigMap 的量：按名 GET 本 BundleDeployment 的各片（要核对内容，至多 5 片），再按标签 LIST
// 本命名空间里的片，LIST 只取元数据（PartialObjectMetadata），不随集群里分片的数目把全部片的字节读一遍。
type Writer struct {
	// Client 用于写，以及读 BundleDeployment 与 HubEpoch（可以是带缓存的 client：读到旧值时写入会因
	// resourceVersion 冲突失败，调用方重试）。
	Client client.Client
	// Reader 用于读 ConfigMap，必填，且必须不带缓存：用 mgr.GetAPIReader()（K-36）。controller-manager 没有
	// 集群范围的 ConfigMap 权限，也不该为生成内容在内存里缓存全部 ConfigMap；把 manager 带缓存的 client 放在
	// 这里，第一次读就会起一个集群范围的 ConfigMap（或其元数据）informer。为空时 Sync 返回 ErrNoReader，而不
	// 退回 Client。
	Reader client.Reader
	// FieldManager 是写入时的字段管理者，为空时用 FieldManager 常量。
	FieldManager string
}

// Option 是 Sync 的可选项。
type Option func(*syncOptions)

type syncOptions struct {
	annotations map[string]string
}

// WithAnnotation 让 Sync 把 BundleDeployment 的注解 key 设为 value；value 为空时删除这个注解。没有经
// WithAnnotation 给出的注解不动。例：system.impersonation 上的 iam.matrspace.com/mcp-policy（K-37）。
func WithAnnotation(key, value string) Option {
	return func(o *syncOptions) {
		if o.annotations == nil {
			o.annotations = map[string]string{}
		}
		o.annotations[key] = value
	}
}

// Sync 编码 objs，写成命名空间 ns 里名为 name 的 BundleDeployment（类别 class、优先级 priority）及其片，
// 返回内容摘要与是否写了 BundleDeployment。见 SyncEncoded。
func (w *Writer) Sync(ctx context.Context, ns, name string, class deliveryv1alpha1.BundleClass, priority int32,
	objs []*unstructured.Unstructured, opts ...Option) (digest string, changed bool, err error) {
	enc, err := Encode(objs)
	if err != nil {
		return "", false, err
	}
	return w.SyncEncoded(ctx, ns, name, class, priority, enc, opts...)
}

// SyncEncoded 把已编码的内容写进 BundleDeployment。调用方可以先对一个集群的全部内容 Encode、按字节预算
// （Encoded.Size）判断之后再写。
//
//   - BundleDeployment 不存在：创建它（带终结器 delivery.matrspace.com/agent-cleanup 与当前纪元），再建片。
//     这是唯一一种 agent 可能先看到 BundleDeployment、后看到片的情形，agent 取不到片时重试。
//   - 已存在：先建好新片，摘要变了才改 spec.source.generated；纪元与 HubEpoch/current 不同时改 spec.epoch
//     （内容不变、hub 恢复后放行的情形，RFC 0002 §12.1；集群是否已放行由调用方判断，未放行的集群不要调用
//     Sync）；priority、终结器与 WithAnnotation 给的注解不同则一并改。changed 表示写了 BundleDeployment。
//   - 最后按 Writer 文档里的规则回收片。
//
// 正在删除的 BundleDeployment 返回 ErrBeingDeleted；类别与已有对象不同返回错误（类别不可变）。
func (w *Writer) SyncEncoded(ctx context.Context, ns, name string, class deliveryv1alpha1.BundleClass, priority int32,
	enc *Encoded, opts ...Option) (digest string, changed bool, err error) {
	if w.Reader == nil {
		return "", false, ErrNoReader
	}
	if class != deliveryv1alpha1.BundleClassSystem && class != deliveryv1alpha1.BundleClassTenant {
		return "", false, fmt.Errorf("class %s does not carry generated content", class)
	}
	if prefix := strings.ToLower(string(class)) + "."; !strings.HasPrefix(name, prefix) {
		return "", false, fmt.Errorf("bundle deployment %q of class %s must be named %s<use>", name, class, prefix)
	}
	if enc == nil || len(enc.Parts) == 0 {
		return "", false, errors.New("nothing encoded")
	}
	var o syncOptions
	for _, opt := range opts {
		opt(&o)
	}
	if _, ok := o.annotations[AnnotationPreviousParts]; ok {
		return "", false, fmt.Errorf("annotation %s is managed by the writer", AnnotationPreviousParts)
	}

	epoch, err := w.epoch(ctx)
	if err != nil {
		return "", false, err
	}
	parts, err := w.resolveParts(ctx, ns, enc)
	if err != nil {
		return "", false, err
	}

	var bd deliveryv1alpha1.BundleDeployment
	err = w.Client.Get(ctx, types.NamespacedName{Namespace: ns, Name: name}, &bd)
	switch {
	case apierrors.IsNotFound(err):
		bd = deliveryv1alpha1.BundleDeployment{
			ObjectMeta: metav1.ObjectMeta{
				Namespace:  ns,
				Name:       name,
				Finalizers: []string{deliveryv1alpha1.AgentCleanupFinalizer},
			},
			Spec: deliveryv1alpha1.BundleDeploymentSpec{
				Class:    class,
				Epoch:    epoch,
				Source:   deliveryv1alpha1.BundleSource{Generated: source(enc.Digest, parts)},
				Priority: priority,
			},
		}
		setAnnotations(&bd, o.annotations)
		if err := w.Client.Create(ctx, &bd, w.fieldOwner()); err != nil {
			return "", false, fmt.Errorf("create bundle deployment %s/%s: %w", ns, name, err)
		}
		if err := w.materialize(ctx, &bd, parts); err != nil {
			return "", false, err
		}
		return enc.Digest, true, nil
	case err != nil:
		return "", false, fmt.Errorf("get bundle deployment %s/%s: %w", ns, name, err)
	}

	if bd.DeletionTimestamp != nil {
		return "", false, fmt.Errorf("%w: %s/%s", ErrBeingDeleted, ns, name)
	}
	if bd.Spec.Class != class {
		return "", false, fmt.Errorf("bundle deployment %s/%s has class %s, not %s (the class is immutable)", ns, name, bd.Spec.Class, class)
	}
	if err := w.materialize(ctx, &bd, parts); err != nil {
		return "", false, err
	}

	updated := bd.DeepCopy()
	old := bd.Spec.Source.Generated
	if old == nil || old.Digest != enc.Digest || !samePartNames(old.Parts, parts) {
		setPrevious(updated, nextPrevious(&bd, enc.Digest))
		updated.Spec.Source.Generated = source(enc.Digest, parts)
	}
	updated.Spec.Epoch = epoch
	updated.Spec.Priority = priority
	controllerutil.AddFinalizer(updated, deliveryv1alpha1.AgentCleanupFinalizer)
	setAnnotations(updated, o.annotations)
	if prev := previous(updated); prev != nil && !keepPrevious(updated, prev) {
		setPrevious(updated, nil)
	}
	if !equality.Semantic.DeepEqual(&bd, updated) {
		if err := w.Client.Update(ctx, updated, w.fieldOwner()); err != nil {
			return "", false, fmt.Errorf("update bundle deployment %s/%s: %w", ns, name, err)
		}
		changed = true
	}
	if err := w.collect(ctx, updated); err != nil {
		return "", false, err
	}
	return enc.Digest, changed, nil
}

func (w *Writer) fieldOwner() client.FieldOwner {
	if w.FieldManager != "" {
		return client.FieldOwner(w.FieldManager)
	}
	return client.FieldOwner(FieldManager)
}

// epoch 读 HubEpoch/current。
func (w *Writer) epoch(ctx context.Context) (opsv1alpha1.EpochRef, error) {
	var e opsv1alpha1.HubEpoch
	if err := w.Client.Get(ctx, types.NamespacedName{Name: opsv1alpha1.HubEpochName}, &e); err != nil {
		if apierrors.IsNotFound(err) {
			return opsv1alpha1.EpochRef{}, ErrNoHubEpoch
		}
		return opsv1alpha1.EpochRef{}, fmt.Errorf("get HubEpoch/%s: %w", opsv1alpha1.HubEpochName, err)
	}
	return e.Spec.EpochRef, nil
}

// resolvedPart 是一片与命名空间里同名的 ConfigMap（若有）。
type resolvedPart struct {
	Part
	existing *corev1.ConfigMap // 同名、内容核对无误的 ConfigMap；为空时要新建
	replace  *corev1.ConfigMap // 同名但内容不对的 ConfigMap，要先删掉再建
}

// resolveParts 按片名查已有的 ConfigMap。已有且内容核对无误时沿用它的字节：换了 Go 版本后同样的片可能
// 压缩出不同的字节，而 ConfigMap 不可变，spec 里记的 size 必须是已有 ConfigMap 的。
func (w *Writer) resolveParts(ctx context.Context, ns string, enc *Encoded) ([]resolvedPart, error) {
	parts := make([]resolvedPart, 0, len(enc.Parts))
	for _, p := range enc.Parts {
		rp := resolvedPart{Part: p}
		var cm corev1.ConfigMap
		err := w.Reader.Get(ctx, types.NamespacedName{Namespace: ns, Name: p.Name}, &cm)
		switch {
		case apierrors.IsNotFound(err):
		case err != nil:
			return nil, fmt.Errorf("get ConfigMap %s/%s: %w", ns, p.Name, err)
		case cm.DeletionTimestamp != nil:
			return nil, fmt.Errorf("%w: %s/%s", ErrPartTerminating, ns, p.Name)
		default:
			data, err := PartData(&cm)
			if err == nil {
				err = VerifyPart(data, p.Digest)
			}
			if err != nil {
				rp.replace = &cm
				break
			}
			rp.existing = &cm
			rp.Data = data
			rp.Size = int64(len(data))
		}
		parts = append(parts, rp)
	}
	return parts, nil
}

// materialize 让每一片都有 ConfigMap，并带 bd 的 ownerReference。
func (w *Writer) materialize(ctx context.Context, bd *deliveryv1alpha1.BundleDeployment, parts []resolvedPart) error {
	ref := ownerRef(bd)
	for i := range parts {
		p := &parts[i]
		if p.replace != nil {
			// 同名的 ConfigMap 内容不对（被人建错，或者写到一半）：不可变，只能删掉重建。
			err := w.Client.Delete(ctx, p.replace, client.Preconditions{UID: &p.replace.UID, ResourceVersion: &p.replace.ResourceVersion})
			if err != nil && !apierrors.IsNotFound(err) {
				return fmt.Errorf("delete corrupt ConfigMap %s/%s: %w", p.replace.Namespace, p.replace.Name, err)
			}
			p.replace = nil
		}
		if p.existing != nil {
			if hasOwner(p.existing, bd.UID) {
				continue
			}
			patched := p.existing.DeepCopy()
			patched.OwnerReferences = append(patched.OwnerReferences, ref)
			if err := w.Client.Patch(ctx, patched, client.MergeFromWithOptions(p.existing, client.MergeFromWithOptimisticLock{}), w.fieldOwner()); err != nil {
				return fmt.Errorf("add owner to ConfigMap %s/%s: %w", p.existing.Namespace, p.existing.Name, err)
			}
			p.existing = patched
			continue
		}
		immutable := true
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Namespace:       bd.Namespace,
				Name:            p.Name,
				Labels:          map[string]string{deliveryv1alpha1.LabelBundleDeployment: bd.Name},
				OwnerReferences: []metav1.OwnerReference{ref},
			},
			Immutable:  &immutable,
			BinaryData: map[string][]byte{deliveryv1alpha1.ContentKey: p.Data},
		}
		if err := w.Client.Create(ctx, cm, w.fieldOwner()); err != nil {
			if apierrors.IsAlreadyExists(err) {
				// 刚被删掉的同名对象还没消失，或者并发的另一次 Sync 刚建了它：下次 Sync 再核对。
				return fmt.Errorf("%w: %s/%s: %w", ErrPartTerminating, bd.Namespace, p.Name, err)
			}
			return fmt.Errorf("create ConfigMap %s/%s: %w", bd.Namespace, p.Name, err)
		}
		p.existing = cm
	}
	return nil
}

// collect 回收 bd 不再需要的片：去掉 bd 的 ownerReference，没有别的属主时删除。只列元数据：回收只看名字、UID、
// resourceVersion、属主与删除时间戳，不需要片的内容（每片至多 900 KiB）。
func (w *Writer) collect(ctx context.Context, bd *deliveryv1alpha1.BundleDeployment) error {
	keep := map[string]bool{}
	if g := bd.Spec.Source.Generated; g != nil {
		for _, p := range g.Parts {
			keep[p.ConfigMapName] = true
		}
	}
	if prev := previous(bd); prev != nil && keepPrevious(bd, prev) {
		for _, n := range prev.ConfigMaps {
			keep[n] = true
		}
	}
	var list metav1.PartialObjectMetadataList
	list.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("ConfigMapList"))
	if err := w.Reader.List(ctx, &list, client.InNamespace(bd.Namespace), client.HasLabels{deliveryv1alpha1.LabelBundleDeployment}); err != nil {
		return fmt.Errorf("list content ConfigMaps in %s: %w", bd.Namespace, err)
	}
	for i := range list.Items {
		m := &list.Items[i]
		if keep[m.Name] || !hasOwner(m, bd.UID) || m.DeletionTimestamp != nil {
			continue
		}
		var others []metav1.OwnerReference
		for _, r := range m.OwnerReferences {
			if r.UID != bd.UID {
				others = append(others, r)
			}
		}
		// 写操作用只带元数据的 ConfigMap：删除只要名字与前提条件；两个只差 ownerReferences 的对象算出的合并
		// 补丁只含 ownerReferences 与（乐观锁的）resourceVersion。
		cm := &corev1.ConfigMap{ObjectMeta: *m.ObjectMeta.DeepCopy()}
		if len(others) == 0 {
			err := w.Client.Delete(ctx, cm, client.Preconditions{UID: &m.UID, ResourceVersion: &m.ResourceVersion})
			if err != nil && !apierrors.IsNotFound(err) && !apierrors.IsConflict(err) {
				return fmt.Errorf("delete ConfigMap %s/%s: %w", m.Namespace, m.Name, err)
			}
			continue
		}
		patched := cm.DeepCopy()
		patched.OwnerReferences = others
		if err := w.Client.Patch(ctx, patched, client.MergeFromWithOptions(cm, client.MergeFromWithOptimisticLock{}), w.fieldOwner()); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("remove owner from ConfigMap %s/%s: %w", m.Namespace, m.Name, err)
		}
	}
	return nil
}

// previousParts 是 AnnotationPreviousParts 的值。
type previousParts struct {
	Digest     string   `json:"digest"`
	ConfigMaps []string `json:"configMaps"`
}

// previous 读 bd 上记的上一版；没有或写法不对时返回 nil（写法不对的注解在下一次写入时被清掉）。
func previous(bd *deliveryv1alpha1.BundleDeployment) *previousParts {
	v, ok := bd.Annotations[AnnotationPreviousParts]
	if !ok {
		return nil
	}
	var p previousParts
	if err := json.Unmarshal([]byte(v), &p); err != nil || !digestPattern.MatchString(p.Digest) {
		return nil
	}
	for _, n := range p.ConfigMaps {
		if !strings.HasPrefix(n, deliveryv1alpha1.ContentConfigMapPrefix) {
			return nil
		}
	}
	return &p
}

// keepPrevious 报告上一版的片是否还要保留：agent 已应用的正是上一版，且当前 spec 不是它。
func keepPrevious(bd *deliveryv1alpha1.BundleDeployment, prev *previousParts) bool {
	applied := bd.Status.AppliedDigest
	if applied == "" || applied != prev.Digest {
		return false
	}
	g := bd.Spec.Source.Generated
	return g == nil || g.Digest != applied
}

// nextPrevious 算出 spec 从 bd 的当前内容换成摘要为 next 的内容之后，要保留为“上一版”的是哪一版：
// agent 已应用的是当前 spec，就是当前 spec；已应用的是记下的上一版，就仍是它；否则（尚未应用过，或已应用
// 的版本已经回收）没有上一版。新内容就是已应用的那一版时也没有上一版。
func nextPrevious(bd *deliveryv1alpha1.BundleDeployment, next string) *previousParts {
	applied := bd.Status.AppliedDigest
	if applied == "" || applied == next {
		return nil
	}
	if g := bd.Spec.Source.Generated; g != nil && g.Digest == applied {
		p := &previousParts{Digest: g.Digest}
		for _, part := range g.Parts {
			p.ConfigMaps = append(p.ConfigMaps, part.ConfigMapName)
		}
		return p
	}
	if prev := previous(bd); prev != nil && prev.Digest == applied {
		return prev
	}
	return nil
}

func setPrevious(bd *deliveryv1alpha1.BundleDeployment, p *previousParts) {
	if p == nil {
		delete(bd.Annotations, AnnotationPreviousParts)
		if len(bd.Annotations) == 0 {
			bd.Annotations = nil
		}
		return
	}
	v, _ := json.Marshal(p) // 只有字符串，不会失败
	if bd.Annotations == nil {
		bd.Annotations = map[string]string{}
	}
	bd.Annotations[AnnotationPreviousParts] = string(v)
}

func setAnnotations(bd *deliveryv1alpha1.BundleDeployment, annotations map[string]string) {
	for k, v := range annotations {
		if v == "" {
			delete(bd.Annotations, k)
			continue
		}
		if bd.Annotations == nil {
			bd.Annotations = map[string]string{}
		}
		bd.Annotations[k] = v
	}
	if len(bd.Annotations) == 0 {
		bd.Annotations = nil
	}
}

func source(digest string, parts []resolvedPart) *deliveryv1alpha1.GeneratedSource {
	src := &deliveryv1alpha1.GeneratedSource{Digest: digest, Encoding: deliveryv1alpha1.EncodingGzipJSON}
	for _, p := range parts {
		src.Parts = append(src.Parts, deliveryv1alpha1.GeneratedPart{ConfigMapName: p.Name, Digest: p.Digest, Size: p.Size})
	}
	return src
}

// samePartNames 报告 spec 里记的片与 parts 是否完全相同（名字、摘要、字节数与顺序）。整体摘要相同而片不同
// 只在切点移动时出现（换了 Go 版本），这时也要改 spec。
func samePartNames(old []deliveryv1alpha1.GeneratedPart, parts []resolvedPart) bool {
	return slices.EqualFunc(old, parts, func(a deliveryv1alpha1.GeneratedPart, b resolvedPart) bool {
		return a.ConfigMapName == b.Name && a.Digest == b.Digest && a.Size == b.Size
	})
}

func ownerRef(bd *deliveryv1alpha1.BundleDeployment) metav1.OwnerReference {
	return metav1.OwnerReference{
		APIVersion: deliveryv1alpha1.GroupVersion.String(),
		Kind:       "BundleDeployment",
		Name:       bd.Name,
		UID:        bd.UID,
	}
}

func hasOwner(o metav1.Object, uid types.UID) bool {
	return slices.ContainsFunc(o.GetOwnerReferences(), func(r metav1.OwnerReference) bool { return r.UID == uid })
}
