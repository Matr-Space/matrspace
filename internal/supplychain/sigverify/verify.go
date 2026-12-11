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

// Package sigverify 是平台唯一的验签代码（RFC 0002 §7.3、RFC 0003 §4.4：matrctl、matr-hostagent，以及
// 后来的扩展控制器与 matr-installer 都用它）。离线进行：只用调用方给的公钥或私有 CA，不连透明日志、
// 时间戳服务与 TUF（决定 SC-1）。
//
// OCI 制品的签名是 cosign v3 形状的 referrer：artifactType 为 sigstore bundle v0.3，一层 bundle，内容是
// DSSE 信封包着的 in-toto 声明，subject 为制品 digest，谓词 https://sigstore.dev/cosign/sign/v1。
// 校验分两步：sigstore-go 核对签名与 subject digest；之后由本包核对 sigstore-go 不管的几条：
//   - 谓词必须是 cosign/sign/v1：同一把钥匙签的 attestation 也以制品为 subject，sigstore-go 照样验过；
//   - bundle 只认 v0.3，验证材料是证书链的一律拒绝（决定 H-6）。sigstore-go 只对 v0.3 拒绝证书链，
//     bundle 的 mediaType 又不在签名覆盖之内，所以由我们自己按材料类型拒绝，不靠版本号；
//   - 证书签的：签名证书的主体要在 identities 里（SAN 只比电子邮件与 URI），扩展密钥用途要明确含 codeSigning；
//   - 只给了公钥（发布验签）时，证书签的 bundle 一律不认。
//
// 这些规则与 12 个离线验签用例出自验证 10（docs/validations/10-oci-signing.md §5.3、§5.6、§5.7）。
package sigverify

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	protobundle "github.com/sigstore/protobuf-specs/gen/pb-go/bundle/v1"
	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/verify"
	"github.com/sigstore/sigstore/pkg/signature"
	"google.golang.org/protobuf/encoding/protojson"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/errdef"

	"matrspace.com/matrspace/internal/supplychain/oci"
)

// 失败原因，名字与 RFC 0002 §7.3、RFC 0003 §6 的条件原因相同。
const (
	ReasonSignatureUnavailable = "SignatureUnavailable"
	ReasonSignatureInvalid     = "SignatureInvalid"
)

var (
	// ErrSignatureUnavailable 表示找不到签名：经 Referrers API、回退标签与 layout 前驱都没有 bundle referrer。
	ErrSignatureUnavailable = errors.New("sigverify: no signature found (" + ReasonSignatureUnavailable + ")")
	// ErrSignatureInvalid 表示找到了签名，但没有一个通过校验。
	ErrSignatureInvalid = errors.New("sigverify: no valid signature (" + ReasonSignatureInvalid + ")")
)

// Reason 返回错误对应的条件原因；不是这两类时为空（例如网络错误，应当重试而不是当作没有签名）。
func Reason(err error) string {
	switch {
	case errors.Is(err, ErrSignatureInvalid):
		return ReasonSignatureInvalid
	case errors.Is(err, ErrSignatureUnavailable):
		return ReasonSignatureUnavailable
	}
	return ""
}

// MaxBundleBytes 是一个签名 bundle 的上限（实现规格 supplychain §3.5）。
const MaxBundleBytes = 1 << 20

// TimePolicy 选择 sigstore-go 用什么时间核对公钥的有效期窗口。证书签的 bundle 不受它影响，一律按当前
// 时间核对证书链（见 NoObserverTimestamps）。
type TimePolicy int

const (
	// CurrentTime 用当前时间（WithCurrentTime）：hub、matrctl 与 matr-hostagent 的默认（RFC 0003 §4.2）。
	CurrentTime TimePolicy = iota
	// NoObserverTimestamps 是 agent 首次应用扩展时的验签（RFC 0003 §4.5）：公钥型签名者用
	// WithNoObserverTimestamps，有效期窗口不检查，只核对密码学上有效；CA 型签名者在 sigstore-go 里只能用
	// WithCurrentTime（前者要求观察时间戳，私有 CA 的 bundle 没有），所以证书仍按本机时间核对，签名证书
	// 过期后首次应用会失败。同一份材料里两种签名者并存时各按各的。
	NoObserverTimestamps
)

// Options 是验签选项。
type Options struct {
	Time TimePolicy
}

// BundleResult 是一个签名 bundle 的校验结果。
type BundleResult struct {
	// Referrer 是签名 referrer manifest 的 digest；VerifyBlob 时为空。
	Referrer digest.Digest `json:"referrer,omitempty"`
	// Material 是 bundle 的验证材料类型：publicKey、certificate 或 x509CertificateChain。
	Material string `json:"material,omitempty"`
	// Key 是验过它的钥匙标识（公钥型）。
	Key string `json:"key,omitempty"`
	// CertificateSubject、SAN、EKU 描述签名证书（证书型）。
	CertificateSubject string `json:"certificateSubject,omitempty"`
	SAN                string `json:"san,omitempty"`
	EKU                string `json:"eku,omitempty"`
	// PredicateType 是 in-toto 声明的谓词类型。
	PredicateType string `json:"predicateType,omitempty"`
	Verified      bool   `json:"verified"`
	Error         string `json:"error,omitempty"`
}

// Result 是一个制品的验签结果。
type Result struct {
	Subject digest.Digest `json:"subject"`
	// Source 是签名是从哪几条路找到的（oci.ReferrersReport.Source）。
	Source   string         `json:"signatureSource"`
	Bundles  []BundleResult `json:"bundles"`
	Verified bool           `json:"verified"`
}

// failure 是一次失败的分类：签名确实不对（invalid）、内容取不到（missing），或传输错误。
type failure struct {
	kind failKind
	err  error
}

type failKind int

const (
	failInvalid failKind = iota
	failMissing
	failTransport
)

func (f *failure) Error() string { return f.err.Error() }
func (f *failure) Unwrap() error { return f.err }

func invalid(format string, a ...any) *failure {
	return &failure{kind: failInvalid, err: fmt.Errorf(format, a...)}
}

// fetchFailure 给取内容的错误分类：不存在算缺失；内容与描述符的 digest 或大小对不上算签名无效
// （内容被改过）；其余（连接、认证、5xx）算传输错误，应当重试而不是当作没有签名。读到的内容比描述符短
// 要看来源：远端仓库可能只是连接中途断了，算传输错误；本地 layout（离线包）里重试也不会变好，是文件被
// 截断或改过，算签名无效（matrctl mirror verify 的退出码 1 而不是“环境”的 4，实现规格 supplychain §11.1）。
func fetchFailure(what string, err error, local bool) *failure {
	k := failTransport
	switch {
	case errors.Is(err, errdef.ErrNotFound):
		k = failMissing
	case errors.Is(err, content.ErrMismatchedDigest), errors.Is(err, content.ErrTrailingData),
		errors.Is(err, content.ErrInvalidDescriptorSize):
		k = failInvalid
	case local && errors.Is(err, io.ErrUnexpectedEOF):
		k = failInvalid
	}
	return &failure{kind: k, err: fmt.Errorf("fetch %s: %w", what, err)}
}

// Verifier 是按一份信任材料构造好的验签器，可以重复使用、并发使用。
type Verifier struct {
	keys       []keyVerifier
	ca         *verify.Verifier
	identities []compiledIdentity
}

type keyVerifier struct {
	id string
	v  *verify.Verifier
}

// caMaterial 只提供私有 CA（sigstore-go 把它当作 Fulcio CA 用）。
type caMaterial struct {
	root.BaseTrustedMaterial
	cas []root.CertificateAuthority
}

func (c *caMaterial) FulcioCertificateAuthorities() []root.CertificateAuthority { return c.cas }

// NewVerifier 按信任材料构造验签器。每把公钥一份 sigstore-go 材料、逐把尝试，任一把通过即可：钥匙集合
// 才是信任依据，bundle 里的钥匙提示不参与选择（验证 10 的做法）。时间选项只作用于公钥，CA 一律按当前时间。
func NewVerifier(m Material, o Options) (*Verifier, error) {
	ids, err := m.validate()
	if err != nil {
		return nil, err
	}
	// 谓词由我们从声明摘要里读，不必让 sigstore-go 把整个谓词解析成对象。
	keyOpts := []verify.VerifierOption{verify.WithoutStatementPredicate()}
	caOpts := []verify.VerifierOption{verify.WithoutStatementPredicate(), verify.WithCurrentTime()}
	switch o.Time {
	case CurrentTime:
		keyOpts = append(keyOpts, verify.WithCurrentTime())
	case NoObserverTimestamps:
		keyOpts = append(keyOpts, verify.WithNoObserverTimestamps())
	default:
		return nil, fmt.Errorf("sigverify: unknown time policy %d", o.Time)
	}

	v := &Verifier{identities: ids}
	for _, k := range m.Keys {
		sv, err := signature.LoadDefaultVerifier(k.PublicKey)
		if err != nil {
			return nil, fmt.Errorf("sigverify: key %s: %w", k.ID, err)
		}
		ek := root.NewExpiringKey(sv, k.NotBefore, k.NotAfter)
		mat := root.NewTrustedPublicKeyMaterial(func(string) (root.TimeConstrainedVerifier, error) { return ek, nil })
		kv, err := verify.NewVerifier(mat, keyOpts...)
		if err != nil {
			return nil, fmt.Errorf("sigverify: %w", err)
		}
		v.keys = append(v.keys, keyVerifier{id: k.ID, v: kv})
	}
	if len(m.CertificateAuthorities) > 0 {
		cm := &caMaterial{}
		for _, ca := range m.CertificateAuthorities {
			cm.cas = append(cm.cas, &root.FulcioCertificateAuthority{Root: ca.Root, Intermediates: ca.Intermediates})
		}
		cv, err := verify.NewVerifier(cm, caOpts...)
		if err != nil {
			return nil, fmt.Errorf("sigverify: %w", err)
		}
		v.ca = cv
	}
	return v, nil
}

// VerifyBundle 用 m 校验 f 里的一个签名 referrer 是否是 subject 的有效签名。
func VerifyBundle(ctx context.Context, f content.Fetcher, subject, referrer ocispec.Descriptor, m Material, o Options) (BundleResult, error) {
	v, err := NewVerifier(m, o)
	if err != nil {
		return BundleResult{Referrer: referrer.Digest}, err
	}
	return v.VerifyBundle(ctx, f, subject, referrer)
}

// VerifySubject 用 m 校验端点 ep 的仓库 repo 里的制品 subject：发现它的全部签名，至少一个有效即通过。
func VerifySubject(ctx context.Context, ep oci.Endpoint, repo string, subject ocispec.Descriptor, m Material, o Options) (Result, error) {
	v, err := NewVerifier(m, o)
	if err != nil {
		return Result{Subject: subject.Digest}, err
	}
	return v.VerifySubject(ctx, ep, repo, subject)
}

// VerifyBlob 用 m 校验一段内容（如 SHA256SUMS）的 sigstore bundle（messageSignature 形状），按当前时间。
func VerifyBlob(bundleJSON, data []byte, m Material) (BundleResult, error) {
	v, err := NewVerifier(m, Options{})
	if err != nil {
		return BundleResult{}, err
	}
	return v.VerifyBlob(bundleJSON, data)
}

// VerifyBundle 校验 f 里的签名 referrer 是否是 subject 的有效签名。失败时错误包着 ErrSignatureInvalid
// （签名不对、形状不对）或 ErrSignatureUnavailable（内容取不到），传输错误原样返回。
func (v *Verifier) VerifyBundle(ctx context.Context, f content.Fetcher, subject, referrer ocispec.Descriptor) (BundleResult, error) {
	br := BundleResult{Referrer: referrer.Digest}
	if fl := v.verifyReferrer(ctx, f, subject, referrer, &br); fl != nil {
		br.Error = fl.Error()
		return br, wrapFailure(subject.Digest, fl)
	}
	return br, nil
}

func wrapFailure(subject digest.Digest, fl *failure) error {
	switch fl.kind {
	case failInvalid:
		return fmt.Errorf("%w for %s: %w", ErrSignatureInvalid, subject, fl)
	case failMissing:
		return fmt.Errorf("%w for %s: %w", ErrSignatureUnavailable, subject, fl)
	}
	return fmt.Errorf("sigverify: %s: %w", subject, fl)
}

func (v *Verifier) verifyReferrer(ctx context.Context, f content.Fetcher, subject, referrer ocispec.Descriptor, br *BundleResult) *failure {
	if subject.Digest.Algorithm() != digest.SHA256 {
		return invalid("subject digest %s is not sha256", subject.Digest)
	}
	if referrer.MediaType != ocispec.MediaTypeImageManifest {
		return invalid("referrer media type %q is not an image manifest", referrer.MediaType)
	}
	if referrer.Size < 0 || referrer.Size > oci.MaxMetadataBytes {
		return invalid("referrer manifest is %d bytes, over the %d-byte limit", referrer.Size, oci.MaxMetadataBytes)
	}
	local := oci.IsLocal(f)
	mb, err := content.FetchAll(ctx, f, referrer)
	if err != nil {
		return fetchFailure("referrer", err, local)
	}
	var m ocispec.Manifest
	if err := json.Unmarshal(mb, &m); err != nil {
		return invalid("decode referrer manifest: %w", err)
	}
	// referrer 的形状（实现规格 supplychain §3.5）：bundle 类型、subject 就是这个制品、恰好一层且不超过上限。
	if m.ArtifactType != oci.ArtifactTypeSigstoreBundle {
		return invalid("referrer artifactType %q is not %s", m.ArtifactType, oci.ArtifactTypeSigstoreBundle)
	}
	if m.Subject == nil || m.Subject.Digest != subject.Digest {
		return invalid("referrer subject does not match %s", subject.Digest)
	}
	if len(m.Layers) != 1 {
		return invalid("referrer has %d layers, want 1", len(m.Layers))
	}
	l := m.Layers[0]
	if l.MediaType != oci.ArtifactTypeSigstoreBundle {
		return invalid("bundle layer media type %q is not %s", l.MediaType, oci.ArtifactTypeSigstoreBundle)
	}
	if l.Size < 0 || l.Size > MaxBundleBytes {
		return invalid("bundle is %d bytes, over the %d-byte limit", l.Size, MaxBundleBytes)
	}
	bb, err := content.FetchAll(ctx, f, l)
	if err != nil {
		return fetchFailure("bundle", err, local)
	}
	dg, err := hex.DecodeString(subject.Digest.Encoded())
	if err != nil {
		return invalid("subject digest: %w", err)
	}
	return v.verifyBundleJSON(bb, func() verify.ArtifactPolicyOption { return verify.WithArtifactDigest("sha256", dg) }, true, br)
}

// VerifyBlob 校验一段内容的 messageSignature 形状的 bundle。
func (v *Verifier) VerifyBlob(bundleJSON, data []byte) (BundleResult, error) {
	var br BundleResult
	if len(bundleJSON) > MaxBundleBytes {
		fl := invalid("bundle is %d bytes, over the %d-byte limit", len(bundleJSON), MaxBundleBytes)
		br.Error = fl.Error()
		return br, fmt.Errorf("%w: %w", ErrSignatureInvalid, fl)
	}
	if fl := v.verifyBundleJSON(bundleJSON, func() verify.ArtifactPolicyOption { return verify.WithArtifact(bytes.NewReader(data)) }, false, &br); fl != nil {
		br.Error = fl.Error()
		return br, fmt.Errorf("%w: %w", ErrSignatureInvalid, fl)
	}
	return br, nil
}

// verifyBundleJSON 解析并校验一个 bundle。artifact 每次尝试都要新的（WithArtifact 会读完 reader）。
// dsse 为真时要求 DSSE 信封里的 cosign/sign/v1 声明（OCI 制品），为假时要求 messageSignature（文件）。
func (v *Verifier) verifyBundleJSON(bb []byte, artifact func() verify.ArtifactPolicyOption, dsse bool, br *BundleResult) *failure {
	pb := new(protobundle.Bundle)
	if err := protojson.Unmarshal(bb, pb); err != nil {
		return invalid("parse bundle: %w", err)
	}
	switch pb.GetVerificationMaterial().GetContent().(type) {
	case *protobundle.VerificationMaterial_PublicKey:
		br.Material = "publicKey"
	case *protobundle.VerificationMaterial_Certificate:
		br.Material = "certificate"
	case *protobundle.VerificationMaterial_X509CertificateChain:
		br.Material = "x509CertificateChain"
		// 信任只锚在给定的根与中间证书上（决定 H-6）。sigstore-go 只对 v0.3 拒绝证书链，更早的版本里
		// 它丢掉中间证书、只用叶证书；这里不论版本一律拒绝，不靠它的这一行为。
		return invalid("bundle carries a certificate chain; only a leaf certificate is accepted")
	}
	// 不带 bundle.AllowCertificateChain()（见上）。
	b, err := bundle.NewBundle(pb)
	if err != nil {
		return invalid("parse bundle: %w", err)
	}
	// 只认 v0.3：签名方（本平台与 cosign v3）只产出这一种，referrer 的 artifactType 也是它。mediaType
	// 不在签名覆盖之内，改成旧版本会换用 sigstore-go 对旧版本的规则，所以不接受。
	if pb.GetMediaType() != oci.ArtifactTypeSigstoreBundle {
		return invalid("bundle media type %q is not %s", pb.GetMediaType(), oci.ArtifactTypeSigstoreBundle)
	}
	if dsse {
		env := pb.GetDsseEnvelope()
		if env == nil {
			return invalid("bundle content is not a DSSE envelope")
		}
		if env.GetPayloadType() != oci.MediaTypeInToto {
			return invalid("DSSE payload type %q is not %s", env.GetPayloadType(), oci.MediaTypeInToto)
		}
	} else if pb.GetMessageSignature() == nil {
		return invalid("bundle content is not a message signature")
	}
	vc, err := b.VerificationContent()
	if err != nil {
		return invalid("verification material: %w", err)
	}

	var res *verify.VerificationResult
	if cert := vc.Certificate(); cert != nil {
		br.CertificateSubject, br.SAN, br.EKU = cert.Subject.String(), strings.Join(certSANs(cert), ","), ekuString(cert)
		if v.ca == nil {
			return invalid("bundle is signed with a certificate but no certificate authority is trusted")
		}
		// 身份由我们在验签后核对（sigstore-go 的 CertificateIdentity 不适用于私有 CA，验证 10 §5.7）。
		res, err = v.ca.Verify(b, verify.NewPolicy(artifact(), verify.WithoutIdentitiesUnsafe()))
		if err != nil {
			return invalid("%w", err)
		}
		if err := matchIdentity(v.identities, cert); err != nil {
			return invalid("%w", err)
		}
		if err := checkCodeSigning(cert); err != nil {
			return invalid("%w", err)
		}
	} else {
		if len(v.keys) == 0 {
			return invalid("bundle is signed with a key but no key is trusted")
		}
		var errs []string
		for _, k := range v.keys {
			res, err = k.v.Verify(b, verify.NewPolicy(artifact(), verify.WithKey()))
			if err == nil {
				br.Key = k.id
				break
			}
			errs = append(errs, k.id+": "+err.Error())
		}
		if br.Key == "" {
			return invalid("no trusted key verified the signature: %s", strings.Join(errs, "; "))
		}
	}
	if dsse {
		if res == nil || res.Statement == nil {
			return invalid("no in-toto statement in the verified envelope")
		}
		br.PredicateType = res.Statement.GetPredicateType()
		// 同一把钥匙签的其他声明（SBOM attestation 等）不算签名（验证 10 §5.6）。
		if br.PredicateType != oci.CosignSignPredicateType {
			return invalid("predicate type %q is not %s", br.PredicateType, oci.CosignSignPredicateType)
		}
	}
	br.Verified = true
	return nil
}

// VerifySubject 发现端点 ep 的仓库 repo 里 subject 的全部签名并逐个校验，至少一个有效即通过。
// 没有签名返回 ErrSignatureUnavailable；有签名但都无效返回 ErrSignatureInvalid。都没通过、其中又有
// 取不到的（传输错误）时返回传输错误、不带原因，由调用方重试：一个制品带几个签名是常态（根轮换期间两个
// 签名，实现规格 supplychain §3.6；同一把钥匙签的 attestation 也算无效，验证 10 §5.6），取不到的那个
// 可能正是有效的，不能因为网络抖动就下“签名无效”的结论。无效的 bundle 照样列在 Result.Bundles 里。
func (v *Verifier) VerifySubject(ctx context.Context, ep oci.Endpoint, repo string, subject ocispec.Descriptor) (Result, error) {
	res := Result{Subject: subject.Digest}
	t, err := ep.Repo(repo)
	if err != nil {
		return res, err
	}
	rr, err := ep.Discover(ctx, repo, subject)
	if err != nil {
		return res, err
	}
	res.Source = rr.Source()
	var invalids []string
	var transport error
	for _, r := range rr.All() {
		if !v.isBundleReferrer(ctx, t, r) {
			continue
		}
		br := BundleResult{Referrer: r.Digest}
		fl := v.verifyReferrer(ctx, t, subject, r, &br)
		if fl == nil {
			res.Verified = true
		} else {
			br.Error = fl.Error()
			switch fl.kind {
			case failInvalid:
				invalids = append(invalids, r.Digest.String()+": "+fl.Error())
			case failTransport:
				if transport == nil {
					transport = fl
				}
			}
		}
		res.Bundles = append(res.Bundles, br)
	}
	switch {
	case res.Verified:
		return res, nil
	case transport != nil:
		if len(invalids) > 0 {
			return res, fmt.Errorf("sigverify: %s: %w (other signatures invalid: %s)", subject.Digest, transport, strings.Join(invalids, "; "))
		}
		return res, fmt.Errorf("sigverify: %s: %w", subject.Digest, transport)
	case len(invalids) > 0:
		return res, fmt.Errorf("%w for %s: %s", ErrSignatureInvalid, subject.Digest, strings.Join(invalids, "; "))
	}
	return res, fmt.Errorf("%w for %s in %s (looked in: %s)", ErrSignatureUnavailable, subject.Digest, ep.RepoRef(repo), lookedIn(ep))
}

func lookedIn(ep oci.Endpoint) string {
	if ep.IsLayout() {
		return "layout"
	}
	return "referrers API, fallback tag"
}

// isBundleReferrer 判断一个 referrer 是不是签名 bundle。列表里的 artifactType 是别的类型（如 SBOM）时
// 直接跳过；为空或写成了空 config 的类型时（有的仓库按 config 的媒体类型填这一项），取回 manifest 再看。
func (v *Verifier) isBundleReferrer(ctx context.Context, f content.Fetcher, r ocispec.Descriptor) bool {
	switch r.ArtifactType {
	case oci.ArtifactTypeSigstoreBundle:
		return true
	case "", oci.MediaTypeEmpty:
	default:
		return false
	}
	if r.MediaType != ocispec.MediaTypeImageManifest {
		return false
	}
	var m ocispec.Manifest
	if _, err := oci.FetchJSON(ctx, f, r, &m); err != nil {
		// 取不到时交给 verifyReferrer 归类（传输错误或缺失），不当作“不是签名”悄悄跳过。
		return true
	}
	return m.ArtifactType == oci.ArtifactTypeSigstoreBundle
}
