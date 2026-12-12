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

package v1alpha1

import (
	"fmt"
	"strings"
)

// 本组对象约定的名字（计划 §12.2.3 的 X1 行）。hub 内核的包不引用本包（计划 XK25），要用这些名字
// 时在内核里另写同值的常量（X1-4a 的 internal/registration/hostref）。
const (
	// HostsNamespace 放 HostTask、主机的 hub 身份与心跳 Lease（RFC 0004 §4.1）。
	HostsNamespace = "matr-hosts"

	// BootstrapCredentialsNamespace 放 SSH 入网的凭据 Secret；SSHBootstrap.CredentialsSecretRef 只给
	// 名字，命名空间总是它（RFC 0004 §4.1、§5.4）。
	BootstrapCredentialsNamespace = "matr-host-bootstrap"

	// GPULabel 是 Host 上的 GPU 声明，值为 "true"：provider 给这样的主机的 Preflight 附加 GPU 档位
	// （计划 XK27）。用标签而不是 spec 字段，是为了不改动已经定下的 API。
	GPULabel = "hosts.matrspace.com/gpu"

	// HostIDLabel 是 provider 建 HostTask 时带的标签，值为主机 ID（生命周期规格 §8.4.5）。
	HostIDLabel = "hosts.matrspace.com/host-id"

	// EnrollmentOnlyLabel 标出“平台入网专用”的 SSH 凭据 Secret（值 "true"）：入网后 SSH 引导组件连同
	// authorized_keys 里对应的公钥一起撤销；不带它的凭据只删 Secret 并要求人工轮换（RFC 0004 §5.4）。
	EnrollmentOnlyLabel = "hosts.matrspace.com/enrollment-only"

	// HostMachineFinalizer 是 HostMachine 的终结器：删除时先按 RFC 0004 §4.4 的三条不变量清理主机。
	HostMachineFinalizer = "hostmachine.infrastructure.cluster.x-k8s.io/host"

	// ProviderIDPrefix 是本 provider 的 providerID 前缀（RFC 0004 §4.2）。
	ProviderIDPrefix = "matr-host://"
)

// ProviderIDForHost 返回主机的 providerID：matr-host://<主机 ID>。主机 ID 在重入前后不变，所以新旧
// Machine 的 providerID 相同；RFC 0004 §11.1 保证二者不同时存在。
func ProviderIDForHost(hostID string) string {
	return ProviderIDPrefix + hostID
}

// HostIDFromProviderID 从 providerID 取出主机 ID。providerID 也出现在成员集群的 Node 上，可能被
// 改写，所以解析是严格的：前缀之后必须恰好是一个小写 UUID。
func HostIDFromProviderID(providerID string) (string, error) {
	id, ok := strings.CutPrefix(providerID, ProviderIDPrefix)
	if !ok {
		return "", fmt.Errorf("providerID %q does not start with %s", providerID, ProviderIDPrefix)
	}
	if !IsHostID(id) {
		return "", fmt.Errorf("providerID %q does not name a host ID", providerID)
	}
	return id, nil
}

// IsHostID 报告 s 是不是主机 ID 的形式：小写的 8-4-4-4-12 十六进制 UUID，与 CRD 的规则一致。
func IsHostID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return false
			}
		}
	}
	return true
}
