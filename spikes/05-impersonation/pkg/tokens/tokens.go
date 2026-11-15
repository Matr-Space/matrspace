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

// Package tokens 为各 impersonator 身份经 TokenRequest 取短期令牌并在到期前换新（RFC 0001 §9.1）。
// 原型里 agent 与网关跑在集群外，没有可绑定的 Pod，所以令牌不带绑定对象，只带 600 秒有效期。
package tokens

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	authnv1 "k8s.io/api/authentication/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// Source 维护一组 ServiceAccount 的令牌。
type Source struct {
	Client     kubernetes.Interface
	Namespace  string
	Expiration time.Duration // 申请的有效期，初值 600 秒
	RenewAhead time.Duration // 到期前多久换新，初值 2 分钟

	mu     sync.Mutex
	tokens map[string]tok
	// Requests 是累计的 TokenRequest 次数（RFC 0003 §8.7 判定标准第 2 条的“令牌维护”）。
	Requests atomic.Int64
}

type tok struct {
	value string
	exp   time.Time
}

// Token 返回 name 的有效令牌，必要时同步换新。
func (s *Source) Token(ctx context.Context, name string) (string, error) {
	s.mu.Lock()
	if s.tokens == nil {
		s.tokens = map[string]tok{}
	}
	t, ok := s.tokens[name]
	s.mu.Unlock()
	if ok && time.Until(t.exp) > s.RenewAhead {
		return t.value, nil
	}
	return s.refresh(ctx, name)
}

func (s *Source) refresh(ctx context.Context, name string) (string, error) {
	exp := int64(s.Expiration / time.Second)
	if exp == 0 {
		exp = 600
	}
	tr, err := s.Client.CoreV1().ServiceAccounts(s.Namespace).CreateToken(ctx, name, &authnv1.TokenRequest{
		Spec: authnv1.TokenRequestSpec{ExpirationSeconds: &exp},
	}, metav1.CreateOptions{})
	s.Requests.Add(1)
	if err != nil {
		return "", fmt.Errorf("为 %s/%s 取令牌：%w", s.Namespace, name, err)
	}
	s.mu.Lock()
	s.tokens[name] = tok{value: tr.Status.Token, exp: tr.Status.ExpirationTimestamp.Time}
	s.mu.Unlock()
	return tr.Status.Token, nil
}

// Maintain 在后台按到期时间换新全部已知身份，直到 ctx 结束。
func (s *Source) Maintain(ctx context.Context, names []string) {
	for _, n := range names {
		if _, err := s.Token(ctx, n); err != nil {
			fmt.Println("令牌：", err)
		}
	}
	tk := time.NewTicker(5 * time.Second)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			for _, n := range names {
				if _, err := s.Token(ctx, n); err != nil {
					fmt.Println("令牌：", err)
				}
			}
		}
	}
}
