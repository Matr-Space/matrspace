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

package remote

import (
	"net"
	"strconv"

	discoveryv1 "k8s.io/api/discovery/v1"
)

// DefaultPeerPortName 是无头 Service matr-apiserver-peers 上 peer 端口的名字。
const DefaultPeerPortName = "peer"

// PeersFromEndpointSlices 从无头 Service matr-apiserver-peers 的 EndpointSlice 算出 peer 集合（peer ID → host:port），
// 交给 Server.SetPeers（RFC 0002 §9.3“副本发现”；多集群规格 MC-07）：
//
//   - peer ID 是端点指向的 Pod 名，与各副本的 Options.ReplicaID 相同；名字等于 self 的是本副本，跳过；
//   - 只取就绪的端点（Ready 为空按就绪算，与 EndpointSlice 的约定一致），正在终止的副本不再建链路；
//   - 端口取名为 portName 的那一个；EndpointSlice 里没有这个端口时跳过整片；
//   - 没有指向 Pod 的端点跳过：认不出是不是本副本，宁可少建一条链路。
//
// 同一个 Pod 出现在多片里时取第一个地址。
func PeersFromEndpointSlices(slices []discoveryv1.EndpointSlice, self, portName string) map[string]string {
	out := map[string]string{}
	for i := range slices {
		es := &slices[i]
		var port int32
		found := false
		for _, p := range es.Ports {
			if p.Name != nil && *p.Name == portName && p.Port != nil {
				port, found = *p.Port, true
				break
			}
		}
		if !found {
			continue
		}
		for _, ep := range es.Endpoints {
			if ep.Conditions.Ready != nil && !*ep.Conditions.Ready {
				continue
			}
			if ep.Conditions.Terminating != nil && *ep.Conditions.Terminating {
				continue
			}
			if ep.TargetRef == nil || ep.TargetRef.Kind != "Pod" || ep.TargetRef.Name == "" || len(ep.Addresses) == 0 {
				continue
			}
			id := ep.TargetRef.Name
			if id == self {
				continue
			}
			if _, ok := out[id]; ok {
				continue
			}
			out[id] = net.JoinHostPort(ep.Addresses[0], strconv.Itoa(int(port)))
		}
	}
	return out
}
