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

// Package content 是 hub 生成的内容（系统类与租户类 BundleDeployment）的承载格式，hub 与 agent 共用
// （RFC 0002 §6.4；v0.3.0 集成计划 §3.4、决定 K-21）：
//
//   - Canonicalize 把一组对象写成规范化的 JSON 数组：去掉 status 与服务端写的元数据，按
//     （API 组, 种类, 命名空间, 名字）排序，键排序后序列化。整体摘要取这份字节的 SHA-256。排序键里有 API 组，
//     是为了让 core 的 events 与 events.k8s.io 的 events 这类同名种类不撞键（K-21 对 RFC 0002 §6.4 的补充）。
//   - Encode 按对象边界把规范化数组切成至多 5 片，每片自身是一个 JSON 数组，gzip 压缩后不超过 900 KiB；
//     片摘要取未压缩的片字节。承载每片的 ConfigMap 名为 bdc-<片摘要的前 20 位十六进制>，内容只变了一片时
//     其余片的名字不变，可以复用。
//   - Decode 是 agent 一侧：逐片核对字节数、解压、核对片摘要，拼起来重新规范化，再核对整体摘要。摘要只防
//     传输错误与 hub 的代码缺陷，不防 hub 失守（RFC 0002 §6.4）。
//   - Writer（writer.go）是 hub 一侧：把编码结果写成不可变 ConfigMap 与 BundleDeployment，并按“保留两版”
//     回收旧片。
//
// 包只依赖 API 类型与 controller-runtime 的 client 接口，不依赖网关或控制器，agent 可以引用
// （集成计划 XK16 的白名单）。
package content

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	utiljson "k8s.io/apimachinery/pkg/util/json"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
)

// 体积上限。
const (
	// MaxParts 是单个 BundleDeployment 至多分几片（RFC 0002 §6.4）。
	MaxParts = deliveryv1alpha1.MaxGeneratedParts
	// MaxPartBytes 是每片压缩后的字节数上限：900 KiB，ConfigMap 的上限是 1 MiB（RFC 0002 §6.4）。
	MaxPartBytes = deliveryv1alpha1.MaxPartBytes
	// MaxContentBytes 是整份内容规范化后（未压缩）的字节数上限。RFC 只限压缩后的体积；这里另限未压缩的，
	// 是为了让 agent 解压时有一个与 hub 一致的上限：hub 写得出的内容 agent 一定解得开，反过来一份压缩率
	// 异常高的内容（压缩炸弹）在 agent 上至多占这么多内存。验证 2 的 2,000 个环境命名空间规范化后
	// 6.13 MiB（RFC 0002 §6.4 的容量估算），64 MiB 留了十倍的余量。
	MaxContentBytes = 64 << 20
)

// 摘要的写法：sha256:<64 位小写十六进制>。
const digestPrefix = "sha256:"

var digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// 错误。都可以用 errors.Is 判断；返回的错误里另带具体原因。
var (
	// ErrInvalidObject 表示对象不能进生成内容：缺 apiVersion、kind 或名字，带 ownerReferences，或重复。
	ErrInvalidObject = errors.New("invalid object in generated content")
	// ErrTooLarge 表示内容超出 MaxParts × MaxPartBytes、MaxContentBytes，或单个对象压缩后就超过
	// MaxPartBytes。hub 一侧据此置 Cluster 的 ContentBudget 条件，不下发这一版（MC-09）。
	ErrTooLarge = errors.New("generated content too large")
	// ErrInvalidSource 表示 spec.source.generated 本身不合格：编码、片数、摘要或 ConfigMap 名的写法不对。
	ErrInvalidSource = errors.New("invalid generated source")
	// ErrDigestMismatch 表示取回的内容与 spec.source.generated 记的字节数或摘要不符：片被改动、换掉，
	// 或者拼起来的整体与整体摘要不符。agent 遇到它不应用（RFC 0002 §6.4）。
	ErrDigestMismatch = errors.New("generated content does not match its digest")
	// ErrMalformed 表示片的内容解不开：不是 gzip，或解压后不是对象数组。
	ErrMalformed = errors.New("malformed generated content")
)

// metadataStripped 是规范化时从 metadata 里去掉的字段：都由 apiserver 写，渲染器给的值没有意义，留着会让
// 同样的内容算出不同的摘要（例如把 typed 对象转成 unstructured 时带出的 creationTimestamp: null）。
var metadataStripped = []string{
	"creationTimestamp", "deletionGracePeriodSeconds", "deletionTimestamp", "generation",
	"managedFields", "resourceVersion", "selfLink", "uid",
}

// key 是对象在规范化数组里的排序键。
type key struct{ group, kind, namespace, name string }

func (k key) String() string {
	gk := k.kind
	if k.group != "" {
		gk += "." + k.group
	}
	if k.namespace != "" {
		return gk + " " + k.namespace + "/" + k.name
	}
	return gk + " " + k.name
}

func compareKeys(a, b key) int {
	if c := strings.Compare(a.group, b.group); c != 0 {
		return c
	}
	if c := strings.Compare(a.kind, b.kind); c != 0 {
		return c
	}
	if c := strings.Compare(a.namespace, b.namespace); c != 0 {
		return c
	}
	return strings.Compare(a.name, b.name)
}

// normalized 是规范化后的一个对象：排序键与它的 JSON 字节。
type normalized struct {
	key  key
	data []byte
}

// Canonicalize 返回 objs 的规范化字节：一个 JSON 数组，元素按（API 组, 种类, 命名空间, 名字）排序，每个
// 元素是对象去掉 status 与 metadataStripped 之后、map 键排序的 JSON（encoding/json 对 map 键排序）。
// 不改动 objs。
//
// 数字先经一次与 apimachinery 相同的 JSON 解码（整数保留为 int64、其余为 float64）再序列化，所以 hub 用
// typed 对象转出的内容与 agent 从 JSON 解出的内容得到同样的字节，Decode 才能在 agent 上重新规范化后核对
// 整体摘要。
//
// 拒绝：nil 对象；缺 apiVersion、kind 或 metadata.name 的对象；带 ownerReferences 的对象（属主的 UID 在
// 成员集群上不存在，Kubernetes 的垃圾回收会把对象删掉）；排序键相同的两个对象（同一对象的两个版本也算，
// 应用的结果会取决于顺序）。
func Canonicalize(objs []*unstructured.Unstructured) ([]byte, error) {
	items, err := normalize(objs)
	if err != nil {
		return nil, err
	}
	return join(items), nil
}

// normalize 逐个规范化对象并排序、查重。
func normalize(objs []*unstructured.Unstructured) ([]normalized, error) {
	items := make([]normalized, 0, len(objs))
	for i, o := range objs {
		if o == nil {
			return nil, fmt.Errorf("%w: object %d is nil", ErrInvalidObject, i)
		}
		n, err := normalizeObject(o.Object)
		if err != nil {
			return nil, fmt.Errorf("object %d: %w", i, err)
		}
		items = append(items, n)
	}
	slices.SortFunc(items, func(a, b normalized) int { return compareKeys(a.key, b.key) })
	for i := 1; i < len(items); i++ {
		if items[i].key == items[i-1].key {
			return nil, fmt.Errorf("%w: %s appears more than once", ErrInvalidObject, items[i].key)
		}
	}
	return items, nil
}

func normalizeObject(obj map[string]any) (normalized, error) {
	raw, err := json.Marshal(obj)
	if err != nil {
		return normalized{}, fmt.Errorf("%w: %w", ErrInvalidObject, err)
	}
	var m map[string]any
	if err := utiljson.Unmarshal(raw, &m); err != nil {
		return normalized{}, fmt.Errorf("%w: %w", ErrInvalidObject, err)
	}
	if m == nil {
		return normalized{}, fmt.Errorf("%w: object is null", ErrInvalidObject)
	}
	delete(m, "status")

	apiVersion, _ := m["apiVersion"].(string)
	kind, _ := m["kind"].(string)
	gv, err := schema.ParseGroupVersion(apiVersion)
	if err != nil || apiVersion == "" || kind == "" {
		return normalized{}, fmt.Errorf("%w: apiVersion %q and kind %q are required", ErrInvalidObject, apiVersion, kind)
	}
	meta, ok := m["metadata"].(map[string]any)
	if !ok {
		return normalized{}, fmt.Errorf("%w: %s has no metadata", ErrInvalidObject, kind)
	}
	for _, f := range metadataStripped {
		delete(meta, f)
	}
	name, _ := meta["name"].(string)
	if name == "" {
		return normalized{}, fmt.Errorf("%w: %s has no metadata.name", ErrInvalidObject, kind)
	}
	namespace, isString := meta["namespace"].(string)
	if _, present := meta["namespace"]; present && !isString {
		return normalized{}, fmt.Errorf("%w: %s %s has a non-string metadata.namespace", ErrInvalidObject, kind, name)
	}
	if refs, present := meta["ownerReferences"]; present && refs != nil {
		if list, ok := refs.([]any); !ok || len(list) > 0 {
			return normalized{}, fmt.Errorf("%w: %s %s has ownerReferences", ErrInvalidObject, kind, name)
		}
	}
	data, err := json.Marshal(m)
	if err != nil {
		return normalized{}, fmt.Errorf("%w: %w", ErrInvalidObject, err)
	}
	return normalized{key: key{group: gv.Group, kind: kind, namespace: namespace, name: name}, data: data}, nil
}

// join 把规范化后的对象写成一个 JSON 数组。
func join(items []normalized) []byte {
	n := 2
	for _, it := range items {
		n += len(it.data) + 1
	}
	b := make([]byte, 0, n)
	b = append(b, '[')
	for i, it := range items {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, it.data...)
	}
	return append(b, ']')
}

// Digest 返回 b 的摘要：sha256:<64 位十六进制>。
func Digest(b []byte) string {
	sum := sha256.Sum256(b)
	return digestPrefix + hex.EncodeToString(sum[:])
}

// ConfigMapName 返回承载摘要为 digest 的一片的 ConfigMap 名：bdc-<摘要的前 20 位十六进制>
// （与 BundleDeployment CRD 的校验规则一致）。digest 必须是 sha256:<64 位十六进制>。
func ConfigMapName(digest string) string {
	return deliveryv1alpha1.ContentConfigMapPrefix + strings.TrimPrefix(digest, digestPrefix)[:20]
}

// Part 是编码后的一片。
type Part struct {
	// Name 是承载这一片的 ConfigMap 名：bdc-<Digest 的前 20 位十六进制>。
	Name string
	// Digest 是这一片未压缩字节的摘要。
	Digest string
	// Data 是 gzip 压缩后的字节，即 ConfigMap 里 content.json.gz 的值。
	Data []byte
	// Size 是 len(Data)。
	Size int64
}

// Encoded 是一份编码后的生成内容。
type Encoded struct {
	// Digest 是整份内容规范化字节的摘要。
	Digest string
	// Parts 是各片，按顺序拼接即得全部对象。至少一片：没有对象时是一片空数组（system.registration）。
	Parts []Part
}

// Size 返回各片压缩后的字节数之和，即这份内容在 hub 的 etcd 里占的字节数，计入单集群的字节预算
// （RFC 0002 §5.5）。
func (e *Encoded) Size() int64 {
	var n int64
	for _, p := range e.Parts {
		n += p.Size
	}
	return n
}

// Source 返回写进 BundleDeployment spec.source.generated 的值。
func (e *Encoded) Source() deliveryv1alpha1.GeneratedSource {
	src := deliveryv1alpha1.GeneratedSource{Digest: e.Digest, Encoding: deliveryv1alpha1.EncodingGzipJSON}
	for _, p := range e.Parts {
		src.Parts = append(src.Parts, deliveryv1alpha1.GeneratedPart{ConfigMapName: p.Name, Digest: p.Digest, Size: p.Size})
	}
	return src
}

// Encode 规范化 objs 并切片压缩。
//
// 切片按对象边界贪心进行：每片尽量多放对象，只要压缩后不超过 MaxPartBytes。压缩用 gzip 的默认级别、
// 不写文件名与时间，所以同一个 Go 版本对同样的对象总得到同样的片与 ConfigMap 名。换了 Go 版本之后压缩
// 结果可能不同、切点可能移动；未压缩的片字节不变时片名不变，Writer 会沿用已有的 ConfigMap（见 writer.go）。
//
// 超过 MaxContentBytes、超过 MaxParts 片、或单个对象压缩后就超过 MaxPartBytes 时返回 ErrTooLarge。
func Encode(objs []*unstructured.Unstructured) (*Encoded, error) {
	items, err := normalize(objs)
	if err != nil {
		return nil, err
	}
	whole := join(items)
	if len(whole) > MaxContentBytes {
		return nil, fmt.Errorf("%w: %d bytes before compression, the limit is %d", ErrTooLarge, len(whole), MaxContentBytes)
	}
	enc := &Encoded{Digest: Digest(whole)}
	for start := 0; start < len(items) || len(enc.Parts) == 0; {
		if len(enc.Parts) == MaxParts {
			return nil, fmt.Errorf("%w: more than %d parts of %d KiB compressed", ErrTooLarge, MaxParts, MaxPartBytes>>10)
		}
		end, data, err := nextPart(items, start)
		if err != nil {
			return nil, err
		}
		raw := join(items[start:end])
		d := Digest(raw)
		enc.Parts = append(enc.Parts, Part{Name: ConfigMapName(d), Digest: d, Data: data, Size: int64(len(data))})
		start = end
	}
	return enc, nil
}

// nextPart 找出从 start 开始、压缩后放得进一片的最多对象，返回终点（不含）与压缩后的字节。
//
// 先试剩下的全部（常见情形：整份内容一片放得下，只压缩一次）；放不下时在 [1, 剩余个数) 里二分。压缩后的
// 体积随对象数单调不减（多放对象只会多出字节），所以二分找到的就是贪心的切点。
func nextPart(items []normalized, start int) (int, []byte, error) {
	rest := len(items) - start
	data, err := gzipBytes(join(items[start:]))
	if err != nil {
		return 0, nil, err
	}
	if len(data) <= MaxPartBytes {
		return len(items), data, nil
	}
	fits := func(n int) ([]byte, bool, error) {
		d, err := gzipBytes(join(items[start : start+n]))
		return d, err == nil && len(d) <= MaxPartBytes, err
	}
	best, ok, err := fits(1)
	if err != nil {
		return 0, nil, err
	}
	if !ok {
		return 0, nil, fmt.Errorf("%w: %s alone is %d bytes compressed, the limit is %d", ErrTooLarge, items[start].key, len(best), MaxPartBytes)
	}
	lo, hi := 1, rest // fits(lo) 成立，fits(hi) 不成立
	for hi-lo > 1 {
		mid := lo + (hi-lo)/2
		d, ok, err := fits(mid)
		if err != nil {
			return 0, nil, err
		}
		if ok {
			lo, best = mid, d
		} else {
			hi = mid
		}
	}
	return start + lo, best, nil
}

func gzipBytes(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.DefaultCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(b); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ValidateSource 检查 spec.source.generated 的写法：编码为 gzip+json；1 到 MaxParts 片；摘要的写法；每片的
// ConfigMap 名由它的摘要推出、字节数在 1 到 MaxPartBytes 之间。CRD 已经校验过同样的内容，这里再查一次，
// 是因为 agent 不能假定 hub 的 CRD 没被改过。
func ValidateSource(src deliveryv1alpha1.GeneratedSource) error {
	if src.Encoding != deliveryv1alpha1.EncodingGzipJSON {
		return fmt.Errorf("%w: encoding %q, want %q", ErrInvalidSource, src.Encoding, deliveryv1alpha1.EncodingGzipJSON)
	}
	if !digestPattern.MatchString(src.Digest) {
		return fmt.Errorf("%w: digest %q", ErrInvalidSource, src.Digest)
	}
	if len(src.Parts) == 0 || len(src.Parts) > MaxParts {
		return fmt.Errorf("%w: %d parts, want 1 to %d", ErrInvalidSource, len(src.Parts), MaxParts)
	}
	for i, p := range src.Parts {
		if !digestPattern.MatchString(p.Digest) {
			return fmt.Errorf("%w: part %d digest %q", ErrInvalidSource, i, p.Digest)
		}
		if p.ConfigMapName != ConfigMapName(p.Digest) {
			return fmt.Errorf("%w: part %d is in ConfigMap %q, want %q", ErrInvalidSource, i, p.ConfigMapName, ConfigMapName(p.Digest))
		}
		if p.Size < 1 || p.Size > MaxPartBytes {
			return fmt.Errorf("%w: part %d size %d, want 1 to %d", ErrInvalidSource, i, p.Size, MaxPartBytes)
		}
	}
	return nil
}

// Decode 按 src 取回、核对并解出对象（agent 一侧，RFC 0002 §6.4）。fetch 按 ConfigMap 名返回该片压缩后的
// 字节（PartData 从 ConfigMap 里取）。
//
// 核对的顺序：src 的写法（ValidateSource）；每片的字节数等于记下的 size；解压（整份内容解压后的总字节数
// 不超过 MaxContentBytes）；片摘要；每片是对象数组；全部对象重新规范化后的摘要等于整体摘要。任何一步
// 不过都返回错误，不返回部分结果。
func Decode(src deliveryv1alpha1.GeneratedSource, fetch func(configMapName string) ([]byte, error)) ([]*unstructured.Unstructured, error) {
	if err := ValidateSource(src); err != nil {
		return nil, err
	}
	var (
		objs   []*unstructured.Unstructured
		budget = MaxContentBytes
	)
	for i, p := range src.Parts {
		data, err := fetch(p.ConfigMapName)
		if err != nil {
			return nil, fmt.Errorf("fetch part %d (%s): %w", i, p.ConfigMapName, err)
		}
		if int64(len(data)) != p.Size {
			return nil, fmt.Errorf("%w: part %d (%s) is %d bytes, want %d", ErrDigestMismatch, i, p.ConfigMapName, len(data), p.Size)
		}
		raw, err := gunzip(data, budget)
		if err != nil {
			return nil, fmt.Errorf("part %d (%s): %w", i, p.ConfigMapName, err)
		}
		budget -= len(raw)
		if got := Digest(raw); got != p.Digest {
			return nil, fmt.Errorf("%w: part %d (%s) digest is %s, want %s", ErrDigestMismatch, i, p.ConfigMapName, got, p.Digest)
		}
		part, err := parseArray(raw)
		if err != nil {
			return nil, fmt.Errorf("part %d (%s): %w", i, p.ConfigMapName, err)
		}
		objs = append(objs, part...)
	}
	canonical, err := Canonicalize(objs)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	if got := Digest(canonical); got != src.Digest {
		return nil, fmt.Errorf("%w: the content digest is %s, want %s", ErrDigestMismatch, got, src.Digest)
	}
	return objs, nil
}

// gunzip 解压 data，解压后超过 limit 字节即失败。
func gunzip(data []byte, limit int) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	raw, err := io.ReadAll(io.LimitReader(zr, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	if len(raw) > limit {
		return nil, fmt.Errorf("%w: more than %d bytes after decompression", ErrTooLarge, MaxContentBytes)
	}
	return raw, nil
}

// parseArray 把一片解成对象。片必须是一个 JSON 数组，元素都是 JSON 对象。
func parseArray(raw []byte) ([]*unstructured.Unstructured, error) {
	var items []any
	if err := utiljson.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	if items == nil {
		return nil, fmt.Errorf("%w: not a JSON array", ErrMalformed)
	}
	out := make([]*unstructured.Unstructured, 0, len(items))
	for i, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w: element %d is not an object", ErrMalformed, i)
		}
		out = append(out, &unstructured.Unstructured{Object: m})
	}
	return out, nil
}

// PartData 从承载一片的 ConfigMap 里取出压缩后的字节。ConfigMap 必须是不可变的（RFC 0002 §6.4），并且
// binaryData 里只有 content.json.gz 一个键、data 为空。
func PartData(cm *corev1.ConfigMap) ([]byte, error) {
	if cm.Immutable == nil || !*cm.Immutable {
		return nil, fmt.Errorf("%w: ConfigMap %s/%s is not immutable", ErrMalformed, cm.Namespace, cm.Name)
	}
	data, ok := cm.BinaryData[deliveryv1alpha1.ContentKey]
	if !ok || len(cm.BinaryData) != 1 || len(cm.Data) != 0 {
		return nil, fmt.Errorf("%w: ConfigMap %s/%s must hold exactly binaryData[%q]", ErrMalformed, cm.Namespace, cm.Name, deliveryv1alpha1.ContentKey)
	}
	return data, nil
}

// VerifyPart 检查压缩后的 data 解压后摘要等于 digest。Writer 沿用已有的 ConfigMap 前用它核对。
func VerifyPart(data []byte, digest string) error {
	raw, err := gunzip(data, MaxContentBytes)
	if err != nil {
		return err
	}
	if got := Digest(raw); got != digest {
		return fmt.Errorf("%w: digest is %s, want %s", ErrDigestMismatch, got, digest)
	}
	return nil
}
