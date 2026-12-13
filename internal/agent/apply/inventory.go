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
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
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

	// maxRecordParts 是一条记录至多切成几片。内容至多 MaxGeneratedParts 片压缩字节，记录里的内容是同一份
	// 规范化 JSON，压缩后大小相近，16 片留足了余量。它同时是装载时替上一个写入者清理遗留分片的范围（见 fence）：
	// 一次写入的分片名从目录的 Next 起连续分配，不会超出这个范围。
	maxRecordParts = 16
	// fenceAttempts 是装载时写目录（fence）遇到并发修改的重试次数。
	fenceAttempts = 5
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
	// Corrupt 为真表示这条记录确定读不回来：分片不存在、长度或摘要与目录不符、解压或解码失败、记录里的 UID 与
	// 目录不符。只有目录里的名字、类别与来源，对象与内容未知。读的时候遇到暂时性错误（apiserver 不可用、超时）
	// 不算：那时装载失败、由调用方重试，不把一条完好的记录当成坏的。
	//
	// 应用器不拿新记录取代它（应用与删除都返回 ErrRecordUnreadable）：取代就丢掉了它记着、还没清理的对象，
	// 已经收回的授权（包括 cluster-admin 的绑定）就永远留在集群里（RFC 0002 §6.9“读不到不等于没有”）。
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
	Version int `json:"version"`
	// Next 是下一个分片序号。只随目录的成功写入增长：一次写入没有提交时，下一次写入从同一个序号重新分配。
	Next    int                     `json:"next"`
	Records map[types.UID]headEntry `json:"records"`
	// Garbage 是已不被引用、还没删掉的分片 Secret；装载时与下次写入后重试删除。仍被某条记录引用的名字不删。
	Garbage []string `json:"garbage,omitempty"`
	// Writer 是最近一次装载本清单的写入者的会话标记（Inventory.token），分片名带着它。
	Writer string `json:"writer,omitempty"`
	// Fence 每次装载加一，让装载一定写一次目录（内容相同的更新 apiserver 不写 etcd，resourceVersion 不变）。
	Fence int64 `json:"fence,omitempty"`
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

// references 返回目录里记录引用着的全部分片名。
func (h head) references() map[string]bool {
	out := map[string]bool{}
	for _, e := range h.Records {
		for _, p := range e.Parts {
			out[p] = true
		}
	}
	return out
}

func (e headEntry) equal(o headEntry) bool {
	return e.Name == o.Name && e.Class == o.Class && e.Source == o.Source && e.Digest == o.Digest && e.Size == o.Size &&
		slices.Equal(e.Parts, o.Parts)
}

// Inventory 是本地清单：每个 BundleDeployment 一条 Record，持久化在命名空间 namespace 的 Secret 里。
//
// 布局：<前缀>-0 是目录（记录 → 分片 Secret 的名字与摘要）；每条记录序列化、gzip 压缩后按 900 KiB 切成分片，
// 各存在一个 <前缀>-<n>-<会话标记>（n 取目录的 Next）。换一条记录时先写新分片、再以 resourceVersion 前置条件
// 写一次目录、最后删旧分片：任何一步之间崩溃，目录指向的都是一份完整的记录，读回时逐条核对摘要。
//
// 两个写入者（选主失效时旧的 agent 还没停下）：
//   - 分片名带各自的会话标记，互不重名，一个写入者不会覆盖另一个写入者已经提交的分片；
//   - Load 先写一次目录（fence），把目录的 Writer 换成本实例：旧写入者此后任何一次目录写入都因
//     resourceVersion 不符而失败，它在路上的分片不会再被提交，可以当作遗留分片清理；
//   - 目录写入确定失败（409：resourceVersion 前置条件不符，这次写入没有、也不会再提交）时只重读目录，不 fence；
//     结果不明（超时、响应丢失、5xx）时先 fence 挡住那次写入，再重读。之后看集群里的目录：已经是这次的记录，
//     就是写成了，只是响应丢了；不是，它的分片才删。重读也失败时什么都不删，清单标为过期，下一次写入之前先
//     fence 并重读；
//   - 重读或 fence 时看到目录的 Writer 已不是本实例，就是另一个写入者在本实例之后 Load 过：本实例被接手，
//     删掉自己这次写的分片之后不再写目录、不再删分片，此后的写入一律返回 ErrFenced，直到再次 Load。被接手的
//     一方不 fence 抢回来：否则两个都在跑的写入者每次写入都让对方的下一次写入冲突，谁也写不成，收回的授权
//     一直收不回。只有 Load（Applier.Init）换 Writer，后 Load 的一方（新选出的主）写得下去。
//
// 方法可以并发调用；持久化按调用顺序串行。
type Inventory struct {
	c         client.Client
	namespace string
	prefix    string
	log       logr.Logger
	// token 是本实例的会话标记：随机的 12 位十六进制，写进分片名与目录的 Writer。
	token string

	mu     sync.Mutex
	loaded bool
	// stale 为真表示内存里的目录可能与集群不一致（一次目录写入结果不明，或重新装载没做完）：写入之前先 fence
	// 并重读。
	stale bool
	// fenced 为真表示本实例已被接手（见 ErrFenced）：不再写目录、不再删分片，直到再次 Load。
	fenced bool
	headRV string
	head   head
	recs   map[types.UID]Record
}

// NewInventory 返回命名空间 namespace 里、名字前缀为 prefix 的本地清单。用之前先 Load。
func NewInventory(c client.Client, namespace, prefix string, log logr.Logger) *Inventory {
	b := make([]byte, 6)
	_, _ = rand.Read(b) // crypto/rand.Read 不会返回错误（出错时程序直接终止）
	return &Inventory{c: c, namespace: namespace, prefix: prefix, log: log, token: hex.EncodeToString(b)}
}

func (inv *Inventory) headName() string { return inv.prefix + "-0" }

func (inv *Inventory) partName(n int) string { return partNameOf(inv.prefix, n, inv.token) }

func partNameOf(prefix string, n int, token string) string {
	return fmt.Sprintf("%s-%d-%s", prefix, n, token)
}

// ErrNotLoaded 表示清单还没有 Load。
var ErrNotLoaded = errors.New("inventory not loaded")

// ErrInventoryReloaded 表示清单在这次写入之前重新装载过（上一次目录写入的结果不明）：调用方据以算出这条记录的
// 旧记录可能已经过期，这次不写，重新读过清单之后再来。
var ErrInventoryReloaded = errors.New("inventory reloaded after a write of unknown outcome; retry with the current records")

// ErrFenced 表示本实例已被接手：另一个写入者在本实例之后 Load 了清单（选主失效时新选出的 agent 已经开始
// 工作）。本实例此后不再写目录、不再删分片，写入一律返回它，直到再次 Load。调用方应当停下（交出主身份或退出
// 进程），不要用 Load 抢回来：两个都在跑的写入者互相抢，谁也写不成。
var ErrFenced = errors.New("inventory taken over by a newer writer")

// fencedError 是带着发现被接手时读到的目录的 ErrFenced：afterFailedWrite 据它判断这次写入的分片能不能删。
type fencedError struct {
	writer string
	head   head
}

func (e *fencedError) Error() string {
	return fmt.Sprintf("%v (the head is now written by session %q)", ErrFenced, e.writer)
}

func (e *fencedError) Unwrap() error { return ErrFenced }

// errCorrupt 标出确定读不回来的记录（见 Record.Corrupt）。没有它的读错误是暂时性的。
var errCorrupt = errors.New("inventory record corrupt")

func corruptf(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{errCorrupt}, args...)...)
}

// Load 读回清单。目录不存在时是空清单。
//
// 确定读不回来的记录（见 Record.Corrupt）以 Corrupt 标出、记一条错误日志，不让整个装载失败：一条坏记录不应
// 挡住其余内容的应用与清理。读的时候遇到暂时性错误则返回错误，由调用方（Applier.Init）重试：把一条完好的记录
// 标成坏的，它记着的待清理对象就没有人管了。
//
// 装载会写一次目录（fence，见 Inventory 的说明），把目录的 Writer 换成本实例（此前被接手的本实例也由此重新
// 成为写入者），并把上一个写入者可能遗留的分片名记进 Garbage 清理掉。只在持有主身份时调用。
func (inv *Inventory) Load(ctx context.Context) error {
	inv.mu.Lock()
	defer inv.mu.Unlock()
	return inv.loadLocked(ctx, true)
}

// reload 重读清单（Applier 遇到坏记录时先重读一次）。清单过期时与写入之前一样先 fence 再重读；不过期时没有
// 可能还会提交的目录写入，只重读、不写目录。不换 Writer：被接手的本实例返回 ErrFenced。
func (inv *Inventory) reload(ctx context.Context) error {
	inv.mu.Lock()
	defer inv.mu.Unlock()
	switch err := inv.ready(ctx); {
	case errors.Is(err, ErrInventoryReloaded):
		return nil // 清单过期，刚刚 fence 并重读过
	case err != nil:
		return err
	}
	return inv.refreshLocked(ctx)
}

// loadLocked 以 fence 装载清单。takeover 为真（Load）时把 Writer 换成本实例；为假（清单过期、目录写入结果
// 不明之后）时 Writer 已不是本实例就不写，返回 ErrFenced。
func (inv *Inventory) loadLocked(ctx context.Context, takeover bool) error {
	// 没做完之前内存里的目录不可信：fence 已经换了 resourceVersion，旧的目录内容不能再拿来写。
	inv.stale = true
	h, err := inv.fence(ctx, takeover)
	if err != nil {
		return err
	}
	recs, err := inv.readRecords(ctx, h)
	if err != nil {
		return err
	}
	inv.head, inv.recs, inv.loaded, inv.stale = h, recs, true, false
	inv.collectFenced(ctx)
	return nil
}

// readRecords 按目录 h 读回全部记录。确定读不回来的记录以 Corrupt 标出；暂时性错误返回错误。
func (inv *Inventory) readRecords(ctx context.Context, h head) (map[types.UID]Record, error) {
	recs := make(map[types.UID]Record, len(h.Records))
	for uid, e := range h.Records {
		r, err := inv.readRecord(ctx, uid, e)
		switch {
		case err == nil:
		case errors.Is(err, errCorrupt):
			inv.log.Error(err, "inventory record unreadable; the bundle deployment is not applied or cleaned up until the record is repaired",
				"uid", uid, "bundleDeployment", e.Name)
			r = Record{UID: uid, Name: e.Name, Class: e.Class, Source: e.Source, Corrupt: true}
		default:
			return nil, fmt.Errorf("read inventory record %s (%s): %w", e.Name, uid, err)
		}
		recs[uid] = r
	}
	return recs, nil
}

// collectFenced 在 fence 之后清理垃圾分片，并把清理后的名单写回目录。
//
// fence 把上一个写入者可能遗留的分片名先写进目录的 Garbage 再删：fence 与删除之间崩溃，下一个装载者还能从
// 目录里找到它们。删掉之后必须把剩下的名单写回：每个进程的会话标记都不同，每次装载都多出 maxRecordParts 个
// 名字，安静的集群上没有别的写入把清理后的名单落盘（内容不变的 Put 不写目录），反复重启（崩溃循环、apiserver
// 抖动时 Init 失败退出）就让目录越长越大，每次装载对每个名字发一次 DELETE，最终超过 Secret 的上限，fence
// 写不进去，装载永远失败：这个集群上什么都不再应用，收回的授权也收不回。
//
// 这次写入以 fence 之后的 resourceVersion 为前置条件，没写成（被接手、结果不明）时名单里多出的只是已经删掉
// 的名字，不影响正确性：清单标为过期，下一次写入之前先 fence 并重读，名单在那时或下次装载时再写回。
func (inv *Inventory) collectFenced(ctx context.Context) {
	before := len(inv.head.Garbage)
	inv.collect(ctx)
	if len(inv.head.Garbage) >= before {
		return
	}
	if err := inv.commit(ctx, inv.head); err != nil {
		inv.stale = true
		inv.log.V(1).Info("could not record the collected inventory parts in the head; retried before the next write", "err", err.Error())
	}
}

// refreshLocked 重读目录与全部记录，不写目录。只在本实例没有可能还会提交的目录写入时用（写入确定失败、清单
// 不过期）：那时不需要 fence。目录的 Writer 不是本实例时本实例已被接手，返回 ErrFenced。
func (inv *Inventory) refreshLocked(ctx context.Context) error {
	h, rv, err := inv.readHead(ctx)
	if err != nil {
		return err
	}
	if h.Writer != inv.token {
		return inv.depose(h)
	}
	recs, err := inv.readRecords(ctx, h)
	if err != nil {
		return err
	}
	inv.head, inv.headRV, inv.recs, inv.stale = h, rv, recs, false
	return nil
}

// depose 记下本实例已被接手（目录 h 的 Writer 不是本实例），返回带着 h 的 ErrFenced。
func (inv *Inventory) depose(h head) error {
	if !inv.fenced {
		inv.log.Info("inventory taken over by a newer writer; this instance no longer writes it", "writer", h.Writer)
	}
	inv.fenced = true
	return &fencedError{writer: h.Writer, head: h}
}

// readHead 读目录；不存在时返回空目录与空的 resourceVersion。
func (inv *Inventory) readHead(ctx context.Context) (head, string, error) {
	h := head{Version: headVersion, Next: 1, Records: map[types.UID]headEntry{}}
	var s corev1.Secret
	err := inv.c.Get(ctx, client.ObjectKey{Namespace: inv.namespace, Name: inv.headName()}, &s)
	switch {
	case apierrors.IsNotFound(err):
		return h, "", nil
	case err != nil:
		return head{}, "", fmt.Errorf("read inventory head %s/%s: %w", inv.namespace, inv.headName(), err)
	}
	if err := json.Unmarshal(s.Data[headDataKey], &h); err != nil {
		return head{}, "", fmt.Errorf("inventory head %s/%s: %w", inv.namespace, inv.headName(), err)
	}
	if h.Version != headVersion {
		return head{}, "", fmt.Errorf("inventory head %s/%s: unsupported version %d", inv.namespace, inv.headName(), h.Version)
	}
	if h.Records == nil {
		h.Records = map[types.UID]headEntry{}
	}
	if h.Next < 1 {
		h.Next = 1
	}
	return h, s.ResourceVersion, nil
}

// fence 读目录并以它的 resourceVersion 为前置条件写回：Writer 换成本实例，Fence 加一。写成之后，任何人基于更早
// 的目录发出的写入（选主失效时旧写入者的写入，或本实例此前超时、可能还在路上的写入）都不会再提交。
//
// 上一个装载者（Writer，可能就是本实例）此后写过的分片名都从 Next 起连续分配、至多 maxRecordParts 个；没有被
// 记录引用的就是遗留分片（写了分片、没写成目录就停下了）。它们的名字记进 Garbage，由 collect 删除：fence 之后
// 它们不可能再被引用。
//
// takeover 为假时（不是 Load，而是本实例清单过期、写入结果不明之后挡住自己可能还在路上的写入）只在 Writer 仍是
// 本实例时写；不是时本实例已被接手，返回 ErrFenced，不抢回来（见 Inventory 的说明）。
func (inv *Inventory) fence(ctx context.Context, takeover bool) (head, error) {
	for range fenceAttempts {
		h, rv, err := inv.readHead(ctx)
		if err != nil {
			return head{}, err
		}
		if !takeover && h.Writer != inv.token {
			return head{}, inv.depose(h)
		}
		nh := h.clone()
		if h.Writer != "" {
			refs := h.references()
			for i := range maxRecordParts {
				if n := partNameOf(inv.prefix, h.Next+i, h.Writer); !refs[n] && !slices.Contains(nh.Garbage, n) {
					nh.Garbage = append(nh.Garbage, n)
				}
			}
		}
		nh.Writer = inv.token
		nh.Fence++
		newRV, err := inv.writeHead(ctx, rv, nh)
		if apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err) {
			continue // 读与写之间有人改了目录：重读
		}
		if err != nil {
			return head{}, err
		}
		// 写成了：本实例是写入者（takeover 为假时本来就是）。
		inv.headRV, inv.fenced = newRV, false
		return nh, nil
	}
	return head{}, fmt.Errorf("inventory head %s/%s kept changing while it was being loaded", inv.namespace, inv.headName())
}

// readRecord 读回一条记录。确定读不回来时返回的错误带 errCorrupt（见 Record.Corrupt）；其余是暂时性错误。
func (inv *Inventory) readRecord(ctx context.Context, uid types.UID, e headEntry) (Record, error) {
	var buf bytes.Buffer
	for _, name := range e.Parts {
		var s corev1.Secret
		err := inv.c.Get(ctx, client.ObjectKey{Namespace: inv.namespace, Name: name}, &s)
		switch {
		case apierrors.IsNotFound(err):
			return Record{}, corruptf("part %s of record %s does not exist", name, uid)
		case err != nil:
			return Record{}, fmt.Errorf("read part %s of record %s: %w", name, uid, err)
		}
		buf.Write(s.Data[partDataKey])
	}
	if buf.Len() != e.Size || digestOf(buf.Bytes()) != e.Digest {
		return Record{}, corruptf("parts of record %s do not match the digest in the head", uid)
	}
	zr, err := gzip.NewReader(&buf)
	if err != nil {
		return Record{}, corruptf("record %s: %v", uid, err)
	}
	// 解压后的大小设上限：分片在成员集群的 Secret 里，被改成压缩炸弹时不让 agent 耗尽内存。
	raw, err := io.ReadAll(io.LimitReader(zr, maxRecordBytes+1))
	if err != nil {
		return Record{}, corruptf("record %s: %v", uid, err)
	}
	if len(raw) > maxRecordBytes {
		return Record{}, corruptf("record %s decompresses to more than %d bytes", uid, maxRecordBytes)
	}
	var r Record
	if err := json.Unmarshal(raw, &r); err != nil {
		return Record{}, corruptf("record %s: %v", uid, err)
	}
	if r.UID != uid {
		return Record{}, corruptf("record under %s carries uid %s", uid, r.UID)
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
	if err := inv.ready(ctx); err != nil {
		return err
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
	if parts := (len(data) + deliveryv1alpha1.MaxPartBytes - 1) / deliveryv1alpha1.MaxPartBytes; parts > maxRecordParts {
		return fmt.Errorf("inventory record %s would need %d parts, over %d", r.Name, parts, maxRecordParts)
	}
	entry := headEntry{Name: r.Name, Class: r.Class, Source: r.Source, Digest: digestOf(data), Size: len(data)}
	old, had := inv.head.Records[r.UID]
	if had && old.Digest == entry.Digest && old.Size == entry.Size && old.Name == entry.Name &&
		old.Class == entry.Class && old.Source == entry.Source {
		inv.recs[r.UID] = r
		return nil
	}

	// 分片名带本实例的会话标记、序号从内存里目录的 Next 起：没有任何已提交的目录引用它们（别的写入者的名字
	// 标记不同；本实例此前结果不明的写入会让清单过期、先重新装载，见 ready）。所以写失败时可以直接删，上次没删
	// 掉的同名遗留分片也可以覆盖。
	nh := inv.head.clone()
	for off := 0; off < len(data); off += deliveryv1alpha1.MaxPartBytes {
		name := inv.partName(nh.Next)
		nh.Next++
		if err := inv.writePart(ctx, name, data[off:min(off+deliveryv1alpha1.MaxPartBytes, len(data))]); err != nil {
			inv.discardParts(ctx, append(entry.Parts, name), inv.head) // 失败的那次创建可能已经提交
			return err
		}
		entry.Parts = append(entry.Parts, name)
	}
	nh.Records[r.UID] = entry
	nh.Garbage = slices.DeleteFunc(nh.Garbage, func(n string) bool { return slices.Contains(entry.Parts, n) })
	if had {
		nh.Garbage = append(nh.Garbage, old.Parts...)
	}
	if err := inv.commit(ctx, nh); err != nil {
		return inv.afterFailedWrite(ctx, err, entry.Parts, func(h head) bool {
			e, ok := h.Records[r.UID]
			return ok && e.equal(entry)
		})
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
	if err := inv.ready(ctx); err != nil {
		return err
	}
	old, had := inv.head.Records[uid]
	if !had {
		delete(inv.recs, uid)
		return nil
	}
	nh := inv.head.clone()
	delete(nh.Records, uid)
	nh.Garbage = append(nh.Garbage, old.Parts...)
	if err := inv.commit(ctx, nh); err != nil {
		return inv.afterFailedWrite(ctx, err, nil, func(h head) bool {
			_, ok := h.Records[uid]
			return !ok
		})
	}
	inv.head = nh
	delete(inv.recs, uid)
	inv.collect(ctx)
	return nil
}

// ready 在写入之前核对清单已装载、本实例没有被接手、且与集群一致：上一次目录写入的结果不明（清单过期）时先
// fence 并重读，成功也返回 ErrInventoryReloaded——调用方据以算出新记录的旧记录可能已经过期。
func (inv *Inventory) ready(ctx context.Context) error {
	if !inv.loaded {
		return ErrNotLoaded
	}
	if inv.fenced {
		return ErrFenced
	}
	if !inv.stale {
		return nil
	}
	if err := inv.loadLocked(ctx, false); err != nil {
		if errors.Is(err, ErrFenced) {
			return err
		}
		return fmt.Errorf("inventory state unknown after an earlier failed write: %w", err)
	}
	return ErrInventoryReloaded
}

// afterFailedWrite 处理一次失败的目录写入 werr，然后看集群里的目录：committed 为真就是写成了，返回 nil；否则
// 那次写入确定没有、也不会再提交，它写的分片 parts 这时才删，返回 werr。
//
//   - 409（resourceVersion 前置条件不符）：这次写入确定没有提交、以后也不会（目录的 resourceVersion 只增不减，
//     前置条件再也满足不了），只重读、不 fence。client-go 收到带 Retry-After 的 5xx 会自己重发，第一次其实
//     已经提交时重发的那次是 409，所以照样看 committed。
//   - 其余错误（超时、响应丢失、5xx、连接断开）结果不明：写入可能已经提交，也可能还在 apiserver 里、稍后才
//     提交。先 fence（换掉 resourceVersion，那次写入以后不可能再提交）再重读。
//   - 重读或 fence 发现本实例已被接手：那次写入要么在接手之前已经提交（读到的目录里看得到），要么因为接手时的
//     fence 换了 resourceVersion 再也不会提交；没被引用的分片带本实例的会话标记，别人不会引用，删掉。之后什么
//     都不写，返回 ErrFenced。不 fence 抢回来：抢回来会让新的写入者下一次写入冲突、它又抢回去，谁也写不成。
//   - 重读或 fence 也失败时什么都不删，清单标为过期（下一次写入之前先 fence 并重读），返回 werr。
func (inv *Inventory) afterFailedWrite(ctx context.Context, werr error, parts []string, committed func(head) bool) error {
	var err error
	if apierrors.IsConflict(werr) {
		err = inv.refreshLocked(ctx)
	} else {
		err = inv.loadLocked(ctx, false)
	}
	var fe *fencedError
	switch {
	case errors.As(err, &fe):
		if !committed(fe.head) {
			inv.discardParts(ctx, parts, fe.head)
		}
		return fmt.Errorf("%w (after: %w)", err, werr)
	case err != nil:
		inv.stale = true
		return fmt.Errorf("%w (the inventory could not be re-read to tell whether the write took effect: %w)", werr, err)
	}
	if committed(inv.head) {
		inv.log.Info("inventory head write reported an error but took effect", "err", werr.Error())
		return nil
	}
	inv.discardParts(ctx, parts, inv.head)
	return werr
}

func (inv *Inventory) secretMeta(name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{
		Name: name, Namespace: inv.namespace,
		Labels: map[string]string{LabelInventory: inv.prefix, labelManaged: managedByThis},
	}
}

// writePart 写一个分片。名字带本实例的会话标记，只可能被本实例上次没删掉的遗留分片占着（见 Put），那时覆盖它。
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

// commit 以内存里的 resourceVersion 为前置条件写目录 h。
func (inv *Inventory) commit(ctx context.Context, h head) error {
	rv, err := inv.writeHead(ctx, inv.headRV, h)
	if err != nil {
		return err
	}
	inv.headRV = rv
	return nil
}

// writeHead 写目录 h：rv 为空时创建，否则以 rv 为前置条件更新。返回新的 resourceVersion。
func (inv *Inventory) writeHead(ctx context.Context, rv string, h head) (string, error) {
	raw, err := json.Marshal(h)
	if err != nil {
		return "", err
	}
	if len(raw) > deliveryv1alpha1.MaxPartBytes {
		return "", fmt.Errorf("inventory head %s/%s would be %d bytes, over %d", inv.namespace, inv.headName(), len(raw), deliveryv1alpha1.MaxPartBytes)
	}
	s := &corev1.Secret{ObjectMeta: inv.secretMeta(inv.headName()), Type: corev1.SecretTypeOpaque, Data: map[string][]byte{headDataKey: raw}}
	if rv == "" {
		err = inv.c.Create(ctx, s)
	} else {
		s.ResourceVersion = rv
		err = inv.c.Update(ctx, s)
	}
	if err != nil {
		return "", fmt.Errorf("write inventory head %s/%s: %w", inv.namespace, inv.headName(), err)
	}
	return s.ResourceVersion, nil
}

// discardParts 删除 names 里没有被目录 h 引用的分片；删不掉的记进内存里目录的 Garbage，随下一次写入落盘、届时
// 再删。本实例已被接手时不再写目录，删不掉的只记日志：分片带着 LabelInventory，可以按标签找出来人工清理。
func (inv *Inventory) discardParts(ctx context.Context, names []string, h head) {
	refs := h.references()
	for _, n := range names {
		if refs[n] {
			continue
		}
		s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: n, Namespace: inv.namespace}}
		if err := inv.c.Delete(ctx, s); err != nil && !apierrors.IsNotFound(err) {
			if inv.fenced {
				inv.log.Info("could not delete an unreferenced inventory part after being taken over; remove it by hand", "secret", n, "err", err.Error())
				continue
			}
			inv.log.V(1).Info("could not delete unreferenced inventory part", "secret", n, "err", err.Error())
			if !slices.Contains(inv.head.Garbage, n) {
				inv.head.Garbage = append(inv.head.Garbage, n)
			}
		}
	}
}

// collect 删除目录里记着的垃圾分片；删不掉的留到下次。仍被某条记录引用的名字只从名单里去掉、不删（名单里的
// 名字后来又被本实例分配给了新记录）。写入之后的 collect 不为此重写目录，剩下的名单随下一次写入落盘（名单里
// 至多是这一次换下的分片）；装载时 fence 加进来的名字由 collectFenced 写回。
func (inv *Inventory) collect(ctx context.Context) {
	refs := inv.head.references()
	var left []string
	for _, n := range inv.head.Garbage {
		if refs[n] {
			continue
		}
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
