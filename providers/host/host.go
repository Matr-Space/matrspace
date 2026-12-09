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

package host

import (
	"errors"
	"strings"
)

// 以下取值出自 RFC 0004（扩展名与命名空间见 §17.7，providerID 前缀见 §4.2），已定。
const (
	// ExtensionName 是集群生命周期系统扩展的名字；本 provider 是它的组件之一（RFC 0004 §17.7）。
	ExtensionName = "cluster-lifecycle"
	// Namespace 是该系统扩展在 hub 上的命名空间（RFC 0004 §17.2 第 7 步）。
	Namespace = "matr-ext-cluster-lifecycle"
	// ProviderIDPrefix 是 InfraMachine 的 spec.providerID 前缀，后接主机 ID（RFC 0004 §4.2）。
	// 主机 agent 在引导时把同一个值作为 kubelet 的 --provider-id（RFC 0004 §5.6）。
	ProviderIDPrefix = "matr-host://"
)

// ProviderID 返回主机 ID 对应的 providerID。主机 ID 在重入前后不变，所以同一台主机的新旧 Machine
// 得到相同的 providerID（RFC 0004 §4.2）。
func ProviderID(hostID string) string {
	return ProviderIDPrefix + hostID
}

// HostIDFromProviderID 从 providerID 取回主机 ID。
func HostIDFromProviderID(providerID string) (string, error) {
	id, ok := strings.CutPrefix(providerID, ProviderIDPrefix)
	if !ok || id == "" || strings.Contains(id, "/") {
		return "", errors.New("host: not a host provider ID: " + providerID)
	}
	return id, nil
}
