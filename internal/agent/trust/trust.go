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

// Package trust 是 agent 一侧的本地信任根：成员集群 matr-system 里的 Secret matr-trust（RFC 0002 §7.3；
// RFC 0003 §4.4 候选 L，决定 H-2）。Component chart 在应用前按其中的签名者验签，成员集群一律要求有效
// 签名（决定 X3-D4）。
//
// 这个 Secret 在安装 agent 时写入，之后只由成员集群管理员用 matrctl 直接对该集群更新，不经拉取连接下发，
// hub 不可用时同样能改（RFC 0003 §4.4 判定标准第 3 条）。完整档下 matr-applier-system 是 cluster-admin、
// 改得了它，所以本地验签在完整档下防的是仓库与传输被篡改、hub 的代码缺陷，不防 hub 失守（RFC 0002 §7.3
// 末段）。
//
// Secret 里只有一项 trust.json：
//
//	{"version": 1,
//	 "rootFingerprints": ["sha256:<hex>"],
//	 "signers": [{"id": "matrspace-release-2026", "kind": "publicKey", "pem": "-----BEGIN PUBLIC KEY-----…",
//	              "fingerprint": "sha256:<SPKI 的 SHA-256>", "names": ["*"]}]}
//
// signers 是验签用的钥匙，names 是它可以签的 Bundle 名（精确值或带 * ? 的通配）。rootFingerprints 只记下
// matrctl 推导这些签名者时用的是哪几把项目根（从根签的发布清单里取 signers.artifacts），v0.3.0 的验签
// 不用它。钥匙不带有效期，验签结果因此与成员集群的时钟无关（RFC 0003 §4.5“只核对密码学上有效，不读
// 本地时钟”）。
//
// 解析是严格的：未知字段、多余内容、格式不对的指纹都拒绝。这个文件决定 agent 信任谁，写错了宁可让
// 全部组件报 SignatureInvalid、由管理员改正，也不按猜测的意思去用（实现规格 components §9.1）。
//
// kind 与 names 两项都是必填，缺了按格式不对处理，不取默认值：默认 names 为 ["*"] 会让漏写 names 的
// 签名者悄悄签得了所有 Bundle。写这个文件的各处因此都要写全：
//   - matrctl 与 agent 的安装渲染经 NewSigner 与 File.Marshal 写，不手拼 JSON；
//   - agent chart 的 values 里 trust.signers 每项只有 {id, pem, fingerprint}（实现规格 components §9.1），
//     trust-secret.yaml 渲染 trust.json 时必须给每个签名者补上 "kind": "publicKey" 与 "names": ["*"]
//     （values 以后加了 names 就照抄）。按 toJson 渲染出的样子见本包测试的 TestParseChartTemplateShape。
package trust

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	k8sjson "sigs.k8s.io/json"

	"matrspace.com/matrspace/internal/supplychain/sigverify"
	releasetrust "matrspace.com/matrspace/internal/supplychain/trust"
)

const (
	// SecretName 是成员集群 matr-system 里的信任根 Secret（集成计划 §12.2.3）。
	SecretName = "matr-trust"
	// SecretKey 是 Secret 里唯一的一项。
	SecretKey = "trust.json"

	// FileVersion 是 trust.json 的格式版本。
	FileVersion = 1
	// KindPublicKey 是 v0.3.0 唯一的签名者类型：一把 ECDSA P-256 公钥。CA 型签名者随阶段二的扩展签名
	// 再加（RFC 0003 §4.2）。
	KindPublicKey = "publicKey"

	// MaxSigners 是签名者的上限（实现规格 components §7.1；ClusterReport 的 trustSigners 也是 8 项）。
	MaxSigners = 8
	// MaxRootFingerprints 是 rootFingerprints 的上限：项目根同时有效的不过两三把（根轮换期间）。
	MaxRootFingerprints = 8
	// MaxNames 是一个签名者 names 的上限。
	MaxNames = 16
)

var (
	// ErrNotConfigured 表示没有 matr-trust：本集群没有受信的签名者，所有 Component 都验不过。
	ErrNotConfigured = errors.New("trust: matr-trust is not configured")
	// ErrInvalid 表示 matr-trust 的内容不合规则（实现规格 components §9.1 的 "trust file invalid"）。
	ErrInvalid = errors.New("trust: trust file invalid")
	// ErrNoSigner 表示没有一个签名者的 names 覆盖这个 Bundle。
	ErrNoSigner = errors.New("trust: no trusted signer covers this bundle")
)

var (
	// signerIDRE 与发布签名钥匙的标识（internal/supplychain/sign 的 GenerateKey）同一写法，
	// 如 matrspace-release-2026。
	signerIDRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// fingerprintRE 是 sha256:<SPKI DER 的 SHA-256 十六进制>（internal/supplychain/trust.Fingerprint）。
	fingerprintRE = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	// nameRE 是 names 里一项的写法：Bundle 名（DNS 标签）里的字符加 * 与 ?。path.Match 另外支持的
	// [...] 与反斜杠转义不开放：通配只为“全部”与“某个前缀”这类写法，规则越少越不容易写出意料之外的匹配。
	nameRE = regexp.MustCompile(`^[a-z0-9*?-]{1,63}$`)
	// bundleRE 是 Bundle 名：DNS 标签（RFC 0002 §6.2；Bundle 的 CEL 另限 50 字符）。
	bundleRE = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
)

// File 是 trust.json 的内容。
type File struct {
	Version int `json:"version"`
	// RootFingerprints 记下推导签名者时用的项目根，v0.3.0 的验签不用它。
	RootFingerprints []string `json:"rootFingerprints,omitempty"`
	Signers          []Signer `json:"signers"`
}

// Signer 是一个受信的签名者。
type Signer struct {
	// ID 是钥匙标识，只用于报告与错误信息。
	ID string `json:"id"`
	// Kind 只能是 KindPublicKey。
	Kind string `json:"kind"`
	// PEM 是一个 PUBLIC KEY 块，ECDSA P-256。
	PEM string `json:"pem"`
	// Fingerprint 是公钥的 sha256:<SPKI 的 SHA-256>，必须与 PEM 算出的一致。Helm 模板算不出 SPKI 的摘要，
	// agent chart 里这一项由 matrctl 算好写进 values，agent 在这里核对，写错的整个文件不用（实现规格
	// components §9.1）。
	Fingerprint string `json:"fingerprint"`
	// Names 是它可以签的 Bundle 名：精确值，或带 *（任意个字符）与 ?（一个字符）的通配，整串匹配。
	Names []string `json:"names"`
}

// Parse 解析并校验 trust.json。错误一律包着 ErrInvalid。
//
// 按 apiserver 的严格解码（sigs.k8s.io/json）：字段名区分大小写，未知字段与重复字段都拒绝，JSON 值之后
// 不许再有内容。标准库的解码对重复字段取最后一个、字段名不分大小写，同一份文件读的人看到的与 agent
// 用的可能不是同一组签名者。
func Parse(b []byte) (*File, error) {
	var f File
	strict, err := k8sjson.UnmarshalStrict(b, &f)
	if err != nil {
		return nil, fmt.Errorf("%w: decode %s: %w", ErrInvalid, SecretKey, err)
	}
	if len(strict) > 0 {
		return nil, fmt.Errorf("%w: decode %s: %w", ErrInvalid, SecretKey, errors.Join(strict...))
	}
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return &f, nil
}

// FromSecret 从 matr-trust 的 Secret 读出并校验 trust.json。
func FromSecret(s *corev1.Secret) (*File, error) {
	for _, k := range slices.Sorted(maps.Keys(s.Data)) {
		if k != SecretKey {
			return nil, fmt.Errorf("%w: secret %s/%s has unexpected key %q (only %q)", ErrInvalid, s.Namespace, s.Name, k, SecretKey)
		}
	}
	b, ok := s.Data[SecretKey]
	if !ok {
		return nil, fmt.Errorf("%w: secret %s/%s has no %q", ErrInvalid, s.Namespace, s.Name, SecretKey)
	}
	return Parse(b)
}

// Load 读取命名空间 ns 里的 matr-trust。Secret 不存在时返回 ErrNotConfigured；内容不对时返回包着
// ErrInvalid 的错误；读不到（apiserver 不可用等）时返回原错误，调用方应当重试，而不是当作没有信任根。
func Load(ctx context.Context, c client.Reader, ns string) (*File, error) {
	var s corev1.Secret
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: SecretName}, &s); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("%w: secret %s/%s not found", ErrNotConfigured, ns, SecretName)
		}
		return nil, fmt.Errorf("trust: read secret %s/%s: %w", ns, SecretName, err)
	}
	return FromSecret(&s)
}

// Validate 校验文件：版本为 1；1–8 个签名者，标识与指纹都不重复；每个签名者是一把 ECDSA P-256 公钥，
// 指纹与公钥一致，names 合乎写法；rootFingerprints 的写法。错误一律包着 ErrInvalid。
func (f *File) Validate() error {
	if f == nil {
		return fmt.Errorf("%w: empty trust file", ErrInvalid)
	}
	if f.Version != FileVersion {
		return fmt.Errorf("%w: version %d is not supported (want %d)", ErrInvalid, f.Version, FileVersion)
	}
	if len(f.RootFingerprints) > MaxRootFingerprints {
		return fmt.Errorf("%w: %d root fingerprints, at most %d", ErrInvalid, len(f.RootFingerprints), MaxRootFingerprints)
	}
	for i, fp := range f.RootFingerprints {
		if !fingerprintRE.MatchString(fp) {
			return fmt.Errorf("%w: rootFingerprints[%d] %q is not sha256:<64 hex>", ErrInvalid, i, fp)
		}
		if slices.Contains(f.RootFingerprints[:i], fp) {
			return fmt.Errorf("%w: rootFingerprints[%d] %s is listed twice", ErrInvalid, i, fp)
		}
	}
	// 没有签名者的文件验不过任何东西，只可能是写错了：要停用组件应在 hub 上停用，不靠清空信任根。
	if len(f.Signers) == 0 {
		return fmt.Errorf("%w: no signers", ErrInvalid)
	}
	if len(f.Signers) > MaxSigners {
		return fmt.Errorf("%w: %d signers, at most %d", ErrInvalid, len(f.Signers), MaxSigners)
	}
	ids := map[string]bool{}
	fps := map[string]string{}
	for i := range f.Signers {
		s := &f.Signers[i]
		if _, err := s.publicKey(); err != nil {
			return fmt.Errorf("%w: signers[%d]: %w", ErrInvalid, i, err)
		}
		if ids[s.ID] {
			return fmt.Errorf("%w: signer id %q is listed twice", ErrInvalid, s.ID)
		}
		ids[s.ID] = true
		// 同一把钥匙写成两个签名者时，两组 names 合起来才是它实际能签的范围，读的人容易看漏。
		if other, dup := fps[s.Fingerprint]; dup {
			return fmt.Errorf("%w: signers %q and %q are the same key", ErrInvalid, other, s.ID)
		}
		fps[s.Fingerprint] = s.ID
	}
	return nil
}

// publicKey 校验一个签名者并返回它的公钥。
func (s *Signer) publicKey() (crypto.PublicKey, error) {
	if !signerIDRE.MatchString(s.ID) {
		return nil, fmt.Errorf("id %q must be a lowercase DNS label", s.ID)
	}
	if s.Kind != KindPublicKey {
		return nil, fmt.Errorf("signer %s: kind %q is not supported (only %q)", s.ID, s.Kind, KindPublicKey)
	}
	pub, err := parsePublicKeyPEM([]byte(s.PEM))
	if err != nil {
		return nil, fmt.Errorf("signer %s: %w", s.ID, err)
	}
	if !fingerprintRE.MatchString(s.Fingerprint) {
		return nil, fmt.Errorf("signer %s: fingerprint %q is not sha256:<64 hex>", s.ID, s.Fingerprint)
	}
	fp, err := releasetrust.Fingerprint(pub)
	if err != nil {
		return nil, fmt.Errorf("signer %s: %w", s.ID, err)
	}
	if fp != s.Fingerprint {
		return nil, fmt.Errorf("signer %s: fingerprint %s does not match its key (%s)", s.ID, s.Fingerprint, fp)
	}
	if len(s.Names) == 0 {
		return nil, fmt.Errorf("signer %s: names is empty (use [\"*\"] for every bundle)", s.ID)
	}
	if len(s.Names) > MaxNames {
		return nil, fmt.Errorf("signer %s: %d names, at most %d", s.ID, len(s.Names), MaxNames)
	}
	for i, n := range s.Names {
		if !nameRE.MatchString(n) {
			return nil, fmt.Errorf("signer %s: names[%d] %q may contain only a-z, 0-9, '-', '*' and '?'", s.ID, i, n)
		}
		if slices.Contains(s.Names[:i], n) {
			return nil, fmt.Errorf("signer %s: names[%d] %q is listed twice", s.ID, i, n)
		}
	}
	return pub, nil
}

// parsePublicKeyPEM 解析恰好一个 PUBLIC KEY 块，只接受 ECDSA P-256：签名一方（internal/supplychain/sign）
// 只产出这一种，cosign 与 openssl 的互通也只按这一种验证过（决定 SC-1）。多一个 PEM 块就拒绝，与内置
// 根公钥的解析（internal/supplychain/trust.ParsePublicKeyPEM）同一规则：两把钥匙放在一项里，读的人与
// 指纹都只对得上第一把。
func parsePublicKeyPEM(b []byte) (crypto.PublicKey, error) {
	blk, rest := pem.Decode(b)
	if blk == nil || blk.Type != "PUBLIC KEY" {
		return nil, errors.New("pem is not a PUBLIC KEY block")
	}
	if extra, _ := pem.Decode(rest); extra != nil {
		return nil, errors.New("pem has more than one block")
	}
	if len(blk.Headers) != 0 {
		return nil, errors.New("pem block has headers")
	}
	pub, err := x509.ParsePKIXPublicKey(blk.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse public key: %w", err)
	}
	ec, ok := pub.(*ecdsa.PublicKey)
	if !ok || ec.Curve != elliptic.P256() {
		return nil, fmt.Errorf("key must be ECDSA P-256, got %s", keyType(pub))
	}
	return pub, nil
}

func keyType(pub crypto.PublicKey) string {
	if ec, ok := pub.(*ecdsa.PublicKey); ok {
		return "ECDSA " + ec.Curve.Params().Name
	}
	return strings.TrimPrefix(fmt.Sprintf("%T", pub), "*")
}

// Matches 表示签名者的 names 覆盖 Bundle 名 bundle（整串匹配）。
func (s *Signer) Matches(bundle string) bool {
	for _, n := range s.Names {
		// 写法已由 nameRE 限定，path.Match 不会报 ErrBadPattern；万一报了按不匹配处理。
		if ok, err := path.Match(n, bundle); err == nil && ok {
			return true
		}
	}
	return false
}

// Material 返回 names 覆盖 bundle 的签名者组成的验签材料：公钥不限有效期（钥匙不带有效期，见包说明）。
// 文件先整体校验，不合规则的文件不给出任何材料；没有签名者覆盖 bundle 时返回 ErrNoSigner。
func (f *File) Material(bundle string) (sigverify.Material, error) {
	if err := f.Validate(); err != nil {
		return sigverify.Material{}, err
	}
	if !bundleRE.MatchString(bundle) {
		return sigverify.Material{}, fmt.Errorf("trust: %q is not a bundle name", bundle)
	}
	var m sigverify.Material
	for i := range f.Signers {
		s := &f.Signers[i]
		if !s.Matches(bundle) {
			continue
		}
		pub, err := s.publicKey()
		if err != nil {
			return sigverify.Material{}, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		m.Keys = append(m.Keys, sigverify.Key{ID: s.ID, PublicKey: pub})
	}
	if len(m.Keys) == 0 {
		return sigverify.Material{}, fmt.Errorf("%w: %s (signers: %s)", ErrNoSigner, bundle, strings.Join(f.signerIDs(), ", "))
	}
	return m, nil
}

func (f *File) signerIDs() []string {
	var out []string
	for _, s := range f.Signers {
		out = append(out, s.ID)
	}
	return out
}

// Fingerprints 返回各签名者的指纹，排好序，供 ClusterReport.status.agent.trustSigners 上报（实现规格
// components §4.3）。
func (f *File) Fingerprints() []string {
	var out []string
	for _, s := range f.Signers {
		out = append(out, s.Fingerprint)
	}
	slices.Sort(out)
	return out
}

// Marshal 校验后编码成写进 Secret 的 trust.json。matrctl 与 agent 的安装渲染都经它写，格式只在本包定义。
func (f *File) Marshal() ([]byte, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// NewSigner 由一把公钥（PEM）构造签名者，算好指纹。names 为空时取 ["*"]。
func NewSigner(id string, pemBytes []byte, names ...string) (Signer, error) {
	if len(names) == 0 {
		names = []string{"*"}
	}
	pub, err := parsePublicKeyPEM(pemBytes)
	if err != nil {
		return Signer{}, fmt.Errorf("trust: signer %s: %w", id, err)
	}
	fp, err := releasetrust.Fingerprint(pub)
	if err != nil {
		return Signer{}, err
	}
	s := Signer{ID: id, Kind: KindPublicKey, PEM: string(pemBytes), Fingerprint: fp, Names: append([]string(nil), names...)}
	if _, err := s.publicKey(); err != nil {
		return Signer{}, fmt.Errorf("trust: %w", err)
	}
	return s, nil
}
