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

// Package tokens 经 TokenRequest 为各 impersonator 身份取短期令牌，并在到期前换新（RFC 0001 §9.1），
// 有效期取接口允许的最短值 600 秒。
//
// 绑定对象：kube-apiserver 只允许把令牌绑定到以同一个 ServiceAccount 运行、且在同一命名空间的 Pod 上，
// 所以代取的 impersonator 令牌不能绑定到网关自己的 Pod（决定 R-5）。BoundPod 只用于为本 Pod 自己的
// ServiceAccount 取令牌的场合。
package tokens

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	authnv1 "k8s.io/api/authentication/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

// Identity 是一个 ServiceAccount。
type Identity struct {
	Namespace string
	Name      string
}

func (i Identity) String() string { return i.Namespace + "/" + i.Name }

// BoundPod 是令牌要绑定的 Pod；Name 为空时不绑定。
type BoundPod struct {
	Name string
	UID  types.UID
}

// Source 维护一组 ServiceAccount 的令牌。
type Source struct {
	Client kubernetes.Interface
	Pod    BoundPod
	// Expiration 是申请的有效期，默认 600 秒。
	Expiration time.Duration
	// RenewAhead 是到期前多久换新，默认 3 分钟。
	RenewAhead time.Duration

	mu     sync.Mutex
	tokens map[Identity]token
}

type token struct {
	value string
	exp   time.Time
}

// Token 返回 id 的有效令牌，必要时同步换新。
func (s *Source) Token(ctx context.Context, id Identity) (string, error) {
	renew := s.RenewAhead
	if renew == 0 {
		renew = 3 * time.Minute
	}
	s.mu.Lock()
	t, ok := s.tokens[id]
	s.mu.Unlock()
	if ok && time.Until(t.exp) > renew {
		return t.value, nil
	}
	return s.refresh(ctx, id)
}

func (s *Source) refresh(ctx context.Context, id Identity) (string, error) {
	exp := int64(s.Expiration / time.Second)
	if exp < 600 {
		exp = 600
	}
	req := &authnv1.TokenRequest{Spec: authnv1.TokenRequestSpec{ExpirationSeconds: &exp}}
	if s.Pod.Name != "" {
		req.Spec.BoundObjectRef = &authnv1.BoundObjectReference{
			Kind: "Pod", APIVersion: "v1", Name: s.Pod.Name, UID: s.Pod.UID,
		}
	}
	tr, err := s.Client.CoreV1().ServiceAccounts(id.Namespace).CreateToken(ctx, id.Name, req, metav1.CreateOptions{})
	if err != nil {
		return "", fmt.Errorf("token request for %s: %w", id, err)
	}
	s.mu.Lock()
	if s.tokens == nil {
		s.tokens = map[Identity]token{}
	}
	s.tokens[id] = token{value: tr.Status.Token, exp: tr.Status.ExpirationTimestamp.Time}
	s.mu.Unlock()
	return tr.Status.Token, nil
}

// Transport 返回一个 RoundTripper：每个请求带 id 的当前令牌，替换掉已有的 Authorization。
func (s *Source) Transport(base http.RoundTripper, id Identity) http.RoundTripper {
	return roundTripper{base: base, src: s, id: id}
}

type roundTripper struct {
	base http.RoundTripper
	src  *Source
	id   Identity
}

func (rt roundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	tok, err := rt.src.Token(r.Context(), rt.id)
	if err != nil {
		return nil, err
	}
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+tok)
	return rt.base.RoundTrip(r)
}
