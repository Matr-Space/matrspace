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

// Package sign 是签名的生产一侧（实现规格 supplychain §6，移植自验证 10 原型的 sign.go）：
//   - OCI 制品：生成与 cosign v3 `sign` 相同形状的签名，DSSE 信封包着 in-toto 声明（subject 为制品
//     digest，谓词 https://sigstore.dev/cosign/sign/v1），作为 sigstore bundle v0.3 的 referrer 推送；
//   - 文件（SHA256SUMS）：messageSignature 形状的 bundle，外加 openssl 可直接校验的 DER 签名。
//
// 不上传透明日志、不取时间戳（决定 SC-1；RFC 0003 §4.5）。产生的签名由 internal/supplychain/sigverify
// 离线校验，信任锚是编进二进制的根公钥（internal/supplychain/trust）。
package sign

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	sigstoresign "github.com/sigstore/sigstore-go/pkg/sign"
	"google.golang.org/protobuf/encoding/protojson"
	"oras.land/oras-go/v2/content"

	"matrspace.com/matrspace/internal/supplychain/oci"
)

// Options 是签 OCI 制品的选项。
type Options struct {
	// Created 写进签名 referrer 的 org.opencontainers.image.created；零值取 oci.CreatedTime()
	// （SOURCE_DATE_EPOCH 或当前时间）。
	Created time.Time
	// PredicateType 是 in-toto 声明的谓词类型，默认 cosign/sign/v1。别的取值签出来的是 attestation，
	// 验签一方不把它当作签名（验证 10 §5.6）。
	PredicateType string
	// Certificate 是可选的签名证书（DER，由私有 CA 签发，公钥必须是这把钥匙的）；给出时 bundle 的验证
	// 材料是证书而不是公钥提示（RFC 0003 §4.1，阶段二的扩展签名）。只带叶证书：验签一方不接受 bundle
	// 里的证书链。
	Certificate []byte
}

// AttachOptions 是推送签名 referrer 的选项。
type AttachOptions struct {
	// PredicateType 写进 dev.sigstore.bundle.predicateType 注解；默认 cosign/sign/v1。
	PredicateType string
	// Created 同 Options.Created。
	Created time.Time
}

// statement 是 in-toto 声明 v1，字段顺序固定。
type statement struct {
	Type          string            `json:"_type"`
	Subject       []statementSubj   `json:"subject"`
	PredicateType string            `json:"predicateType"`
	Predicate     map[string]string `json:"predicate"`
}

type statementSubj struct {
	Digest map[string]string `json:"digest"`
}

// SignArtifact 用 kp 签 t 里的 subject（任一 manifest 或 index），把签名 referrer 推进 t，返回 referrer 的
// 描述符。t 是远端仓库时，应先经 oci.Endpoint.ProbeReferrersAPI 探测过，再用 Endpoint.Repo 打开，
// 使没有 Referrers API 的仓库由 oras-go 维护回退标签。
func SignArtifact(ctx context.Context, t content.Pusher, subject ocispec.Descriptor, kp *Keypair) (ocispec.Descriptor, error) {
	return SignArtifactWithOptions(ctx, t, subject, kp, Options{})
}

// SignArtifactWithOptions 同 SignArtifact，带选项。
func SignArtifactWithOptions(ctx context.Context, t content.Pusher, subject ocispec.Descriptor, kp *Keypair, o Options) (ocispec.Descriptor, error) {
	if err := checkSubject(subject); err != nil {
		return ocispec.Descriptor{}, err
	}
	if kp == nil {
		return ocispec.Descriptor{}, errors.New("sign: no key")
	}
	pt := o.PredicateType
	if pt == "" {
		pt = oci.CosignSignPredicateType
	}
	stmt, err := json.Marshal(statement{
		Type:          oci.InTotoStatementType,
		Subject:       []statementSubj{{Digest: map[string]string{"sha256": subject.Digest.Encoded()}}},
		PredicateType: pt,
		Predicate:     map[string]string{},
	})
	if err != nil {
		return ocispec.Descriptor{}, err
	}
	bo := sigstoresign.BundleOptions{Context: ctx}
	if o.Certificate != nil {
		cert, err := x509.ParseCertificate(o.Certificate)
		if err != nil {
			return ocispec.Descriptor{}, fmt.Errorf("sign: parse certificate: %w", err)
		}
		pub, err := x509.MarshalPKIXPublicKey(cert.PublicKey)
		if err != nil {
			return ocispec.Descriptor{}, fmt.Errorf("sign: certificate public key: %w", err)
		}
		own, err := x509.MarshalPKIXPublicKey(kp.Public())
		if err != nil {
			return ocispec.Descriptor{}, err
		}
		if !bytes.Equal(pub, own) {
			return ocispec.Descriptor{}, errors.New("sign: certificate is not for this key")
		}
		bo.CertificateProvider = staticCert(o.Certificate)
	}
	pb, err := sigstoresign.Bundle(&sigstoresign.DSSEData{Data: stmt, PayloadType: oci.MediaTypeInToto}, kp, bo)
	if err != nil {
		return ocispec.Descriptor{}, fmt.Errorf("sign: %w", err)
	}
	bb, err := protojson.Marshal(pb)
	if err != nil {
		return ocispec.Descriptor{}, err
	}
	return AttachBundle(ctx, t, subject, bb, AttachOptions{PredicateType: pt, Created: o.Created})
}

// AttachBundle 把一个 DSSE 形状的 sigstore bundle（本包或 cosign 产生的）作为 subject 的签名 referrer
// 推进 t。形状与 cosign v3 写的相同：artifactType 与唯一一层都是 sigstore bundle v0.3 类型，config 为空，
// 注解 dev.sigstore.bundle.content=dsse-envelope 与 dev.sigstore.bundle.predicateType（验证 10 §5.6）。
func AttachBundle(ctx context.Context, t content.Pusher, subject ocispec.Descriptor, bundleJSON []byte, o AttachOptions) (ocispec.Descriptor, error) {
	if err := checkSubject(subject); err != nil {
		return ocispec.Descriptor{}, err
	}
	pt := o.PredicateType
	if pt == "" {
		pt = oci.CosignSignPredicateType
	}
	created := o.Created
	if created.IsZero() {
		var err error
		if created, err = oci.CreatedTime(); err != nil {
			return ocispec.Descriptor{}, err
		}
	}
	layer := content.NewDescriptorFromBytes(oci.ArtifactTypeSigstoreBundle, bundleJSON)
	return oci.PushArtifact(ctx, t, oci.ArtifactTypeSigstoreBundle,
		[]oci.Layer{{
			MediaType:   oci.ArtifactTypeSigstoreBundle,
			Data:        bundleJSON,
			Annotations: map[string]string{ocispec.AnnotationTitle: "sha256-" + layer.Digest.Encoded() + ".sigstore.json"},
		}},
		map[string]string{
			ocispec.AnnotationCreated:         created.UTC().Format(time.RFC3339),
			oci.AnnotationBundleContent:       "dsse-envelope",
			oci.AnnotationBundlePredicateType: pt,
		},
		&subject)
}

// SignBlob 签一段内容（发布的 SHA256SUMS），返回 messageSignature 形状的 sigstore bundle 与原始的 DER
// 签名。后者可以用 openssl dgst -sha256 -verify <公钥> -signature <文件>.sig <文件> 校验（实现规格
// supplychain §3.4 的信任引导）。
func SignBlob(data []byte, kp *Keypair) (bundleJSON, derSig []byte, err error) {
	if kp == nil {
		return nil, nil, errors.New("sign: no key")
	}
	pb, err := sigstoresign.Bundle(&sigstoresign.PlainData{Data: data}, kp, sigstoresign.BundleOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("sign: %w", err)
	}
	bundleJSON, err = protojson.Marshal(pb)
	if err != nil {
		return nil, nil, err
	}
	return bundleJSON, pb.GetMessageSignature().GetSignature(), nil
}

func checkSubject(subject ocispec.Descriptor) error {
	if subject.Digest.Algorithm() != digest.SHA256 || subject.Digest.Validate() != nil {
		return fmt.Errorf("sign: subject digest %q is not a valid sha256 digest", subject.Digest)
	}
	switch subject.MediaType {
	case ocispec.MediaTypeImageManifest, ocispec.MediaTypeImageIndex,
		"application/vnd.docker.distribution.manifest.v2+json", "application/vnd.docker.distribution.manifest.list.v2+json":
		return nil
	}
	return fmt.Errorf("sign: subject media type %q is not a manifest or index", subject.MediaType)
}

// staticCert 是“证书由发布者自己的私有 CA 事先签好”的证书提供者。
type staticCert []byte

func (c staticCert) GetCertificate(context.Context, sigstoresign.Keypair, *sigstoresign.CertificateProviderOptions) ([]byte, error) {
	return c, nil
}
