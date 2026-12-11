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

package main

import (
	"matrspace.com/matrspace/internal/gateway"
	"matrspace.com/matrspace/internal/gateway/hubproxy"
	"matrspace.com/matrspace/internal/tokens"
)

// hubProxyWiring 是 /apis/<组>/...（Handlers.APIs）：以 hub 侧 console impersonator 的身份把平台 API 组的
// 请求转给 hub apiserver（RFC 0001 §9.1、§9.2）。
//
// v0.3.0 计划 P2.3 在这里改用按通道的 hubproxy.Transport（出站头白名单、身份状态资源 403、按请求裁剪
// 组），watch 登记进长连接表。
func (h *hubDeps) hubProxyWiring() wiring {
	return wiring{name: "hubproxy", mount: h.mountHubProxy}
}

func (h *hubDeps) mountHubProxy(hs *gateway.Handlers) error {
	p, err := hubproxy.New(hubproxy.Options{
		HubConfig:    h.cfg,
		Tokens:       h.tokens,
		Impersonator: tokens.Identity{Namespace: h.opts.platformNamespace, Name: h.opts.hubImpersonator},
		Log:          h.log.WithName("hubproxy"),
	})
	if err != nil {
		return err
	}
	hs.APIs = h.authed(p)
	return nil
}
