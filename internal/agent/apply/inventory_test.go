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
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

func newInventory(t *testing.T, c client.Client) *Inventory {
	t.Helper()
	inv := NewInventory(c, names.SystemNamespace, MemberInventoryPrefix, logr.Discard())
	if err := inv.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	return inv
}

func secretNames(t *testing.T, c client.Client) []string {
	t.Helper()
	var l corev1.SecretList
	if err := c.List(t.Context(), &l, client.InNamespace(names.SystemNamespace), client.MatchingLabels{LabelInventory: MemberInventoryPrefix}); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, s := range l.Items {
		out = append(out, s.Name)
	}
	slices.Sort(out)
	return out
}

func sampleRecord(t *testing.T, uid types.UID, name string, contentBytes int) Record {
	t.Helper()
	var content []*unstructured.Unstructured
	if contentBytes > 0 {
		// 随机内容压不小，能逼出多个分片。
		b := make([]byte, contentBytes/2)
		if _, err := rand.Read(b); err != nil {
			t.Fatal(err)
		}
		content = append(content, obj("v1", "ConfigMap", "matr-system", "big", nil, map[string]any{"data": map[string]any{"x": hex.EncodeToString(b)}}))
	}
	raw, err := encodeContent(content)
	if err != nil {
		t.Fatal(err)
	}
	return Record{
		UID: uid, Name: name, Class: deliveryv1alpha1.BundleClassSystem, Source: name, FieldManager: "matr-agent/" + name,
		Epoch: opsv1alpha1.EpochRef{Sequence: 1, ID: "e1"}, Generation: 3, Digest: "sha256:" + strings.Repeat("a", 64),
		Objects: []ObjectRef{{Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "ClusterRole", Name: "matr:x", UID: "cr-uid"}},
		Content: raw,
	}
}

func TestInventoryRoundTrip(t *testing.T) {
	c := fake.NewClientBuilder().Build()
	inv := newInventory(t, c)
	if len(inv.Records()) != 0 {
		t.Fatal("new inventory must be empty")
	}
	small := sampleRecord(t, "u1", "system.admin", 0)
	big := sampleRecord(t, "u2", "system.guards", 3*deliveryv1alpha1.MaxPartBytes)
	for _, r := range []Record{small, big} {
		if err := inv.Put(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	// 随机字节的十六进制压缩后约为一半：big 至少两片。
	if n := len(inv.head.Records["u2"].Parts); n < 2 {
		t.Fatalf("expected the big record to be split, got %d parts (secrets %v)", n, secretNames(t, c))
	}

	again := newInventory(t, c)
	for _, want := range []Record{small, big} {
		got, ok := again.Get(want.UID)
		if !ok || got.Corrupt {
			t.Fatalf("record %s not read back (ok=%v corrupt=%v)", want.UID, ok, got.Corrupt)
		}
		if got.Name != want.Name || got.Source != want.Source || got.Generation != want.Generation || string(got.Content) != string(want.Content) ||
			!slices.Equal(got.Objects, want.Objects) {
			t.Fatalf("record %s differs after reload", want.UID)
		}
	}
	objs, err := func() ([]*unstructured.Unstructured, error) { r, _ := again.Get("u2"); return r.ContentObjects() }()
	if err != nil || len(objs) != 1 || objs[0].GetName() != "big" {
		t.Fatalf("content objects: %v %v", objs, err)
	}
}

func TestInventoryReplaceAndDeleteCollectParts(t *testing.T) {
	c := fake.NewClientBuilder().Build()
	inv := newInventory(t, c)
	r := sampleRecord(t, "u1", "system.admin", 0)
	if err := inv.Put(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	before := secretNames(t, c)
	// 内容不变：不重写。
	if err := inv.Put(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if got := secretNames(t, c); !slices.Equal(got, before) {
		t.Fatalf("unchanged record rewritten: %v → %v", before, got)
	}
	r.Generation = 4
	if err := inv.Put(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	after := secretNames(t, c)
	if len(after) != 2 || slices.Equal(after, before) {
		t.Fatalf("replacing a record must write a new part and delete the old one: %v → %v", before, after)
	}
	if err := inv.Delete(t.Context(), "u1"); err != nil {
		t.Fatal(err)
	}
	if got := secretNames(t, c); !slices.Equal(got, []string{MemberInventoryPrefix + "-0"}) {
		t.Fatalf("after delete only the head must remain, got %v", got)
	}
	if _, ok := newInventory(t, c).Get("u1"); ok {
		t.Fatal("deleted record read back")
	}
}

// TestInventoryCrashBeforeHeadWrite：新分片写好、目录没写成（崩溃），读回的仍是完整的旧记录；下一个装载者把
// 留下的分片当作遗留分片删掉，之后照常写入。
func TestInventoryCrashBeforeHeadWrite(t *testing.T) {
	failHead := false
	base := fake.NewClientBuilder().Build()
	c := interceptor.NewClient(base, interceptor.Funcs{
		Update: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			if failHead && obj.GetName() == MemberInventoryPrefix+"-0" {
				return errors.New("simulated crash")
			}
			return cl.Update(ctx, obj, opts...)
		},
		// 崩溃时清不掉已写的新分片。
		Delete: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
			if failHead {
				return errors.New("simulated crash")
			}
			return cl.Delete(ctx, obj, opts...)
		},
	})
	inv := newInventory(t, c)
	r := sampleRecord(t, "u1", "system.admin", 0)
	if err := inv.Put(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	committed := secretNames(t, base)
	failHead = true
	r2 := r
	r2.Generation = 9
	if err := inv.Put(t.Context(), r2); err == nil {
		t.Fatal("expected the head write to fail")
	}
	var leftover []string
	for _, n := range secretNames(t, base) {
		if !slices.Contains(committed, n) {
			leftover = append(leftover, n)
		}
	}
	if len(leftover) != 1 {
		t.Fatalf("expected one part left behind by the failed write, got %v", leftover)
	}
	failHead = false

	reloaded := newInventory(t, c)
	got, ok := reloaded.Get("u1")
	if !ok || got.Corrupt || got.Generation != 3 {
		t.Fatalf("after a failed head write the old record must be intact, got ok=%v corrupt=%v gen=%d", ok, got.Corrupt, got.Generation)
	}
	if names := secretNames(t, base); slices.Contains(names, leftover[0]) {
		t.Fatalf("the part left behind by the previous writer was not collected on load: %v", names)
	}
	if err := reloaded.Put(t.Context(), r2); err != nil {
		t.Fatal(err)
	}
	if got := secretNames(t, base); len(got) != 2 {
		t.Fatalf("expected the head and one part, got %v", got)
	}
	if got, _ := newInventory(t, c).Get("u1"); got.Generation != 9 {
		t.Fatalf("generation = %d, want 9", got.Generation)
	}
}

// TestInventoryHeadConflict：另一个写入者改过目录（选主失效）时写入失败，不覆盖。
func TestInventoryHeadConflict(t *testing.T) {
	c := fake.NewClientBuilder().Build()
	a := newInventory(t, c)
	if err := a.Put(t.Context(), sampleRecord(t, "u1", "system.admin", 0)); err != nil {
		t.Fatal(err)
	}
	b := newInventory(t, c)
	if err := b.Put(t.Context(), sampleRecord(t, "u2", "system.guards", 0)); err != nil {
		t.Fatal(err)
	}
	err := a.Put(t.Context(), sampleRecord(t, "u3", "system.about", 0))
	if !apierrors.IsConflict(errors.Unwrap(err)) && !apierrors.IsConflict(err) {
		t.Fatalf("stale writer must get a conflict, got %v", err)
	}
	// 冲突之后 a 重读了目录：不会一直拿着过期的 resourceVersion 写不进去（S10）。重读时 a 看到了 b 的记录，
	// 再写也不会覆盖它。
	if err := a.Put(t.Context(), sampleRecord(t, "u3", "system.about", 0)); err != nil {
		t.Fatalf("after a conflict the writer must refresh its view of the head: %v", err)
	}
	again := newInventory(t, c)
	for _, uid := range []types.UID{"u1", "u2", "u3"} {
		if r, ok := again.Get(uid); !ok || r.Corrupt {
			t.Fatalf("record %s: ok=%v corrupt=%v", uid, ok, r.Corrupt)
		}
	}
}

// TestInventoryWritersDoNotShareParts：两个写入者（选主失效）拿着同一份目录各写一条记录。后写目录的一方冲突，
// 它的分片名与先写成的一方不同：不会覆盖、也不会在失败后删掉对方已经提交的分片（S10）。
func TestInventoryWritersDoNotShareParts(t *testing.T) {
	c := fake.NewClientBuilder().Build()
	a := newInventory(t, c)
	b := newInventory(t, c) // 装载时 fence 了 a，a 的目录 resourceVersion 过期，Next 与 b 相同
	if err := b.Put(t.Context(), sampleRecord(t, "u2", "system.guards", 0)); err != nil {
		t.Fatal(err)
	}
	err := a.Put(t.Context(), sampleRecord(t, "u1", "system.admin", 0))
	if !apierrors.IsConflict(errors.Unwrap(err)) && !apierrors.IsConflict(err) {
		t.Fatalf("the fenced writer must get a conflict, got %v", err)
	}
	got, ok := newInventory(t, c).Get("u2")
	if !ok || got.Corrupt || got.Name != "system.guards" {
		t.Fatalf("the committed record of the other writer was damaged: ok=%v %+v", ok, got)
	}
	if names := secretNames(t, c); len(names) != 2 {
		t.Fatalf("the losing writer's parts must be gone, the winner's kept: %v", names)
	}
}

// TestInventoryLostHeadResponse：目录写进去了，响应丢了（超时）。重读目录认出这次写入已经提交：不删新分片，
// resourceVersion 跟上，后面的写入照常（S10）。
func TestInventoryLostHeadResponse(t *testing.T) {
	lose := false
	c := interceptor.NewClient(fake.NewClientBuilder().Build(), interceptor.Funcs{
		Update: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			err := cl.Update(ctx, obj, opts...)
			if err == nil && lose && obj.GetName() == MemberInventoryPrefix+"-0" {
				lose = false
				return apierrors.NewTimeoutError("response lost", 1)
			}
			return err
		},
	})
	inv := newInventory(t, c)
	r := sampleRecord(t, "u1", "system.admin", 0)
	if err := inv.Put(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	lose = true
	r.Generation = 7
	if err := inv.Put(t.Context(), r); err != nil {
		t.Fatalf("a committed head write whose response was lost must count as written: %v", err)
	}
	if lose {
		t.Fatal("the lost response was not injected")
	}
	r.Generation = 8
	if err := inv.Put(t.Context(), r); err != nil {
		t.Fatalf("the writer must not be stuck on a stale resourceVersion: %v", err)
	}
	got, ok := newInventory(t, c).Get("u1")
	if !ok || got.Corrupt || got.Generation != 8 {
		t.Fatalf("record after the lost response: ok=%v %+v", ok, got)
	}
	if names := secretNames(t, c); len(names) != 2 {
		t.Fatalf("expected the head and the one part of the current record, got %v", names)
	}
}

// TestInventoryUnknownOutcomeKeepsParts：目录写入失败，重读目录也失败：写没写成不知道，新分片不删；清单标为
// 过期，下一次写入先重新装载、返回 ErrInventoryReloaded，再下一次照常（S10）。
func TestInventoryUnknownOutcomeKeepsParts(t *testing.T) {
	var lose, blind bool
	c := interceptor.NewClient(fake.NewClientBuilder().Build(), interceptor.Funcs{
		Update: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			err := cl.Update(ctx, obj, opts...)
			if err == nil && lose && obj.GetName() == MemberInventoryPrefix+"-0" {
				lose, blind = false, true
				return apierrors.NewTimeoutError("response lost", 1)
			}
			return err
		},
		Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if blind && key.Name == MemberInventoryPrefix+"-0" {
				blind = false
				return apierrors.NewServiceUnavailable("flap")
			}
			return cl.Get(ctx, key, obj, opts...)
		},
	})
	inv := newInventory(t, c)
	r := sampleRecord(t, "u1", "system.admin", 0)
	if err := inv.Put(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	r.Generation = 7
	lose = true
	if err := inv.Put(t.Context(), r); err == nil {
		t.Fatal("an unknown outcome must be reported")
	}
	// 这次写入其实提交了：它的分片必须还在，否则目录指向的记录读不回来。
	if got, ok := newInventory(t, c).Get("u1"); !ok || got.Corrupt || got.Generation != 7 {
		t.Fatalf("the parts of a write of unknown outcome were deleted: ok=%v %+v", ok, got)
	}
	r.Generation = 8
	if err := inv.Put(t.Context(), r); !errors.Is(err, ErrInventoryReloaded) {
		t.Fatalf("the next write must reload first: %v", err)
	}
	if err := inv.Put(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if got, _ := newInventory(t, c).Get("u1"); got.Generation != 8 {
		t.Fatalf("generation = %d, want 8", got.Generation)
	}
}

// TestInventoryTransientReadIsNotCorrupt：装载时读分片遇到暂时性错误，装载失败、可以重试；不把完好的记录标成
// 读不回来（S9）。
func TestInventoryTransientReadIsNotCorrupt(t *testing.T) {
	flaky := false
	c := interceptor.NewClient(fake.NewClientBuilder().Build(), interceptor.Funcs{
		Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if flaky && key.Name != MemberInventoryPrefix+"-0" {
				flaky = false
				return apierrors.NewServiceUnavailable("flap")
			}
			return cl.Get(ctx, key, obj, opts...)
		},
	})
	if err := newInventory(t, c).Put(t.Context(), sampleRecord(t, "u1", "system.admin", 0)); err != nil {
		t.Fatal(err)
	}
	flaky = true
	inv := NewInventory(c, names.SystemNamespace, MemberInventoryPrefix, logr.Discard())
	err := inv.Load(t.Context())
	if err == nil || !apierrors.IsServiceUnavailable(errors.Unwrap(err)) && !strings.Contains(err.Error(), "flap") {
		t.Fatalf("a transient read error must fail the load, got %v", err)
	}
	if err := inv.Put(t.Context(), Record{UID: "x"}); !errors.Is(err, ErrNotLoaded) {
		t.Fatalf("a failed first load must leave the inventory unloaded: %v", err)
	}
	if err := inv.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if r, ok := inv.Get("u1"); !ok || r.Corrupt || len(r.Objects) != 1 {
		t.Fatalf("record after the retried load: ok=%v %+v", ok, r)
	}
}

// TestInventoryCorruptionKinds：只有确定读不回来的情况才标 Corrupt：分片不存在、摘要不符、解不开 gzip、
// 解不开 JSON、记录里的 UID 与目录不符（S9）。
func TestInventoryCorruptionKinds(t *testing.T) {
	gz := func(b []byte) []byte {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		_, _ = zw.Write(b)
		_ = zw.Close()
		return buf.Bytes()
	}
	otherUID, err := json.Marshal(Record{UID: "someone-else", Name: "system.admin"})
	if err != nil {
		t.Fatal(err)
	}
	for name, damage := range map[string]func(t *testing.T, c client.Client, inv *Inventory){
		"missing part": func(t *testing.T, c client.Client, inv *Inventory) {
			part := inv.head.Records["u1"].Parts[0]
			if err := c.Delete(t.Context(), &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: names.SystemNamespace, Name: part}}); err != nil {
				t.Fatal(err)
			}
		},
		"digest mismatch": func(t *testing.T, c client.Client, inv *Inventory) {
			rewritePart(t, c, inv, []byte("not the bytes the head describes"), false)
		},
		"not gzip": func(t *testing.T, c client.Client, inv *Inventory) {
			rewritePart(t, c, inv, []byte("plain bytes"), true)
		},
		"not json": func(t *testing.T, c client.Client, inv *Inventory) {
			rewritePart(t, c, inv, gz([]byte("{not json")), true)
		},
		"uid mismatch": func(t *testing.T, c client.Client, inv *Inventory) {
			rewritePart(t, c, inv, gz(otherUID), true)
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := fake.NewClientBuilder().Build()
			inv := newInventory(t, c)
			if err := inv.Put(t.Context(), sampleRecord(t, "u1", "system.admin", 0)); err != nil {
				t.Fatal(err)
			}
			damage(t, c, inv)
			got, ok := newInventory(t, c).Get("u1")
			if !ok || !got.Corrupt || got.Source != "system.admin" {
				t.Fatalf("record after %s: ok=%v %+v", name, ok, got)
			}
		})
	}
}

// rewritePart 把记录 u1 的唯一分片换成 data；fixHead 为真时目录里的长度与摘要也改成 data 的（只坏在内容上）。
func rewritePart(t *testing.T, c client.Client, inv *Inventory, data []byte, fixHead bool) {
	t.Helper()
	e := inv.head.Records["u1"]
	if len(e.Parts) != 1 {
		t.Fatalf("expected one part, got %v", e.Parts)
	}
	var s corev1.Secret
	if err := c.Get(t.Context(), client.ObjectKey{Namespace: names.SystemNamespace, Name: e.Parts[0]}, &s); err != nil {
		t.Fatal(err)
	}
	s.Data[partDataKey] = data
	if err := c.Update(t.Context(), &s); err != nil {
		t.Fatal(err)
	}
	if !fixHead {
		return
	}
	h, rv, err := inv.readHead(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	e.Digest, e.Size = digestOf(data), len(data)
	h.Records["u1"] = e
	if _, err := inv.writeHead(t.Context(), rv, h); err != nil {
		t.Fatal(err)
	}
}

func TestInventoryCorruptRecord(t *testing.T) {
	c := fake.NewClientBuilder().Build()
	inv := newInventory(t, c)
	if err := inv.Put(t.Context(), sampleRecord(t, "u1", "system.admin", 0)); err != nil {
		t.Fatal(err)
	}
	if err := inv.Put(t.Context(), sampleRecord(t, "u2", "system.guards", 0)); err != nil {
		t.Fatal(err)
	}
	// 篡改 u1 的分片。
	part := inv.head.Records["u1"].Parts[0]
	var s corev1.Secret
	if err := c.Get(t.Context(), client.ObjectKey{Namespace: names.SystemNamespace, Name: part}, &s); err != nil {
		t.Fatal(err)
	}
	s.Data[partDataKey][len(s.Data[partDataKey])-1] ^= 0xff
	if err := c.Update(t.Context(), &s); err != nil {
		t.Fatal(err)
	}
	reloaded := newInventory(t, c)
	bad, _ := reloaded.Get("u1")
	if !bad.Corrupt || bad.Name != "system.admin" || bad.Source != "system.admin" || len(bad.Objects) != 0 {
		t.Fatalf("tampered record: %+v", bad)
	}
	if good, _ := reloaded.Get("u2"); good.Corrupt {
		t.Fatal("one bad record must not spoil the others")
	}
}

func TestInventoryNotLoaded(t *testing.T) {
	inv := NewInventory(fake.NewClientBuilder().Build(), names.SystemNamespace, MemberInventoryPrefix, logr.Discard())
	if err := inv.Put(t.Context(), Record{UID: "x"}); !errors.Is(err, ErrNotLoaded) {
		t.Fatalf("err = %v", err)
	}
}
