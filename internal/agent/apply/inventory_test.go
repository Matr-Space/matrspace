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
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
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

// TestInventoryCrashBeforeHeadWrite：新分片写好、目录没写成（崩溃或冲突），读回的仍是完整的旧记录；下一次写入
// 覆盖留下的分片名。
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
	failHead = true
	r2 := r
	r2.Generation = 9
	if err := inv.Put(t.Context(), r2); err == nil {
		t.Fatal("expected the head write to fail")
	}
	orphans := secretNames(t, base)
	failHead = false

	reloaded := newInventory(t, c)
	got, ok := reloaded.Get("u1")
	if !ok || got.Corrupt || got.Generation != 3 {
		t.Fatalf("after a failed head write the old record must be intact, got ok=%v corrupt=%v gen=%d", ok, got.Corrupt, got.Generation)
	}
	if err := reloaded.Put(t.Context(), r2); err != nil {
		t.Fatalf("the orphaned part name must be reusable: %v", err)
	}
	if got := secretNames(t, base); len(got) > len(orphans) {
		t.Fatalf("orphan not reused: before %v, after %v", orphans, got)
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
	if _, ok := newInventory(t, c).Get("u2"); !ok {
		t.Fatal("the other writer's record was overwritten")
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
