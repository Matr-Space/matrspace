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
	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/assertion/jws"
	"matrspace.com/matrspace/internal/authserver"
	"matrspace.com/matrspace/internal/gateway"
	"matrspace.com/matrspace/internal/gateway/clusterproxy"
)

// clusterProxyWiring 是 /clusters/{name}/...（Handlers.Clusters）：按平台 Cluster 的缓存解析集群、签发
// 集群断言，经隧道转给该集群的 agent（RFC 0001 §5.3、§6.6）。拨号目前只有单集群模式的本地隧道
// （h.tunnel，wire_agent_local.go）。
//
// v0.3.0 计划 P2.2 在这里改用 AgentTransport（本地与远端两种实现，按集群 ID 选择，transports.go）、
// 按 ImpersonationReady 把关，并接上长连接。
func (h *hubDeps) clusterProxyWiring() wiring {
	return wiring{
		name:  "clusterproxy",
		cache: []cacheSpec{{obj: &clusterv1alpha1.Cluster{}}},
		mount: h.mountClusterProxy,
	}
}

func (h *hubDeps) mountClusterProxy(hs *gateway.Handlers) error {
	clusters := clusterproxy.New(clusterproxy.Options{
		Clusters: h.cache,
		Assertions: &authserver.ClusterAssertions{
			Issuer:   h.gw.ExternalURL,
			Signer:   &jws.Issuer{Key: h.keyring.Assertion},
			MaxBytes: h.gw.AssertionMaxBytes,
		},
		Dialer: &h.tunnel,
		Log:    h.log.WithName("clusterproxy"),
	})
	hs.Clusters = h.authed(clusters)
	return nil
}
