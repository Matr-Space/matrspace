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

// Package requestid 在请求上下文里携带入口请求 ID（RFC 0001 §3.3、§4.2 第 1 步）。网关为每个入口请求
// 生成一个；下游请求 ID 是 <入口请求 ID>.<序号>，即断言的 jti 与 Audit-ID。
package requestid

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"sync/atomic"
)

type key struct{}

type state struct {
	id  string
	seq atomic.Int64
}

// New 返回一个新的入口请求 ID：16 字节随机数的十六进制。
func New() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("crypto/rand: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}

// With 把入口请求 ID 放进上下文。
func With(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, key{}, &state{id: id})
}

// From 取出入口请求 ID；没有时返回空串。
func From(ctx context.Context) string {
	if s, ok := ctx.Value(key{}).(*state); ok {
		return s.id
	}
	return ""
}

// Next 返回下一个下游请求 ID：<入口请求 ID>.<序号>，序号从 1 开始。上下文里没有入口请求 ID 时
// 新生成一个。
func Next(ctx context.Context) (rid, downstream string) {
	s, ok := ctx.Value(key{}).(*state)
	if !ok {
		id := New()
		return id, id + ".1"
	}
	return s.next()
}

// BindSeq 把入口请求的下游序号绑定成一个函数：每次调用返回下一个 (<入口请求 ID>, <入口请求 ID>.<序号>)，
// 与 Next(ctx) 共用同一个计数器，所以同一个入口请求经哪条路发出的下游请求，ID 都不重复。
//
// 给构造时绑定身份、之后拿不到入口请求 ctx 的传输层用（MCP 规格 13.2：上游的发现客户端用
// context.TODO() 发请求；hub 代理与集群代理的 Transport.For 收的 seq 就是它）。上下文里没有入口请求
// ID 时新生成一个，之后每次调用都用它（不像 Next 每次另起一个）。返回的函数可以并发调用。
func BindSeq(ctx context.Context) func() (rid, downstream string) {
	s, ok := ctx.Value(key{}).(*state)
	if !ok {
		s = &state{id: New()}
	}
	return s.next
}

func (s *state) next() (rid, downstream string) {
	return s.id, s.id + "." + strconv.FormatInt(s.seq.Add(1), 10)
}
