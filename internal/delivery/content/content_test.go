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
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
)

// obj 用 JSON 字面量写一个对象，测试里少写嵌套 map。
func obj(t testing.TB, s string) *unstructured.Unstructured {
	t.Helper()
	u := &unstructured.Unstructured{}
	if err := u.UnmarshalJSON([]byte(s)); err != nil {
		t.Fatalf("bad test object %s: %v", s, err)
	}
	return u
}

// typed 把 typed 对象转成 unstructured，带出 creationTimestamp: null 这类字段，与渲染器的做法相同。
func typed(t testing.TB, o runtime.Object, apiVersion, kind string) *unstructured.Unstructured {
	t.Helper()
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(o)
	if err != nil {
		t.Fatal(err)
	}
	u := &unstructured.Unstructured{Object: m}
	u.SetAPIVersion(apiVersion)
	u.SetKind(kind)
	return u
}

func clusterRole(name string, rules ...rbacv1.PolicyRule) *rbacv1.ClusterRole {
	return &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name}, Rules: rules}
}

// TestCanonicalizeStable 检查规范化的结果不随输入的顺序、map 的构造顺序与服务端元数据变化。
func TestCanonicalizeStable(t *testing.T) {
	a := []*unstructured.Unstructured{
		obj(t, `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"b","labels":{"z":"1","a":"2"}}}`),
		obj(t, `{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"RoleBinding","metadata":{"name":"r","namespace":"b"},"roleRef":{"apiGroup":"rbac.authorization.k8s.io","kind":"ClusterRole","name":"x"}}`),
		obj(t, `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"a"}}`),
	}
	b := []*unstructured.Unstructured{
		// 同样的对象，换顺序、换键序，另带服务端字段与 status。
		obj(t, `{"metadata":{"name":"a","uid":"1234","resourceVersion":"7","creationTimestamp":"2026-01-01T00:00:00Z","generation":3,"managedFields":[{"manager":"x"}]},"kind":"Namespace","apiVersion":"v1","status":{"phase":"Active"}}`),
		obj(t, `{"kind":"RoleBinding","apiVersion":"rbac.authorization.k8s.io/v1","roleRef":{"name":"x","kind":"ClusterRole","apiGroup":"rbac.authorization.k8s.io"},"metadata":{"namespace":"b","name":"r","selfLink":"/x"}}`),
		obj(t, `{"apiVersion":"v1","kind":"Namespace","metadata":{"labels":{"a":"2","z":"1"},"name":"b","deletionTimestamp":null,"deletionGracePeriodSeconds":30}}`),
	}
	ca, err := Canonicalize(a)
	if err != nil {
		t.Fatal(err)
	}
	cb, err := Canonicalize(b)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ca, cb) {
		t.Fatalf("canonical forms differ:\n%s\n%s", ca, cb)
	}
	want := `[{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"a"}},` +
		`{"apiVersion":"v1","kind":"Namespace","metadata":{"labels":{"a":"2","z":"1"},"name":"b"}},` +
		`{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"RoleBinding","metadata":{"name":"r","namespace":"b"},"roleRef":{"apiGroup":"rbac.authorization.k8s.io","kind":"ClusterRole","name":"x"}}]`
	if string(ca) != want {
		t.Fatalf("canonical form:\n got %s\nwant %s", ca, want)
	}
	// 规范化不改动输入。
	if _, ok := b[0].Object["status"]; !ok {
		t.Fatal("Canonicalize modified its input")
	}
}

// TestCanonicalizeTypedEqualsDecoded 检查 typed 对象转出的内容与从 JSON 解出的同一内容规范化结果相同：
// hub 用前者，agent 用后者，整体摘要要对得上。
func TestCanonicalizeTypedEqualsDecoded(t *testing.T) {
	two := int32(2)
	in := []*unstructured.Unstructured{
		typed(t, clusterRole("matr:role:global:viewer", rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"}}),
			"rbac.authorization.k8s.io/v1", "ClusterRole"),
		typed(t, &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: "q", Namespace: "ns"}}, "v1", "ResourceQuota"),
		typed(t, &corev1.ReplicationController{ObjectMeta: metav1.ObjectMeta{Name: "rc", Namespace: "ns"}, Spec: corev1.ReplicationControllerSpec{Replicas: &two}}, "v1", "ReplicationController"),
	}
	c1, err := Canonicalize(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(c1), "creationTimestamp") || strings.Contains(string(c1), "status") {
		t.Fatalf("server fields left in %s", c1)
	}
	decoded, err := parseArray(c1)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := Canonicalize(decoded)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(c1, c2) {
		t.Fatalf("not stable across a decode:\n%s\n%s", c1, c2)
	}
}

// TestCanonicalizeSortKeyHasGroup 检查排序键含 API 组：core 的 events 与 events.k8s.io 的 events 同名不撞键（K-21）。
func TestCanonicalizeSortKeyHasGroup(t *testing.T) {
	c, err := Canonicalize([]*unstructured.Unstructured{
		obj(t, `{"apiVersion":"events.k8s.io/v1","kind":"Event","metadata":{"name":"e","namespace":"n"}}`),
		obj(t, `{"apiVersion":"v1","kind":"Event","metadata":{"name":"e","namespace":"n"}}`),
	})
	if err != nil {
		t.Fatalf("same kind and name in two groups: %v", err)
	}
	if !strings.HasPrefix(string(c), `[{"apiVersion":"v1"`) {
		t.Fatalf("the core group sorts first: %s", c)
	}
}

func TestCanonicalizeRejects(t *testing.T) {
	for _, tc := range []struct {
		name string
		objs []*unstructured.Unstructured
	}{
		{"nil object", []*unstructured.Unstructured{nil}},
		{"no apiVersion", []*unstructured.Unstructured{{Object: map[string]any{"kind": "ConfigMap", "metadata": map[string]any{"name": "a"}}}}},
		{"bad apiVersion", []*unstructured.Unstructured{{Object: map[string]any{"apiVersion": "a/b/c", "kind": "ConfigMap", "metadata": map[string]any{"name": "a"}}}}},
		{"no kind", []*unstructured.Unstructured{{Object: map[string]any{"apiVersion": "v1", "metadata": map[string]any{"name": "a"}}}}},
		{"no metadata", []*unstructured.Unstructured{{Object: map[string]any{"apiVersion": "v1", "kind": "ConfigMap"}}}},
		{"no name", []*unstructured.Unstructured{obj(t, `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"generateName":"a-"}}`)}},
		{"non-string namespace", []*unstructured.Unstructured{{Object: map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "a", "namespace": int64(3)}}}}},
		{"owner references", []*unstructured.Unstructured{obj(t, `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a","ownerReferences":[{"apiVersion":"v1","kind":"Pod","name":"p","uid":"u"}]}}`)}},
		{"duplicate", []*unstructured.Unstructured{
			obj(t, `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a","namespace":"n"}}`),
			obj(t, `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a","namespace":"n"},"data":{"x":"y"}}`),
		}},
		{"two versions of one object", []*unstructured.Unstructured{
			obj(t, `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"a","namespace":"n"}}`),
			obj(t, `{"apiVersion":"apps/v1beta1","kind":"Deployment","metadata":{"name":"a","namespace":"n"}}`),
		}},
		{"unencodable value", []*unstructured.Unstructured{{Object: map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "a"}, "x": math.Inf(1)}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Canonicalize(tc.objs); !errors.Is(err, ErrInvalidObject) {
				t.Fatalf("err = %v, want ErrInvalidObject", err)
			}
		})
	}
	// 空的 ownerReferences 等于没有。
	if _, err := Canonicalize([]*unstructured.Unstructured{obj(t, `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a","ownerReferences":[]}}`)}); err != nil {
		t.Fatalf("empty ownerReferences: %v", err)
	}
}

// fetcher 把编码结果当作已经建好的 ConfigMap。
func fetcher(enc *Encoded) func(string) ([]byte, error) {
	m := map[string][]byte{}
	for _, p := range enc.Parts {
		m[p.Name] = p.Data
	}
	return func(name string) ([]byte, error) {
		d, ok := m[name]
		if !ok {
			return nil, fmt.Errorf("ConfigMap %s not found", name)
		}
		return d, nil
	}
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	in := []*unstructured.Unstructured{
		obj(t, `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"shop-web-prod","labels":{"matrspace.com/owner":"0b6a"}}}`),
		obj(t, `{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"RoleBinding","metadata":{"name":"matr:project:admin","namespace":"shop-web-prod"},"roleRef":{"apiGroup":"rbac.authorization.k8s.io","kind":"ClusterRole","name":"matr:role:project:admin"},"subjects":[{"apiGroup":"rbac.authorization.k8s.io","kind":"Group","name":"matr:project:shop:web:admin"}]}`),
		obj(t, `{"apiVersion":"v1","kind":"ResourceQuota","metadata":{"name":"q","namespace":"shop-web-prod"},"spec":{"hard":{"pods":"10"}}}`),
	}
	enc, err := Encode(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(enc.Parts) != 1 {
		t.Fatalf("%d parts, want 1", len(enc.Parts))
	}
	canonical, _ := Canonicalize(in)
	if enc.Digest != Digest(canonical) {
		t.Fatalf("digest %s is not the digest of the canonical form", enc.Digest)
	}
	p := enc.Parts[0]
	if p.Digest != enc.Digest || p.Name != "bdc-"+strings.TrimPrefix(p.Digest, "sha256:")[:20] || p.Size != int64(len(p.Data)) {
		t.Fatalf("part %+v", p)
	}
	src := enc.Source()
	if err := ValidateSource(src); err != nil {
		t.Fatal(err)
	}
	out, err := Decode(src, fetcher(enc))
	if err != nil {
		t.Fatal(err)
	}
	again, _ := Canonicalize(out)
	if !bytes.Equal(again, canonical) {
		t.Fatalf("decoded content differs:\n%s\n%s", again, canonical)
	}
}

// TestEncodeEmpty 检查没有对象时是一片空数组（system.registration 只带终结器，RFC 0002 §6.3）。
func TestEncodeEmpty(t *testing.T) {
	enc, err := Encode(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(enc.Parts) != 1 || enc.Digest != Digest([]byte("[]")) || enc.Parts[0].Digest != enc.Digest {
		t.Fatalf("empty content encoded as %+v", enc)
	}
	out, err := Decode(enc.Source(), fetcher(enc))
	if err != nil || len(out) != 0 {
		t.Fatalf("Decode = %v, %v", out, err)
	}
}

// TestEncodeDeterministic 检查同样的对象（顺序不同）得到同样的片：ConfigMap 名不变，不会每次调谐都换一批。
func TestEncodeDeterministic(t *testing.T) {
	objs := namespaces(50)
	a, err := Encode(objs)
	if err != nil {
		t.Fatal(err)
	}
	rev := make([]*unstructured.Unstructured, len(objs))
	for i := range objs {
		rev[i] = objs[len(objs)-1-i]
	}
	b, err := Encode(rev)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatal("encoding depends on the input order")
	}
}

// namespaces 生成 n 个带归属标签的命名空间。
func namespaces(n int) []*unstructured.Unstructured {
	out := make([]*unstructured.Unstructured, n)
	for i := range out {
		out[i] = &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "v1", "kind": "Namespace",
			"metadata": map[string]any{
				"name":   fmt.Sprintf("ns-%05d", i),
				"labels": map[string]any{"matrspace.com/owner": fmt.Sprintf("claim-%d", i)},
			},
		}}
	}
	return out
}

// bulky 生成 n 个各带 size 个随机十六进制字符的 ConfigMap：随机内容压缩后约为原长的一半，少量对象就能撑满
// 多片。
func bulky(t testing.TB, n, size int) []*unstructured.Unstructured {
	t.Helper()
	out := make([]*unstructured.Unstructured, n)
	for i := range out {
		b := make([]byte, size/2)
		if _, err := rand.Read(b); err != nil {
			t.Fatal(err)
		}
		out[i] = &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "v1", "kind": "ConfigMap",
			"metadata": map[string]any{"name": fmt.Sprintf("cm-%03d", i), "namespace": "n"},
			"data":     map[string]any{"x": hex.EncodeToString(b)},
		}}
	}
	return out
}

// TestEncodeSplitsParts 检查放不进一片时按对象边界切成多片：每片压缩后不超过上限，片按顺序拼起来就是全部
// 对象，贪心（除最后一片外，每片再多放一个对象就超限），解码得回原内容。
func TestEncodeSplitsParts(t *testing.T) {
	if testing.Short() {
		t.Skip("-short：跳过要压缩几 MiB 随机数据的测试")
	}
	// 每个对象压缩后约 120 KiB，18 个约 2.1 MiB，一片放不下。
	objs := bulky(t, 18, 240<<10)
	enc, err := Encode(objs)
	if err != nil {
		t.Fatal(err)
	}
	if len(enc.Parts) < 3 {
		t.Fatalf("%d parts, want at least 3", len(enc.Parts))
	}
	items, err := normalize(objs)
	if err != nil {
		t.Fatal(err)
	}
	start := 0
	for i, p := range enc.Parts {
		if p.Size > MaxPartBytes || p.Size != int64(len(p.Data)) {
			t.Fatalf("part %d is %d bytes", i, p.Size)
		}
		raw, err := gunzip(p.Data, MaxContentBytes)
		if err != nil {
			t.Fatal(err)
		}
		part, err := parseArray(raw)
		if err != nil {
			t.Fatal(err)
		}
		end := start + len(part)
		if !bytes.Equal(raw, join(items[start:end])) {
			t.Fatalf("part %d is not the canonical slice [%d, %d)", i, start, end)
		}
		if i < len(enc.Parts)-1 {
			more, _ := gzipBytes(join(items[start : end+1]))
			if len(more) <= MaxPartBytes {
				t.Fatalf("part %d is not greedy: one more object still fits", i)
			}
		}
		start = end
	}
	if start != len(items) {
		t.Fatalf("parts cover %d of %d objects", start, len(items))
	}
	out, err := Decode(enc.Source(), fetcher(enc))
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != len(objs) {
		t.Fatalf("decoded %d objects, want %d", len(out), len(objs))
	}

	// 只改一个对象：前面的片不变（ConfigMap 可以复用），后面的变。
	last := objs[len(objs)-1].DeepCopy()
	last.Object["data"] = map[string]any{"x": "changed"}
	changed := append(append([]*unstructured.Unstructured{}, objs[:len(objs)-1]...), last)
	enc2, err := Encode(changed)
	if err != nil {
		t.Fatal(err)
	}
	if enc2.Parts[0].Name != enc.Parts[0].Name || enc2.Digest == enc.Digest {
		t.Fatal("changing the last object should keep the first part and change the digest")
	}
}

func TestEncodeTooLarge(t *testing.T) {
	if testing.Short() {
		t.Skip("-short：跳过要压缩几 MiB 随机数据的测试")
	}
	// 单个对象压缩后就超过一片。
	if _, err := Encode(bulky(t, 1, 2<<20)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("one huge object: err = %v, want ErrTooLarge", err)
	}
	// 每个约 500 KiB 压缩后，两个放不进一片：12 个要 12 片，超过 5 片。
	if _, err := Encode(bulky(t, 12, 1000<<10)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("too many parts: err = %v, want ErrTooLarge", err)
	}
}

func TestEncodeTooLargeUncompressed(t *testing.T) {
	if testing.Short() {
		t.Skip("-short")
	}
	// 高度可压缩的内容：压缩后很小，但规范化后超过 MaxContentBytes。
	big := strings.Repeat("a", MaxContentBytes)
	_, err := Encode([]*unstructured.Unstructured{{Object: map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "a"}, "data": map[string]any{"x": big},
	}}})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}

func gz(t testing.TB, b []byte) []byte {
	t.Helper()
	d, err := gzipBytes(b)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// TestDecodeDetectsTampering 检查 agent 一侧拒绝被改动的内容：片的字节、片的摘要、整体摘要、片名、
// 片的顺序与内容的组合。
func TestDecodeDetectsTampering(t *testing.T) {
	in := []*unstructured.Unstructured{
		obj(t, `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"a","labels":{"pod-security.kubernetes.io/enforce":"baseline"}}}`),
		obj(t, `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"b"}}`),
	}
	enc, err := Encode(in)
	if err != nil {
		t.Fatal(err)
	}
	good := enc.Source()
	honest := fetcher(enc)

	// 把 baseline 改成 privileged，重新压缩（字节数也跟着变）。
	raw, _ := gunzip(enc.Parts[0].Data, MaxContentBytes)
	evil := bytes.Replace(raw, []byte("baseline"), []byte("privileged"), 1)
	evilData := gz(t, evil)

	withPart := func(mut func(*deliveryv1alpha1.GeneratedPart)) deliveryv1alpha1.GeneratedSource {
		s := *good.DeepCopy()
		mut(&s.Parts[0])
		return s
	}
	for _, tc := range []struct {
		name  string
		src   deliveryv1alpha1.GeneratedSource
		fetch func(string) ([]byte, error)
		want  error
	}{
		{"replaced bytes, same size claim", good, func(string) ([]byte, error) { return evilData, nil }, ErrDigestMismatch},
		{"replaced bytes and size", withPart(func(p *deliveryv1alpha1.GeneratedPart) { p.Size = int64(len(evilData)) }),
			func(string) ([]byte, error) { return evilData, nil }, ErrDigestMismatch},
		{"replaced bytes, size and part digest", withPart(func(p *deliveryv1alpha1.GeneratedPart) {
			p.Size, p.Digest = int64(len(evilData)), Digest(evil)
			p.ConfigMapName = ConfigMapName(p.Digest)
		}), func(string) ([]byte, error) { return evilData, nil }, ErrDigestMismatch},
		{"truncated", good, func(string) ([]byte, error) { return enc.Parts[0].Data[:10], nil }, ErrDigestMismatch},
		{"not gzip", withPart(func(p *deliveryv1alpha1.GeneratedPart) { p.Size = 3 }),
			func(string) ([]byte, error) { return []byte("abc"), nil }, ErrMalformed},
		{"part name not derived from its digest", withPart(func(p *deliveryv1alpha1.GeneratedPart) { p.ConfigMapName = "bdc-00000000000000000000" }), honest, ErrInvalidSource},
		{"bad encoding", func() deliveryv1alpha1.GeneratedSource { s := *good.DeepCopy(); s.Encoding = "zstd+json"; return s }(), honest, ErrInvalidSource},
		{"no parts", func() deliveryv1alpha1.GeneratedSource { s := *good.DeepCopy(); s.Parts = nil; return s }(), honest, ErrInvalidSource},
		{"bad digest", func() deliveryv1alpha1.GeneratedSource { s := *good.DeepCopy(); s.Digest = "sha256:XYZ"; return s }(), honest, ErrInvalidSource},
		{"whole digest changed", func() deliveryv1alpha1.GeneratedSource {
			s := *good.DeepCopy()
			s.Digest = Digest([]byte("other"))
			return s
		}(), honest, ErrDigestMismatch},
		{"fetch error", good, func(string) ([]byte, error) { return nil, errors.New("boom") }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := Decode(tc.src, tc.fetch)
			if err == nil || out != nil {
				t.Fatalf("Decode accepted tampered content: %v", out)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}

	// 片内容不是规范化的写法（键序不同、带 status）：片摘要按这份字节记，但重新规范化后与整体摘要不符。
	t.Run("non-canonical part", func(t *testing.T) {
		raw := []byte(`[{"kind":"Namespace","apiVersion":"v1","metadata":{"name":"a"},"status":{"phase":"Active"}}]`)
		data := gz(t, raw)
		d := Digest(raw)
		src := deliveryv1alpha1.GeneratedSource{Digest: d, Encoding: deliveryv1alpha1.EncodingGzipJSON,
			Parts: []deliveryv1alpha1.GeneratedPart{{ConfigMapName: ConfigMapName(d), Digest: d, Size: int64(len(data))}}}
		if _, err := Decode(src, func(string) ([]byte, error) { return data, nil }); !errors.Is(err, ErrDigestMismatch) {
			t.Fatalf("err = %v, want ErrDigestMismatch", err)
		}
	})

	// 片里不是对象数组。
	for _, raw := range []string{`{"a":1}`, `[1,2]`, `null`, `[{"apiVersion":"v1"}]`, `[] []`} {
		t.Run("malformed "+raw, func(t *testing.T) {
			data := gz(t, []byte(raw))
			d := Digest([]byte(raw))
			src := deliveryv1alpha1.GeneratedSource{Digest: d, Encoding: deliveryv1alpha1.EncodingGzipJSON,
				Parts: []deliveryv1alpha1.GeneratedPart{{ConfigMapName: ConfigMapName(d), Digest: d, Size: int64(len(data))}}}
			if _, err := Decode(src, func(string) ([]byte, error) { return data, nil }); !errors.Is(err, ErrMalformed) {
				t.Fatalf("err = %v, want ErrMalformed", err)
			}
		})
	}
}

// TestDecodeBomb 检查解压后超过 MaxContentBytes 的片被拒绝，且不会把它全部读进内存。
func TestDecodeBomb(t *testing.T) {
	if testing.Short() {
		t.Skip("-short")
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	zeros := make([]byte, 1<<20)
	for range MaxContentBytes>>20 + 1 {
		_, _ = zw.Write(zeros)
	}
	_ = zw.Close()
	data := buf.Bytes()
	d := Digest([]byte("whatever"))
	src := deliveryv1alpha1.GeneratedSource{Digest: d, Encoding: deliveryv1alpha1.EncodingGzipJSON,
		Parts: []deliveryv1alpha1.GeneratedPart{{ConfigMapName: ConfigMapName(d), Digest: d, Size: int64(len(data))}}}
	if _, err := Decode(src, func(string) ([]byte, error) { return data, nil }); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}

func TestPartData(t *testing.T) {
	yes, no := true, false
	ok := &corev1.ConfigMap{Immutable: &yes, BinaryData: map[string][]byte{deliveryv1alpha1.ContentKey: []byte("x")}}
	if d, err := PartData(ok); err != nil || string(d) != "x" {
		t.Fatalf("PartData = %q, %v", d, err)
	}
	for name, cm := range map[string]*corev1.ConfigMap{
		"mutable":       {Immutable: &no, BinaryData: map[string][]byte{deliveryv1alpha1.ContentKey: []byte("x")}},
		"immutable nil": {BinaryData: map[string][]byte{deliveryv1alpha1.ContentKey: []byte("x")}},
		"missing key":   {Immutable: &yes, BinaryData: map[string][]byte{"other": []byte("x")}},
		"extra key":     {Immutable: &yes, BinaryData: map[string][]byte{deliveryv1alpha1.ContentKey: []byte("x"), "y": nil}},
		"data too":      {Immutable: &yes, BinaryData: map[string][]byte{deliveryv1alpha1.ContentKey: []byte("x")}, Data: map[string]string{"a": "b"}},
	} {
		if _, err := PartData(cm); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: err = %v, want ErrMalformed", name, err)
		}
	}
}

// FuzzDecode 把任意字节当作一片交给 Decode（agent 读到的 ConfigMap 内容不可信）：不得 panic；接受时，
// 返回的对象重新规范化后摘要等于声明的整体摘要。
func FuzzDecode(f *testing.F) {
	enc, err := Encode([]*unstructured.Unstructured{obj(f, `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"a"}}`)})
	if err != nil {
		f.Fatal(err)
	}
	raw, _ := gunzip(enc.Parts[0].Data, MaxContentBytes)
	f.Add(raw, true)
	f.Add([]byte(`[]`), true)
	f.Add([]byte(`[{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"x","namespace":"y"},"data":{"a":1e400}}]`), true)
	f.Add([]byte(`[{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"x"},"n":9007199254740993}]`), true)
	f.Add([]byte(`[{"a":1,"a":2}]`), false)
	f.Add(enc.Parts[0].Data, false)
	f.Fuzz(func(t *testing.T, b []byte, compress bool) {
		data := b
		uncompressed := b
		if compress {
			data = gz(t, b)
		} else if r, err := gunzip(b, MaxContentBytes); err == nil {
			uncompressed = r
		}
		if len(data) == 0 || len(data) > MaxPartBytes {
			return
		}
		// 声明的整体摘要取片字节本身：只有片恰好是规范化写法时才会被接受。
		d := Digest(uncompressed)
		src := deliveryv1alpha1.GeneratedSource{Digest: d, Encoding: deliveryv1alpha1.EncodingGzipJSON,
			Parts: []deliveryv1alpha1.GeneratedPart{{ConfigMapName: ConfigMapName(d), Digest: d, Size: int64(len(data))}}}
		out, err := Decode(src, func(string) ([]byte, error) { return data, nil })
		if err != nil {
			return
		}
		c, err := Canonicalize(out)
		if err != nil {
			t.Fatalf("Decode returned objects that do not canonicalize: %v", err)
		}
		if Digest(c) != d {
			t.Fatalf("accepted content with digest %s, want %s", Digest(c), d)
		}
	})
}

// FuzzCanonicalize 检查规范化是幂等的、经过一次编码解码不变：从任意 JSON 数组出发，能规范化的内容
// Encode 之后 Decode，再规范化，字节相同。
func FuzzCanonicalize(f *testing.F) {
	f.Add([]byte(`[{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"a","labels":{"x":"y"}}}]`))
	f.Add([]byte(`[{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a","namespace":"b"},"data":{"k":"<&> "},"n":[1.5,-0,1e21,12345678901234567]}]`))
	f.Add([]byte(`[{"apiVersion":"x.io/v1","kind":"K","metadata":{"name":"a"},"s":"\ud800"}]`))
	f.Fuzz(func(t *testing.T, b []byte) {
		objs, err := parseArray(b)
		if err != nil {
			return
		}
		c1, err := Canonicalize(objs)
		if err != nil {
			return
		}
		enc, err := Encode(objs)
		if err != nil {
			t.Fatalf("Canonicalize accepted what Encode rejects: %v", err)
		}
		if enc.Digest != Digest(c1) {
			t.Fatal("Encode digest differs from the canonical digest")
		}
		out, err := Decode(enc.Source(), fetcher(enc))
		if err != nil {
			t.Fatalf("Decode rejected what Encode produced: %v", err)
		}
		c2, err := Canonicalize(out)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(c1, c2) {
			t.Fatalf("not stable:\n%s\n%s", c1, c2)
		}
	})
}
