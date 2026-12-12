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
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"sync"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
)

const (
	// MemberInventoryPrefix 是成员集群上本地清单 Secret 的名字前缀：matr-system 里的 matr-agent-inventory-<n>（K-22）。
	MemberInventoryPrefix = "matr-agent-inventory"
	// HubInventoryPrefix 是 hub 进程内 agent 的本地清单前缀：hub 的 matr-system 里的 matr-hubagent-inventory-<n>。
	HubInventoryPrefix = "matr-hubagent-inventory"
	// LabelInventory 标出本地清单的 Secret，值为名字前缀。
	LabelInventory = "delivery.matrspace.com/inventory"

	// maxRecordBytes 是一条记录解压后的上限：内容至多 5 片 × 900 KiB 压缩字节，规范化 JSON 的压缩比按验证 2 的
	// 实测（6.13 MiB → 112 KiB）也远小于它。
	maxRecordBytes = 256 << 20

	headDataKey   = "head.json"
	partDataKey   = "part"
	headVersion   = 1
	labelManaged  = "app.kubernetes.io/managed-by"
	managedByThis = "matrspace"
)

// Record 是本地清单里一个 BundleDeployment 的记录（RFC 0002 §6.8）。
type Record struct {
	UID          types.UID                    `json:"uid"`
	Name         string                       `json:"name"`
	Class        deliveryv1alpha1.BundleClass `json:"class"`
	Source       string                       `json:"source,omitempty"`
	FieldManager string                       `json:"fieldManager,omitempty"`
	// Epoch、Generation、Digest 是最近一版交给应用器的内容。
	Epoch      opsv1alpha1.EpochRef `json:"epoch"`
	Generation int64                `json:"generation"`
	Digest     string               `json:"digest,omitempty"`
	// Applied* 是最近一次两步都做完的那一版；拉取模块按它判断代数倒退（RFC 0002 §6.9）。
	AppliedEpoch      *opsv1alpha1.EpochRef `json:"appliedEpoch,omitempty"`
	AppliedGeneration int64                 `json:"appliedGeneration,omitempty"`
	AppliedDigest     string                `json:"appliedDigest,omitempty"`
	// Objects 是这个 BundleDeployment 应用出的对象。新对象在写进集群之前先记在这里。
	Objects []ObjectRef `json:"objects"`
	// Content 是最近一版内容（ValidateContent 整理过的对象数组），供断连期间的漂移修正与同一来源其余分片的合并。
	// 它在应用之前就先写成新一版（先写意图），不一定已经写进集群：哪些对象还没有确认写成见 Pending。
	Content json.RawMessage `json:"content,omitempty"`
	// Pending 是 Content 里还没有确认写成的对象：最近一次两步都做完之后内容变过的，以及冲突、失败、被挡下没有
	// 写的。集群里它们可能是任何一版，计划不拿 Content 里的写法当它们“上次的内容”（见 merge）。
	Pending []ObjectRef `json:"pending,omitempty"`
	// Deleting 为真表示这个 BundleDeployment 正在删除（清理还没做完）：没有内容，不重放，不进组索引。
	Deleting bool `json:"deleting,omitempty"`
	// Corrupt 为真表示这条记录读不回来（分片缺失或摘要不符）：只有目录里的名字、类别与来源，对象与内容未知，
	// 下次应用同一 BundleDeployment 时被新记录取代。这期间它应用过、后来从内容里删掉的对象清理不了。
	Corrupt bool `json:"-"`
}

// ContentObjects 解出 Content 里的对象。
func (r Record) ContentObjects() ([]*unstructured.Unstructured, error) {
	if len(r.Content) == 0 {
		return nil, nil
	}
	var raw []map[string]any
	dec := json.NewDecoder(bytes.NewReader(r.Content))
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("inventory record %s: content: %w", r.Name, err)
	}
	out := make([]*unstructured.Unstructured, len(raw))
	for i, m := range raw {
		out[i] = &unstructured.Unstructured{Object: normalizeNumbers(m).(map[string]any)}
	}
	return out, nil
}

// normalizeNumbers 把 json.Number 换成 int64 或 float64，与 apiserver 读回的 unstructured 写法一致。
func normalizeNumbers(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			x[k] = normalizeNumbers(e)
		}
	case []any:
		for i, e := range x {
			x[i] = normalizeNumbers(e)
		}
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n
		}
		f, _ := x.Float64()
		return f
	}
	return v
}

func encodeContent(objs []*unstructured.Unstructured) (json.RawMessage, error) {
	arr := make([]map[string]any, len(objs))
	for i, u := range objs {
		arr[i] = u.Object
	}
	return json.Marshal(arr)
}

func (r Record) clone() Record {
	r.Objects = slices.Clone(r.Objects)
	r.Pending = slices.Clone(r.Pending)
	if r.AppliedEpoch != nil {
		e := *r.AppliedEpoch
		r.AppliedEpoch = &e
	}
	return r
}

// head 是本地清单的目录，存在 <前缀>-0 的 head.json 里。
type head struct {
	Version int                     `json:"version"`
	Next    int                     `json:"next"`
	Records map[types.UID]headEntry `json:"records"`
	// Garbage 是已不被引用、还没删掉的分片 Secret；装载时与下次写入后重试删除。
	Garbage []string `json:"garbage,omitempty"`
}

// headEntry 是目录里的一条：记录的元数据、压缩后记录的摘要与长度、按顺序拼接的分片 Secret。
type headEntry struct {
	Name   string                       `json:"name"`
	Class  deliveryv1alpha1.BundleClass `json:"class"`
	Source string                       `json:"source,omitempty"`
	Digest string                       `json:"digest"`
	Size   int                          `json:"size"`
	Parts  []string                     `json:"parts"`
}

func (h head) clone() head {
	h.Records = maps.Clone(h.Records)
	h.Garbage = slices.Clone(h.Garbage)
	return h
}

// Inventory 是本地清单：每个 BundleDeployment 一条 Record，持久化在命名空间 namespace 的 Secret 里。
//
// 布局：<前缀>-0 是目录（记录 → 分片 Secret 的名字与摘要）；每条记录序列化、gzip 压缩后按 900 KiB 切成分片，
// 各存在一个 <前缀>-<n>（n ≥ 1，只增不复用，崩溃留下的未引用分片会被下一次分配覆盖）。换一条记录时先写新分片、
// 再以 resourceVersion 前置条件写一次目录、最后删旧分片：任何一步之间崩溃，目录指向的都是一份完整的记录，
// 读回时逐条核对摘要。目录的 resourceVersion 不符说明有另一个写入者（选主失效），写入失败、不覆盖。
//
// 方法可以并发调用；持久化按调用顺序串行。
type Inventory struct {
	c         client.Client
	namespace string
	prefix    string
	log       logr.Logger

	mu     sync.Mutex
	loaded bool
	headRV string
	head   head
	recs   map[types.UID]Record
}

// NewInventory 返回命名空间 namespace 里、名字前缀为 prefix 的本地清单。用之前先 Load。
func NewInventory(c client.Client, namespace, prefix string, log logr.Logger) *Inventory {
	return &Inventory{c: c, namespace: namespace, prefix: prefix, log: log}
}

func (inv *Inventory) headName() string { return inv.prefix + "-0" }

func (inv *Inventory) partName(n int) string { return inv.prefix + "-" + strconv.Itoa(n) }

// ErrNotLoaded 表示清单还没有 Load。
var ErrNotLoaded = errors.New("inventory not loaded")

// Load 读回清单。目录不存在时是空清单。读不回来的记录以 Corrupt 标出、记一条错误日志，不让整个装载失败：
// 一条坏记录不应挡住其余内容的应用与清理。
func (inv *Inventory) Load(ctx context.Context) error {
	inv.mu.Lock()
	defer inv.mu.Unlock()
	h := head{Version: headVersion, Next: 1, Records: map[types.UID]headEntry{}}
	var s corev1.Secret
	err := inv.c.Get(ctx, client.ObjectKey{Namespace: inv.namespace, Name: inv.headName()}, &s)
	switch {
	case apierrors.IsNotFound(err):
		inv.headRV = ""
	case err != nil:
		return fmt.Errorf("read inventory head %s/%s: %w", inv.namespace, inv.headName(), err)
	default:
		if err := json.Unmarshal(s.Data[headDataKey], &h); err != nil {
			return fmt.Errorf("inventory head %s/%s: %w", inv.namespace, inv.headName(), err)
		}
		if h.Version != headVersion {
			return fmt.Errorf("inventory head %s/%s: unsupported version %d", inv.namespace, inv.headName(), h.Version)
		}
		if h.Records == nil {
			h.Records = map[types.UID]headEntry{}
		}
		if h.Next < 1 {
			h.Next = 1
		}
		inv.headRV = s.ResourceVersion
	}
	recs := make(map[types.UID]Record, len(h.Records))
	for uid, e := range h.Records {
		r, err := inv.readRecord(ctx, uid, e)
		if err != nil {
			inv.log.Error(err, "inventory record unreadable; its objects cannot be cleaned up until the bundle deployment is applied again",
				"uid", uid, "bundleDeployment", e.Name)
			r = Record{UID: uid, Name: e.Name, Class: e.Class, Source: e.Source, Corrupt: true}
		}
		recs[uid] = r
	}
	inv.head, inv.recs, inv.loaded = h, recs, true
	inv.collect(ctx)
	return nil
}

func (inv *Inventory) readRecord(ctx context.Context, uid types.UID, e headEntry) (Record, error) {
	var buf bytes.Buffer
	for _, name := range e.Parts {
		var s corev1.Secret
		if err := inv.c.Get(ctx, client.ObjectKey{Namespace: inv.namespace, Name: name}, &s); err != nil {
			return Record{}, fmt.Errorf("part %s: %w", name, err)
		}
		buf.Write(s.Data[partDataKey])
	}
	if buf.Len() != e.Size || digestOf(buf.Bytes()) != e.Digest {
		return Record{}, fmt.Errorf("parts of record %s do not match the digest in the head", uid)
	}
	zr, err := gzip.NewReader(&buf)
	if err != nil {
		return Record{}, err
	}
	// 解压后的大小设上限：分片在成员集群的 Secret 里，被改成压缩炸弹时不让 agent 耗尽内存。
	raw, err := io.ReadAll(io.LimitReader(zr, maxRecordBytes+1))
	if err != nil {
		return Record{}, err
	}
	if len(raw) > maxRecordBytes {
		return Record{}, fmt.Errorf("record %s decompresses to more than %d bytes", uid, maxRecordBytes)
	}
	var r Record
	if err := json.Unmarshal(raw, &r); err != nil {
		return Record{}, err
	}
	if r.UID != uid {
		return Record{}, fmt.Errorf("record under %s carries uid %s", uid, r.UID)
	}
	return r, nil
}

// Get 返回 uid 的记录。
func (inv *Inventory) Get(uid types.UID) (Record, bool) {
	inv.mu.Lock()
	defer inv.mu.Unlock()
	r, ok := inv.recs[uid]
	return r.clone(), ok
}

// Records 返回全部记录，按名字排序。
func (inv *Inventory) Records() []Record {
	inv.mu.Lock()
	defer inv.mu.Unlock()
	out := make([]Record, 0, len(inv.recs))
	for _, r := range inv.recs {
		out = append(out, r.clone())
	}
	slices.SortFunc(out, func(a, b Record) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.UID, b.UID))
	})
	return out
}

// Put 写入（或替换）一条记录并持久化。
func (inv *Inventory) Put(ctx context.Context, r Record) error {
	inv.mu.Lock()
	defer inv.mu.Unlock()
	if !inv.loaded {
		return ErrNotLoaded
	}
	r = r.clone()
	r.Corrupt = false
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	var zb bytes.Buffer
	zw := gzip.NewWriter(&zb)
	if _, err := zw.Write(raw); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	data := zb.Bytes()
	entry := headEntry{Name: r.Name, Class: r.Class, Source: r.Source, Digest: digestOf(data), Size: len(data)}
	old, had := inv.head.Records[r.UID]
	if had && old.Digest == entry.Digest && old.Size == entry.Size && old.Name == entry.Name &&
		old.Class == entry.Class && old.Source == entry.Source {
		inv.recs[r.UID] = r
		return nil
	}

	nh := inv.head.clone()
	for off := 0; off < len(data); off += deliveryv1alpha1.MaxPartBytes {
		name := inv.partName(nh.Next)
		nh.Next++
		if err := inv.writePart(ctx, name, data[off:min(off+deliveryv1alpha1.MaxPartBytes, len(data))]); err != nil {
			inv.deleteParts(ctx, entry.Parts)
			return err
		}
		entry.Parts = append(entry.Parts, name)
	}
	nh.Records[r.UID] = entry
	if had {
		nh.Garbage = append(nh.Garbage, old.Parts...)
	}
	if err := inv.writeHead(ctx, nh); err != nil {
		inv.deleteParts(ctx, entry.Parts)
		return err
	}
	inv.head = nh
	inv.recs[r.UID] = r
	inv.collect(ctx)
	return nil
}

// Delete 去掉一条记录并持久化。
func (inv *Inventory) Delete(ctx context.Context, uid types.UID) error {
	inv.mu.Lock()
	defer inv.mu.Unlock()
	if !inv.loaded {
		return ErrNotLoaded
	}
	old, had := inv.head.Records[uid]
	if !had {
		delete(inv.recs, uid)
		return nil
	}
	nh := inv.head.clone()
	delete(nh.Records, uid)
	nh.Garbage = append(nh.Garbage, old.Parts...)
	if err := inv.writeHead(ctx, nh); err != nil {
		return err
	}
	inv.head = nh
	delete(inv.recs, uid)
	inv.collect(ctx)
	return nil
}

func (inv *Inventory) secretMeta(name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{
		Name: name, Namespace: inv.namespace,
		Labels: map[string]string{LabelInventory: inv.prefix, labelManaged: managedByThis},
	}
}

// writePart 写一个分片：名字可能被上次崩溃留下的未引用分片占着，那时覆盖它。
func (inv *Inventory) writePart(ctx context.Context, name string, data []byte) error {
	s := &corev1.Secret{ObjectMeta: inv.secretMeta(name), Type: corev1.SecretTypeOpaque, Data: map[string][]byte{partDataKey: data}}
	err := inv.c.Create(ctx, s)
	if !apierrors.IsAlreadyExists(err) {
		if err != nil {
			return fmt.Errorf("write inventory part %s/%s: %w", inv.namespace, name, err)
		}
		return nil
	}
	var cur corev1.Secret
	if err := inv.c.Get(ctx, client.ObjectKey{Namespace: inv.namespace, Name: name}, &cur); err != nil {
		return fmt.Errorf("write inventory part %s/%s: %w", inv.namespace, name, err)
	}
	cur.Labels = s.Labels
	cur.Data = s.Data
	if err := inv.c.Update(ctx, &cur); err != nil {
		return fmt.Errorf("write inventory part %s/%s: %w", inv.namespace, name, err)
	}
	return nil
}

func (inv *Inventory) writeHead(ctx context.Context, h head) error {
	raw, err := json.Marshal(h)
	if err != nil {
		return err
	}
	if len(raw) > deliveryv1alpha1.MaxPartBytes {
		return fmt.Errorf("inventory head %s/%s would be %d bytes, over %d", inv.namespace, inv.headName(), len(raw), deliveryv1alpha1.MaxPartBytes)
	}
	s := &corev1.Secret{ObjectMeta: inv.secretMeta(inv.headName()), Type: corev1.SecretTypeOpaque, Data: map[string][]byte{headDataKey: raw}}
	if inv.headRV == "" {
		err = inv.c.Create(ctx, s)
	} else {
		s.ResourceVersion = inv.headRV
		err = inv.c.Update(ctx, s)
	}
	if err != nil {
		return fmt.Errorf("write inventory head %s/%s: %w", inv.namespace, inv.headName(), err)
	}
	inv.headRV = s.ResourceVersion
	return nil
}

func (inv *Inventory) deleteParts(ctx context.Context, names []string) {
	for _, n := range names {
		s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: n, Namespace: inv.namespace}}
		if err := inv.c.Delete(ctx, s); err != nil && !apierrors.IsNotFound(err) {
			inv.log.V(1).Info("could not delete unreferenced inventory part", "secret", n, "err", err.Error())
		}
	}
}

// collect 删除目录里记着的垃圾分片；删不掉的留到下次。目录本身不为此重写，剩下的名单随下一次写入落盘。
func (inv *Inventory) collect(ctx context.Context) {
	var left []string
	for _, n := range inv.head.Garbage {
		s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: n, Namespace: inv.namespace}}
		if err := inv.c.Delete(ctx, s); err != nil && !apierrors.IsNotFound(err) {
			left = append(left, n)
		}
	}
	inv.head.Garbage = left
}

func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}
