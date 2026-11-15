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

package adapter

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"matrspace.com/matrspace/internal/assertion"
)

// Signer 签发原型用的集群断言：声明集用 internal/assertion.Claims 与它的请求绑定，签名用
// HMAC-SHA256。这只是为了让成员路径的每个下游请求都带一枚断言；签名算法与密钥管理属于第 4 项。
type Signer struct {
	Key    []byte
	Issuer string
}

// Sign 签一枚断言。
func (s *Signer) Sign(c assertion.Claims) (string, error) {
	payload, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, s.Key)
	mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// assertionRoundTripper 为每个下游 HTTP 请求签一枚断言（RFC 0001 §6.6：每个下游请求一枚，
// 不缓存复用），请求绑定取方法、Content-Type、请求目标与请求体摘要。
type assertionRoundTripper struct {
	next   http.RoundTripper
	signer *Signer
	base   assertion.Claims
}

func (a *assertionRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	out := req.Clone(req.Context())
	digest := ""
	if req.Body != nil && req.Body != http.NoBody {
		body, err := io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		digest = assertion.BodyDigest(body)
		out.Body = io.NopCloser(bytes.NewReader(body))
		out.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
		out.ContentLength = int64(len(body))
	}
	target, err := assertion.Target(out.URL.RequestURI())
	if err != nil {
		return nil, err
	}
	now := time.Now()
	c := a.base
	c.Groups = append([]string(nil), a.base.Groups...)
	// jti 取随机值：多个网关副本（与多个 Signer）签出的断言在 agent 的去重表里不能撞上。
	c.ID = a.base.RequestID + "." + nonce()
	c.RequestHash = assertion.RequestBinding{
		Method:      out.Method,
		ContentType: out.Header.Get("Content-Type"),
		Target:      target,
		BodySHA256:  digest,
	}.Hash()
	c.IssuedAt = now.Unix()
	c.ExpiresAt = now.Add(assertion.Lifetime).Unix()
	tok, err := a.signer.Sign(c)
	if err != nil {
		return nil, err
	}
	out.Header.Set(assertion.Header, tok)
	return a.next.RoundTrip(out)
}

// Verifier 是 agent 一侧的校验，对照 RFC 0001 §6.6 的七项检查做了其中与本项相关的部分：签名、
// 格式版本、受众、有效期、请求绑定、通道与前缀、jti 去重。
type Verifier struct {
	Key  []byte
	seen sync.Map
}

var _ assertion.Verifier = (*Verifier)(nil)

// Verify 实现 assertion.Verifier。
func (v *Verifier) Verify(_ context.Context, token string, audience assertion.ClusterID, binding assertion.RequestBinding) (*assertion.Claims, error) {
	payloadB64, sigB64, ok := strings.Cut(token, ".")
	if !ok {
		return nil, errors.New("malformed assertion")
	}
	payload, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return nil, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, v.Key)
	mac.Write(payload)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return nil, errors.New("bad signature")
	}
	var c assertion.Claims
	if err := json.Unmarshal(payload, &c); err != nil {
		return nil, err
	}
	now := time.Now()
	switch {
	case c.Version != assertion.Version:
		return nil, errors.New("unknown version")
	case c.Audience != assertion.Audience(audience):
		return nil, errors.New("audience mismatch")
	case now.Unix() > c.ExpiresAt+int64(assertion.ClockSkew/time.Second):
		return nil, errors.New("expired")
	case c.ExpiresAt-c.IssuedAt > int64(assertion.MaxLifetime/time.Second):
		return nil, errors.New("lifetime too long")
	case c.RequestHash != binding.Hash():
		return nil, errors.New("request binding mismatch")
	case c.Channel != assertion.ChannelMCP && c.Channel != assertion.ChannelConsole:
		return nil, errors.New("bad channel")
	case !strings.HasPrefix(c.Subject, assertion.Prefix):
		return nil, errors.New("subject without platform prefix")
	}
	for _, g := range c.Groups {
		if !strings.HasPrefix(g, assertion.Prefix) {
			return nil, errors.New("group without platform prefix")
		}
	}
	if _, dup := v.seen.LoadOrStore(c.ID, struct{}{}); dup {
		return nil, errors.New("replayed jti")
	}
	return &c, nil
}
