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
	"crypto"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	protocommon "github.com/sigstore/protobuf-specs/gen/pb-go/common/v1"
	"github.com/sigstore/sigstore-go/pkg/sign"
	"github.com/sigstore/sigstore/pkg/cryptoutils"
	"google.golang.org/protobuf/encoding/protojson"
)

// CosignSignPredicateType 是 cosign v3 `sign` 在新 bundle 格式下写进 in-toto 声明的谓词类型。
const CosignSignPredicateType = "https://sigstore.dev/cosign/sign/v1"

// fileKeypair 把一把 ECDSA P-256 私钥（PKCS#8 PEM）包装成 sigstore-go 的 Keypair。
type fileKeypair struct {
	priv crypto.Signer
	hint []byte
}

func loadKeypair(path string) (*fileKeypair, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, errors.New("no PEM block in key file")
	}
	k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		return nil, err
	}
	s, ok := k.(crypto.Signer)
	if !ok {
		return nil, errors.New("key is not a signer")
	}
	der, err := x509.MarshalPKIXPublicKey(s.Public())
	if err != nil {
		return nil, err
	}
	h := sha256.Sum256(der)
	return &fileKeypair{priv: s, hint: []byte(base64.StdEncoding.EncodeToString(h[:]))}, nil
}

func (k *fileKeypair) GetHashAlgorithm() protocommon.HashAlgorithm {
	return protocommon.HashAlgorithm_SHA2_256
}
func (k *fileKeypair) GetSigningAlgorithm() protocommon.PublicKeyDetails {
	return protocommon.PublicKeyDetails_PKIX_ECDSA_P256_SHA_256
}
func (k *fileKeypair) GetHint() []byte                { return k.hint }
func (k *fileKeypair) GetKeyAlgorithm() string        { return "ECDSA" }
func (k *fileKeypair) GetPublicKey() crypto.PublicKey { return k.priv.Public() }
func (k *fileKeypair) GetPublicKeyPem() (string, error) {
	b, err := cryptoutils.MarshalPublicKeyToPEM(k.priv.Public())
	return string(b), err
}
func (k *fileKeypair) SignData(_ context.Context, data []byte) ([]byte, []byte, error) {
	h := sha256.Sum256(data)
	sig, err := k.priv.Sign(rand.Reader, h[:], crypto.SHA256)
	return sig, h[:], err
}

// staticCert 是“证书由发布者自己的私有 CA 签发”的证书提供者：直接返回事先签好的证书。
type staticCert struct{ chain [][]byte }

func (s staticCert) GetCertificate(context.Context, sign.Keypair, *sign.CertificateProviderOptions) ([]byte, error) {
	return s.chain[0], nil
}
func (s staticCert) GetCertificateChain(context.Context, sign.Keypair, *sign.CertificateProviderOptions) ([][]byte, error) {
	return s.chain, nil
}

func readDERs(paths ...string) ([][]byte, error) {
	var out [][]byte
	for _, p := range paths {
		cs, err := readCerts(p)
		if err != nil {
			return nil, err
		}
		for _, c := range cs {
			out = append(out, c.Raw)
		}
	}
	return out, nil
}

// SignOptions 描述一次签名。
type SignOptions struct {
	Key   string // PKCS#8 私钥
	Cert  string // 可选：叶证书（私有 CA 签发）；为空时是公钥型签名
	Chain string // 可选：中间证书；给出时 bundle 里放证书链（v0.3 默认不接受，用来观察 sigstore-go 的行为）
}

// SignIndex 是 `matrctl ext publish` 签名部分的原型：用与 cosign v3 相同的库（sigstore-go）
// 对顶层 digest 生成 cosign v3 形状的 bundle（DSSE 包着 in-toto 声明，谓词 cosign/sign/v1），
// 不上传透明日志、不取时间戳，作为以 index 为 subject 的 referrer 推送（RFC 0003 §4.1）。
func SignIndex(ctx context.Context, ep Endpoint, repoName, reference string, o SignOptions) (ocispec.Descriptor, []byte, error) {
	t, _, err := ep.Repo(repoName)
	if err != nil {
		return ocispec.Descriptor{}, nil, err
	}
	subj, err := t.Resolve(ctx, reference)
	if err != nil {
		return ocispec.Descriptor{}, nil, fmt.Errorf("resolve: %w", err)
	}
	kp, err := loadKeypair(o.Key)
	if err != nil {
		return ocispec.Descriptor{}, nil, err
	}
	stmt, _ := json.Marshal(map[string]any{
		"_type":         "https://in-toto.io/Statement/v1",
		"subject":       []map[string]any{{"digest": map[string]string{"sha256": subj.Digest.Encoded()}}},
		"predicateType": CosignSignPredicateType,
		"predicate":     map[string]any{},
	})
	bo := sign.BundleOptions{Context: ctx}
	if o.Cert != "" {
		paths := []string{o.Cert}
		if o.Chain != "" {
			paths = append(paths, o.Chain)
		}
		ders, err := readDERs(paths...)
		if err != nil {
			return ocispec.Descriptor{}, nil, err
		}
		if o.Chain != "" {
			bo.CertificateChainProvider = staticCert{chain: ders}
		} else {
			bo.CertificateProvider = staticCert{chain: ders}
		}
	}
	pb, err := sign.Bundle(&sign.DSSEData{Data: stmt, PayloadType: "application/vnd.in-toto+json"}, kp, bo)
	if err != nil {
		return ocispec.Descriptor{}, nil, fmt.Errorf("sign: %w", err)
	}
	bb, err := protojson.Marshal(pb)
	if err != nil {
		return ocispec.Descriptor{}, nil, err
	}
	// 与 cosign v3.1.4 `WriteAttestationNewBundleFormat` 相同的 referrer 形状。
	cfg, err := emptyConfig(ctx, t)
	if err != nil {
		return ocispec.Descriptor{}, nil, err
	}
	layer, err := pushBlob(ctx, t, ArtifactTypeSigstoreBundle03, bb)
	if err != nil {
		return ocispec.Descriptor{}, nil, err
	}
	layer.Annotations = map[string]string{ocispec.AnnotationTitle: "sha256-" + layer.Digest.Encoded() + ".sigstore.json"}
	subjDesc := ocispec.Descriptor{MediaType: subj.MediaType, Digest: subj.Digest, Size: subj.Size}
	m := ocispec.Manifest{
		ArtifactType: ArtifactTypeSigstoreBundle03,
		Config:       cfg,
		Layers:       []ocispec.Descriptor{layer},
		Subject:      &subjDesc,
		Annotations: map[string]string{
			ocispec.AnnotationCreated:           time.Now().UTC().Format(time.RFC3339),
			"dev.sigstore.bundle.content":       "dsse-envelope",
			"dev.sigstore.bundle.predicateType": CosignSignPredicateType,
		},
	}
	d, err := pushManifest(ctx, t, m)
	return d, bb, err
}
