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

package pki

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// TrustBundle 是经拉取连接下发给 agent 与主机 agent 的信任包（RFC 0002 §4.3；线格式见多集群规格 §6）。
// 各字段一起换版本。每个元素是一张证书的 PEM。
type TrustBundle struct {
	// Version 取 max(上一版 + 1, 发布时 hub 时钟的毫秒时间戳)（NextTrustBundleVersion）。
	Version int64 `json:"version"`
	// IngressAnchors 是签发 hub 入口证书链的根：默认就是平台根；用户自带入口证书时是用户的 CA。
	IngressAnchors []string `json:"ingressAnchors"`
	// PlatformRoots 是五个中间 CA 的上级。
	PlatformRoots []string `json:"platformRoots"`
	// ServerIntermediates 只在入口信任锚是平台根时有：允许签发入口证书的服务端中间 CA。
	ServerIntermediates []string `json:"serverIntermediates"`
	// GatewayIntermediates 是隧道客户端证书的签发者，agent 校验内层 TLS 的客户端证书时只以它为信任锚。
	GatewayIntermediates []string `json:"gatewayIntermediates"`
}

// TrustBundleCerts 是信任包解析后的证书。
type TrustBundleCerts struct {
	IngressAnchors, PlatformRoots, ServerIntermediates, GatewayIntermediates []*x509.Certificate
}

// NewTrustBundle 由证书组装信任包（Version 为 0，发布者用 NextTrustBundleVersion 填）。ingressAnchors 为空
// 表示入口信任锚就是平台根，这时 serverIntermediates 列出服务端中间 CA；不为空（用户自带入口证书）时
// serverIntermediates 不出现在信任包里。
func NewTrustBundle(roots, serverIntermediates, gatewayIntermediates, ingressAnchors []*x509.Certificate) TrustBundle {
	b := TrustBundle{
		PlatformRoots:        pemList(roots),
		GatewayIntermediates: pemList(gatewayIntermediates),
		ServerIntermediates:  []string{},
	}
	if len(ingressAnchors) == 0 {
		b.IngressAnchors = pemList(roots)
		b.ServerIntermediates = pemList(serverIntermediates)
	} else {
		b.IngressAnchors = pemList(ingressAnchors)
	}
	return b
}

func pemList(certs []*x509.Certificate) []string {
	out := make([]string, 0, len(certs))
	for _, c := range certs {
		out = append(out, string(EncodeCertsPEM(c)))
	}
	return out
}

// NextTrustBundleVersion 返回 max(prev + 1, now 的毫秒时间戳)：与 RFC 0001 §7.4 公钥集的规则相同，
// 从旧快照恢复后新发的版本仍高于 agent 见过的（RFC 0002 §4.3）。
func NextTrustBundleVersion(prev int64, now time.Time) int64 {
	return max(prev+1, now.UnixMilli())
}

// Marshal 编码成线格式；空列表写成 []，不写 null。
func (b TrustBundle) Marshal() ([]byte, error) {
	return json.Marshal(b.normalized())
}

func (b TrustBundle) normalized() TrustBundle {
	nonNil := func(s []string) []string {
		if s == nil {
			return []string{}
		}
		return s
	}
	b.IngressAnchors = nonNil(b.IngressAnchors)
	b.PlatformRoots = nonNil(b.PlatformRoots)
	b.ServerIntermediates = nonNil(b.ServerIntermediates)
	b.GatewayIntermediates = nonNil(b.GatewayIntermediates)
	return b
}

// ParseTrustBundle 解码并校验一个信任包。不认识的字段忽略：后续版本加字段时旧 agent 照样能用。
func ParseTrustBundle(data []byte) (*TrustBundle, error) {
	var b TrustBundle
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("decode trust bundle: %w", err)
	}
	if err := b.Validate(); err != nil {
		return nil, err
	}
	return &b, nil
}

// ContentDigest 是除版本号之外的内容的摘要：发布者据此判断“内容变了才升版本”（多集群规格 MC-05）。
func (b TrustBundle) ContentDigest() string {
	n := b.normalized()
	n.Version = 0
	data, _ := json.Marshal(n) // 只有字符串与整数，不会失败
	sum := sha256.Sum256(data)
	return fingerprintPrefix + hex.EncodeToString(sum[:])
}

// Certs 解析信任包里的全部证书，每个元素必须恰好是一张证书。
func (b TrustBundle) Certs() (*TrustBundleCerts, error) {
	parse := func(field string, list []string) ([]*x509.Certificate, error) {
		out := make([]*x509.Certificate, 0, len(list))
		for i, p := range list {
			certs, err := ParseCertsPEM([]byte(p))
			if err != nil {
				return nil, fmt.Errorf("%s[%d]: %w", field, i, err)
			}
			if len(certs) != 1 {
				return nil, fmt.Errorf("%s[%d]: want exactly one certificate, got %d", field, i, len(certs))
			}
			out = append(out, certs[0])
		}
		return out, nil
	}
	var (
		c   TrustBundleCerts
		err error
	)
	if c.IngressAnchors, err = parse("ingressAnchors", b.IngressAnchors); err != nil {
		return nil, err
	}
	if c.PlatformRoots, err = parse("platformRoots", b.PlatformRoots); err != nil {
		return nil, err
	}
	if c.ServerIntermediates, err = parse("serverIntermediates", b.ServerIntermediates); err != nil {
		return nil, err
	}
	if c.GatewayIntermediates, err = parse("gatewayIntermediates", b.GatewayIntermediates); err != nil {
		return nil, err
	}
	return &c, nil
}

// Validate 核对信任包自洽：版本为正；入口信任锚与平台根非空且都是 CA；每个服务端、网关中间 CA 都是相应种类、
// 由某个平台根签发；入口信任锚不是平台根时没有 serverIntermediates。
func (b TrustBundle) Validate() error {
	if b.Version <= 0 {
		return errors.New("trust bundle version must be positive")
	}
	c, err := b.Certs()
	if err != nil {
		return err
	}
	if len(c.PlatformRoots) == 0 || len(c.IngressAnchors) == 0 {
		return errors.New("trust bundle needs at least one platform root and one ingress anchor")
	}
	for _, r := range append(append([]*x509.Certificate{}, c.PlatformRoots...), c.IngressAnchors...) {
		if !r.BasicConstraintsValid || !r.IsCA {
			return fmt.Errorf("trust anchor %q is not a CA certificate", r.Subject.CommonName)
		}
	}
	anchorsAreRoots := true
	for _, a := range c.IngressAnchors {
		anchorsAreRoots = anchorsAreRoots && containsCert(c.PlatformRoots, a)
	}
	if !anchorsAreRoots && len(c.ServerIntermediates) > 0 {
		return errors.New("serverIntermediates is only allowed when the ingress anchors are the platform roots")
	}
	check := func(k Kind, list []*x509.Certificate) error {
		for _, ic := range list {
			signed := false
			for _, r := range c.PlatformRoots {
				if checkIntermediate(&CA{Kind: k, Cert: ic}, r) == nil {
					signed = true
					break
				}
			}
			if !signed {
				return fmt.Errorf("%s intermediate %q is not a %s intermediate CA under a platform root", k, ic.Subject.CommonName, k)
			}
		}
		return nil
	}
	if err := check(KindServer, c.ServerIntermediates); err != nil {
		return err
	}
	return check(KindGateway, c.GatewayIntermediates)
}

// IngressAnchorByFingerprint 返回 SPKI 指纹等于 fp 的入口信任锚。agent 入网时只有找到它才接受信任包、才发送
// 令牌（RFC 0002 §4.2 第 5 步）。
func (b TrustBundle) IngressAnchorByFingerprint(fp string) (*x509.Certificate, error) {
	want, err := NormalizeFingerprint(fp)
	if err != nil {
		return nil, err
	}
	c, err := b.Certs()
	if err != nil {
		return nil, err
	}
	for _, a := range c.IngressAnchors {
		if SPKIFingerprint(a) == want {
			return a, nil
		}
	}
	return nil, fmt.Errorf("no ingress anchor in the trust bundle matches %s", want)
}
