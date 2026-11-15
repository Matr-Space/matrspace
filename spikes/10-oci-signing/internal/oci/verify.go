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

package oci

import (
	"context"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	protobundle "github.com/sigstore/protobuf-specs/gen/pb-go/bundle/v1"
	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/verify"
	"github.com/sigstore/sigstore/pkg/cryptoutils"
	"github.com/sigstore/sigstore/pkg/signature"
	"google.golang.org/protobuf/encoding/protojson"
	"sigs.k8s.io/yaml"
)

// TrustRoot 是 RFC 0003 §4.2 `TrustRoot` 里与验签相关的最小子集。
type TrustRoot struct {
	Keys []struct {
		PEM       string     `json:"pem"` // 公钥文件路径
		NotBefore *time.Time `json:"notBefore,omitempty"`
		NotAfter  *time.Time `json:"notAfter,omitempty"`
	} `json:"keys,omitempty"`
	CertificateAuthorities []struct {
		Root          string   `json:"root"`
		Intermediates []string `json:"intermediates,omitempty"`
	} `json:"certificateAuthorities,omitempty"`
	Identities []struct {
		SAN           string `json:"san,omitempty"`
		SANRegExp     string `json:"sanRegExp,omitempty"`
		Subject       string `json:"subject,omitempty"`
		SubjectRegExp string `json:"subjectRegExp,omitempty"`
	} `json:"identities,omitempty"`
}

// LoadTrustRoot 读 YAML。
func LoadTrustRoot(path string) (*TrustRoot, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var tr TrustRoot
	if err := yaml.UnmarshalStrict(b, &tr); err != nil {
		return nil, err
	}
	return &tr, nil
}

// VerifyOptions 控制验签方式。
type VerifyOptions struct {
	// Time: "current" 用 WithCurrentTime()（hub 的创建与升级），"none" 用 WithNoObserverTimestamps()（agent 首次应用，RFC 0003 §4.5）。
	Time string
	// IdentityMode: "sigstore" 用 sigstore-go 的 CertificateIdentity（只能按 SAN，且要求 issuer 条件，见报告）；
	// "controller" 用 WithoutIdentitiesUnsafe，验签后由控制器自己核对 SAN 或主题。
	IdentityMode string
	// ControllerEKU 为真时，控制器在 sigstore-go 通过之后自己核对叶证书带代码签名用途（RFC 0003 §4.2）。
	ControllerEKU bool
	// AllowChain 为真时按 bundle.AllowCertificateChain() 解析（bundle 里放了证书链的情形）。
	AllowChain bool
	// AnyPredicate 为真时不核对 in-toto 声明的谓词类型（默认只接受 cosign/sign/v1）。
	AnyPredicate bool
}

type caMaterial struct {
	root.BaseTrustedMaterial
	cas []root.CertificateAuthority
}

func (c *caMaterial) FulcioCertificateAuthorities() []root.CertificateAuthority { return c.cas }

func readCerts(path string) ([]*x509.Certificate, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return cryptoutils.UnmarshalCertificatesFromPEM(b)
}

// materials 把 TrustRoot 转成 sigstore-go 的信任材料。公钥型每把钥匙一份材料，逐把尝试，
// 任一把通过即算通过（钥匙集合是信任依据，bundle 里的 hint 不参与选择）。
func (tr *TrustRoot) materials() ([]root.TrustedMaterial, bool, error) {
	if len(tr.Keys) > 0 && len(tr.CertificateAuthorities) > 0 {
		return nil, false, errors.New("原型里一个 TrustRoot 只放一种信任根")
	}
	if len(tr.Keys) > 0 {
		var out []root.TrustedMaterial
		for _, k := range tr.Keys {
			b, err := os.ReadFile(k.PEM)
			if err != nil {
				return nil, false, err
			}
			pub, err := cryptoutils.UnmarshalPEMToPublicKey(b)
			if err != nil {
				return nil, false, err
			}
			v, err := signature.LoadDefaultVerifier(pub)
			if err != nil {
				return nil, false, err
			}
			var nb, na time.Time
			if k.NotBefore != nil {
				nb = *k.NotBefore
			}
			if k.NotAfter != nil {
				na = *k.NotAfter
			}
			ek := root.NewExpiringKey(v, nb, na)
			out = append(out, root.NewTrustedPublicKeyMaterial(func(string) (root.TimeConstrainedVerifier, error) { return ek, nil }))
		}
		return out, true, nil
	}
	var cas []root.CertificateAuthority
	for _, c := range tr.CertificateAuthorities {
		roots, err := readCerts(c.Root)
		if err != nil || len(roots) != 1 {
			return nil, false, fmt.Errorf("root %s: %v", c.Root, err)
		}
		ca := &root.FulcioCertificateAuthority{Root: roots[0]}
		for _, p := range c.Intermediates {
			ints, err := readCerts(p)
			if err != nil {
				return nil, false, err
			}
			ca.Intermediates = append(ca.Intermediates, ints...)
		}
		cas = append(cas, ca)
	}
	return []root.TrustedMaterial{&caMaterial{cas: cas}}, false, nil
}

// BundleResult 是一个签名的验签结果。
type BundleResult struct {
	Referrer string `json:"referrer"`
	Kind     string `json:"kind,omitempty"` // key | certificate
	OK       bool   `json:"ok"`
	Error    string `json:"error,omitempty"`
	SAN      string `json:"san,omitempty"`
	Subject  string `json:"subject,omitempty"`
	EKU      string `json:"eku,omitempty"`
	// Content 是 bundle 的内容类型：dsse 或 messageSignature；Predicate 是 in-toto 声明的谓词类型。
	Content   string `json:"content,omitempty"`
	Predicate string `json:"predicate,omitempty"`
	Material  string `json:"verificationMaterial,omitempty"`
}

// VerifyResult 是一次验签的整体结果。
type VerifyResult struct {
	Ref         string          `json:"ref"`
	Digest      string          `json:"digest"`
	MediaType   string          `json:"mediaType"`
	Artifact    string          `json:"artifactType"`
	Referrers   ReferrersReport `json:"referrers"`
	SigSource   string          `json:"signatureSource"`
	Bundles     []BundleResult  `json:"bundles"`
	Children    []ChildResult   `json:"children,omitempty"`
	Verified    bool            `json:"verified"`
	ChildrenOK  bool            `json:"childrenOK"`
	FailReason  string          `json:"failReason,omitempty"`
	TimeMode    string          `json:"timeMode"`
	TrustKind   string          `json:"trustKind"`
	ElapsedMsec int64           `json:"elapsedMs"`
}

// ChildResult 是一个子项的核对结果。
type ChildResult struct {
	Part   string `json:"part"`
	Digest string `json:"digest"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
}

func ekuString(c *x509.Certificate) string {
	if len(c.ExtKeyUsage) == 0 && len(c.UnknownExtKeyUsage) == 0 {
		return "none"
	}
	var s []string
	for _, u := range c.ExtKeyUsage {
		switch u {
		case x509.ExtKeyUsageCodeSigning:
			s = append(s, "codeSigning")
		case x509.ExtKeyUsageServerAuth:
			s = append(s, "serverAuth")
		case x509.ExtKeyUsageClientAuth:
			s = append(s, "clientAuth")
		case x509.ExtKeyUsageAny:
			s = append(s, "any")
		default:
			s = append(s, fmt.Sprintf("eku(%d)", u))
		}
	}
	return strings.Join(s, ",")
}

func certSANs(c *x509.Certificate) []string {
	var s []string
	s = append(s, c.EmailAddresses...)
	for _, u := range c.URIs {
		s = append(s, u.String())
	}
	s = append(s, c.DNSNames...)
	return s
}

func anchored(re string) (*regexp.Regexp, error) { return regexp.Compile("^(?:" + re + ")$") }

// matchIdentity 是控制器侧的身份核对：主题或 SAN 的精确值或整串正则（RFC 0003 §4.2）。
func (tr *TrustRoot) matchIdentity(c *x509.Certificate) error {
	if len(tr.Identities) == 0 {
		return errors.New("CA 型信任根必须写 identities")
	}
	sans := certSANs(c)
	subj := c.Subject.String()
	for _, id := range tr.Identities {
		switch {
		case id.SAN != "":
			for _, s := range sans {
				if s == id.SAN {
					return nil
				}
			}
		case id.SANRegExp != "":
			re, err := anchored(id.SANRegExp)
			if err != nil {
				return err
			}
			for _, s := range sans {
				if re.MatchString(s) {
					return nil
				}
			}
		case id.Subject != "":
			if subj == id.Subject {
				return nil
			}
		case id.SubjectRegExp != "":
			re, err := anchored(id.SubjectRegExp)
			if err != nil {
				return err
			}
			if re.MatchString(subj) {
				return nil
			}
		}
	}
	return fmt.Errorf("identity mismatch: subject=%q sans=%v", subj, sans)
}

// VerifyIndex 是控制器验签路径的原型：解析引用、发现签名、用 sigstore-go 校验、逐个核对子项。
func VerifyIndex(ctx context.Context, ep Endpoint, repoName, reference string, tr *TrustRoot, o VerifyOptions) (*VerifyResult, error) {
	start := time.Now()
	res := &VerifyResult{Ref: ep.String() + "/" + repoName + ":" + reference, TimeMode: o.Time}
	t, _, err := ep.Repo(repoName)
	if err != nil {
		return res, err
	}
	desc, err := t.Resolve(ctx, reference)
	if err != nil {
		return res, fmt.Errorf("resolve: %w", err)
	}
	res.Digest, res.MediaType = desc.Digest.String(), desc.MediaType
	// 取回 index（oras-go 按 digest 核对内容）
	var idx ocispec.Index
	var man ocispec.Manifest
	isIndex := desc.MediaType == ocispec.MediaTypeImageIndex
	if isIndex {
		if _, err := FetchJSON(ctx, t, desc, &idx); err != nil {
			return res, fmt.Errorf("fetch index: %w", err)
		}
		res.Artifact = idx.ArtifactType
	} else {
		if _, err := FetchJSON(ctx, t, desc, &man); err != nil {
			return res, fmt.Errorf("fetch manifest: %w", err)
		}
		res.Artifact = man.ArtifactType
	}
	rr, err := ep.Discover(ctx, repoName, desc)
	if err != nil {
		return res, fmt.Errorf("discover: %w", err)
	}
	res.Referrers = rr
	res.SigSource = rr.Source()

	mats, isKey, err := tr.materials()
	if err != nil {
		return res, err
	}
	res.TrustKind = map[bool]string{true: "publicKey", false: "privateCA"}[isKey]
	var vopts []verify.VerifierOption
	switch o.Time {
	case "none":
		vopts = append(vopts, verify.WithNoObserverTimestamps())
	default:
		vopts = append(vopts, verify.WithCurrentTime())
	}
	var verifiers []*verify.Verifier
	for _, m := range mats {
		v, err := verify.NewVerifier(m, vopts...)
		if err != nil {
			return res, fmt.Errorf("new verifier: %w", err)
		}
		verifiers = append(verifiers, v)
	}
	dg, _ := hex.DecodeString(desc.Digest.Encoded())
	for _, r := range rr.All() {
		var m ocispec.Manifest
		if r.ArtifactType != ArtifactTypeSigstoreBundle03 {
			// 回退标签的 index 里有的实现不写 artifactType：取回 manifest 再看。
			if r.ArtifactType != "" {
				continue
			}
			if _, err := FetchJSON(ctx, t, r, &m); err != nil || m.ArtifactType != ArtifactTypeSigstoreBundle03 {
				continue
			}
		}
		br := BundleResult{Referrer: r.Digest.String()}
		res.Bundles = append(res.Bundles, br)
		p := &res.Bundles[len(res.Bundles)-1]
		if _, err := FetchJSON(ctx, t, r, &m); err != nil {
			p.Error = "fetch referrer: " + err.Error()
			continue
		}
		if m.Subject == nil || m.Subject.Digest != desc.Digest || len(m.Layers) != 1 {
			p.Error = "referrer shape mismatch"
			continue
		}
		bb, err := FetchJSON(ctx, t, m.Layers[0], nil)
		if err != nil {
			p.Error = "fetch bundle: " + err.Error()
			continue
		}
		pb := new(protobundle.Bundle)
		if err := protojson.Unmarshal(bb, pb); err != nil {
			p.Error = "parse bundle: " + err.Error()
			continue
		}
		switch pb.GetVerificationMaterial().GetContent().(type) {
		case *protobundle.VerificationMaterial_PublicKey:
			p.Material = "publicKey"
		case *protobundle.VerificationMaterial_Certificate:
			p.Material = "certificate"
		case *protobundle.VerificationMaterial_X509CertificateChain:
			p.Material = "x509CertificateChain"
		}
		var bopts []bundle.Option
		if o.AllowChain {
			bopts = append(bopts, bundle.AllowCertificateChain())
		}
		b, err := bundle.NewBundle(pb, bopts...)
		if err != nil {
			p.Error = "parse bundle: " + err.Error()
			continue
		}
		if env := pb.GetDsseEnvelope(); env != nil {
			p.Content = "dsse"
			var st struct {
				PredicateType string `json:"predicateType"`
			}
			_ = json.Unmarshal(env.GetPayload(), &st)
			p.Predicate = st.PredicateType
		} else if pb.GetMessageSignature() != nil {
			p.Content = "messageSignature"
		}
		vc, err := b.VerificationContent()
		if err == nil {
			if c := vc.Certificate(); c != nil {
				p.Kind, p.Subject, p.EKU = "certificate", c.Subject.String(), ekuString(c)
				p.SAN = strings.Join(certSANs(c), ",")
			} else {
				p.Kind = "key"
			}
		}
		var popts []verify.PolicyOption
		switch {
		case isKey:
			popts = append(popts, verify.WithKey())
		case o.IdentityMode == "sigstore":
			if len(tr.Identities) == 0 || (tr.Identities[0].SAN == "" && tr.Identities[0].SANRegExp == "") {
				p.Error = "sigstore identity mode needs san/sanRegExp"
				continue
			}
			id := tr.Identities[0]
			re := ""
			if id.SANRegExp != "" {
				re = "^(?:" + id.SANRegExp + ")$"
			}
			// sigstore-go 要求同时给出 issuer 条件（Fulcio 的 OIDC issuer 扩展）；私有 CA 的证书没有这个扩展，
			// 只能写一个能匹配空串的正则。
			ci, err := verify.NewShortCertificateIdentity("", ".*", id.SAN, re)
			if err != nil {
				p.Error = "identity: " + err.Error()
				continue
			}
			popts = append(popts, verify.WithCertificateIdentity(ci))
		default:
			popts = append(popts, verify.WithoutIdentitiesUnsafe())
		}
		var verr error
		for _, v := range verifiers {
			if _, verr = v.Verify(b, verify.NewPolicy(verify.WithArtifactDigest("sha256", dg), popts...)); verr == nil {
				break
			}
		}
		if verr != nil {
			p.Error = verr.Error()
			continue
		}
		if p.Content == "dsse" && !o.AnyPredicate && p.Predicate != CosignSignPredicateType {
			// 同一把钥匙签的别的声明（例如 SBOM attestation）也以 index 为 subject，不能当作签名。
			p.Error = "predicate type " + p.Predicate + " is not " + CosignSignPredicateType
			continue
		}
		if !isKey && vc != nil && vc.Certificate() != nil {
			c := vc.Certificate()
			if o.IdentityMode != "sigstore" {
				if err := tr.matchIdentity(c); err != nil {
					p.Error = "controller identity check: " + err.Error()
					continue
				}
			}
			if o.ControllerEKU {
				ok := false
				for _, u := range c.ExtKeyUsage {
					if u == x509.ExtKeyUsageCodeSigning {
						ok = true
					}
				}
				if !ok {
					p.Error = "controller EKU check: leaf certificate lacks codeSigning (" + ekuString(c) + ")"
					continue
				}
			}
		}
		p.OK = true
		res.Verified = true
	}
	if len(res.Bundles) == 0 {
		res.FailReason = "SignatureUnavailable"
	} else if !res.Verified {
		res.FailReason = "SignatureInvalid"
	}
	// 子项核对：按 digest 取回 manifest 与它的每一层
	if isIndex {
		res.ChildrenOK = true
		seenParts := map[string]bool{}
		for _, c := range idx.Manifests {
			cr := ChildResult{Part: c.Annotations[AnnotationPart], Digest: c.Digest.String()}
			var cm ocispec.Manifest
			if _, err := FetchJSON(ctx, t, c, &cm); err != nil {
				cr.Error = err.Error()
			} else {
				cr.OK = true
				for _, l := range append([]ocispec.Descriptor{cm.Config}, cm.Layers...) {
					if _, err := FetchJSON(ctx, t, l, nil); err != nil {
						cr.OK, cr.Error = false, "layer "+l.Digest.String()+": "+err.Error()
						break
					}
				}
			}
			seenParts[cr.Part] = true
			if !cr.OK {
				res.ChildrenOK = false
			}
			res.Children = append(res.Children, cr)
		}
		if res.Artifact == ArtifactTypeExtension {
			for _, p := range Parts {
				if !seenParts[p] {
					res.ChildrenOK = false
					res.Children = append(res.Children, ChildResult{Part: p, Error: "missing"})
				}
			}
		}
	} else {
		res.ChildrenOK = true
		for _, l := range append([]ocispec.Descriptor{man.Config}, man.Layers...) {
			if _, err := FetchJSON(ctx, t, l, nil); err != nil {
				res.ChildrenOK = false
				res.Children = append(res.Children, ChildResult{Part: "layer", Digest: l.Digest.String(), Error: err.Error()})
			}
		}
	}
	res.ElapsedMsec = time.Since(start).Milliseconds()
	return res, nil
}

// ParsePEMCert 是给测试用的小工具。
func ParsePEMCert(b []byte) (*x509.Certificate, error) {
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, errors.New("no pem")
	}
	return x509.ParseCertificate(blk.Bytes)
}
