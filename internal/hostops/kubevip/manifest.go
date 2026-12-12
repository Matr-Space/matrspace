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

// Package kubevip 生成控制面主机上的 kube-vip 静态 Pod 清单（RFC 0004 §9.2 KubeVIPARP、§9.3；lc §9.6）。
//
// 清单移植自验证 1 用过的 manifests/kube-vip.yaml（分支 spike/01-host-provider），按 lc §9.6 改了几处：
// VIP、网卡与镜像来自 Bootstrap/ApplyNodeConfig 操作的参数；kubeconfig 的 hostPath 用 File 类型，文件不在时
// kubelet 不会替它建一个同名目录；不开 Prometheus 端口（不在预检 N-06 的端口清单里）。
//
// 只生成文件内容，写到哪里、何时在 super-admin.conf 与 admin.conf 之间切换由 kubeadm 包（Bootstrap）与
// 主机 agent 的 ApplyNodeConfig 决定。
package kubevip

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"

	"github.com/google/go-containerregistry/pkg/name"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

// 主机上的路径与名字。
const (
	// ManifestPath 是 kube-vip 静态 Pod 清单的位置（kubelet 的 staticPodPath）。
	ManifestPath = "/etc/kubernetes/manifests/kube-vip.yaml"
	// ManifestMode 是清单的文件权限，与 kubeadm 写静态 Pod 清单的权限相同。
	ManifestMode = 0o600
	// AdminKubeconfig 是 kubeadm 写的 admin.conf。
	AdminKubeconfig = "/etc/kubernetes/admin.conf"
	// SuperAdminKubeconfig 是 kubeadm 1.29 起在首台控制面上另写的 super-admin.conf：kubeadm init 期间
	// admin.conf 的 kubeadm:cluster-admins 组还没有绑定权限，kube-vip 的选主只能先用它（RFC 0004 §9.3）。
	SuperAdminKubeconfig = "/etc/kubernetes/super-admin.conf"
	// LeaseName 是 kube-vip 控制面选主用的 Lease（kube-system 命名空间）。
	LeaseName = "plndr-cp-lock"
	// PodName 是静态 Pod 的名字；kubelet 建的镜像 Pod 名为 kube-vip-<节点名>。
	PodName = "kube-vip"
	// Repository 是 kube-vip 镜像的规范仓库。镜像经 StageArtifacts 以规范名钉住导入（lc L-4、L-26），
	// 所以操作给出的镜像必须在这个仓库里，只有 tag 或 digest 随版本元组变化。
	Repository = "ghcr.io/kube-vip/kube-vip"
	// containerKubeconfig 是容器里 kube-vip 读的 kubeconfig 路径（kube-vip 的 --k8sConfigPath 默认值）。
	containerKubeconfig = "/etc/kubernetes/admin.conf"
)

// Kubeconfig 是 kube-vip 挂载的主机 kubeconfig。
type Kubeconfig string

const (
	// SuperAdmin：首台控制面 kubeadm init 之前写入，init 成功后换成 Admin（RFC 0004 §9.3 第 1、2 步）。
	SuperAdmin Kubeconfig = "super-admin"
	// Admin：其余时候，包括其余控制面在 kubeadm join 之后写入的清单（lc L-9）。
	Admin Kubeconfig = "admin"
)

// HostPath 返回这种 kubeconfig 在主机上的路径。
func (k Kubeconfig) HostPath() (string, error) {
	switch k {
	case SuperAdmin:
		return SuperAdminKubeconfig, nil
	case Admin:
		return AdminKubeconfig, nil
	default:
		return "", fmt.Errorf("kube-vip: unknown kubeconfig %q", k)
	}
}

// Config 是一台控制面主机上 kube-vip 的参数，来自 Bootstrap 与 ApplyNodeConfig 操作的 kubeVIP
// （lc §6.6 KubeVIPConfig），也记进主机 agent 的状态文件（lc §9.2.2 State.KubeVIP）。
type Config struct {
	// Address 是 VIP，IPv4（KubeVIPARP 以 /32 宣告）。
	Address string `json:"address"`
	// Port 是 apiserver 的端口，即控制面端点的端口。
	Port int32 `json:"port"`
	// Interface 是宣告 VIP 的网卡（与节点 IP 同一个二层）。
	Interface string `json:"interface"`
	// Image 是 kube-vip 镜像的规范引用，例如 ghcr.io/kube-vip/kube-vip:v1.3.2。
	Image string `json:"image"`
}

// interfacePattern 是 Linux 网卡名：1–15 个字符（IFNAMSIZ 减结尾的 0），不含斜杠、空白与冒号。
var interfacePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,15}$`)

// Validate 检查参数。这些值会原样进清单与 kube-vip 的环境变量，主机 agent 不信任 hub 给的值，所以严格检查。
func (c Config) Validate() error {
	addr, err := netip.ParseAddr(c.Address)
	if err != nil || !addr.Is4() || addr.IsUnspecified() || addr.IsLoopback() || addr.IsMulticast() {
		return fmt.Errorf("kube-vip: address %q is not a unicast IPv4 address", c.Address)
	}
	if addr.String() != c.Address {
		return fmt.Errorf("kube-vip: address %q is not in canonical form", c.Address)
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("kube-vip: port %d is out of range", c.Port)
	}
	if !interfacePattern.MatchString(c.Interface) || c.Interface == "." || c.Interface == ".." {
		return fmt.Errorf("kube-vip: interface %q is not a valid Linux interface name", c.Interface)
	}
	if c.Image == "" {
		return errors.New("kube-vip: empty image")
	}
	ref, err := name.ParseReference(c.Image, name.StrictValidation)
	if err != nil {
		return fmt.Errorf("kube-vip: image %q is not a fully qualified reference: %w", c.Image, err)
	}
	if ref.Context().Name() != Repository {
		return fmt.Errorf("kube-vip: image %q is not in repository %s", c.Image, Repository)
	}
	return nil
}

// Endpoint 返回 kube-vip 宣告的控制面端点 <VIP>:<端口>，与 kubeadm 配置里的 controlPlaneEndpoint 对照。
// 参数不合法时返回空串（先调用 Validate）。
func (c Config) Endpoint() string {
	addr, err := netip.ParseAddr(c.Address)
	if err != nil || c.Port < 1 || c.Port > 65535 {
		return ""
	}
	return netip.AddrPortFrom(addr, uint16(c.Port)).String()
}

// Pod 返回 kube-vip 静态 Pod。
//
// 环境变量按 lc §9.6 的清单。prometheus_server 显式设为空串：kube-vip v1.3.2 的 --prometheusHTTPServer
// 默认是 :2112（cmd/kube-vip.go），不设这个变量就会在主机网络上监听 2112；显式的空串会清掉默认值
// （pkg/kubevip/config_environment.go 用 LookupEnv 读字符串变量，2026-12-12 核对 v1.3.2 源码）。空值在 YAML 里
// 只剩 name 一行（EnvVar.Value 是 omitempty），kubelet 照样把它作为值为空的变量传给容器。
func Pod(c Config, k Kubeconfig) (*corev1.Pod, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	hostPath, err := k.HostPath()
	if err != nil {
		return nil, err
	}
	fileType := corev1.HostPathFile
	env := []corev1.EnvVar{
		{Name: "vip_arp", Value: "true"},
		{Name: "port", Value: strconv.Itoa(int(c.Port))},
		{Name: "vip_nodename", ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{FieldPath: "spec.nodeName"}}},
		{Name: "vip_interface", Value: c.Interface},
		{Name: "vip_subnet", Value: "32"},
		{Name: "cp_enable", Value: "true"},
		{Name: "cp_namespace", Value: "kube-system"},
		{Name: "vip_leaderelection", Value: "true"},
		{Name: "vip_leasename", Value: LeaseName},
		{Name: "vip_leaseduration", Value: "15"},
		{Name: "vip_renewdeadline", Value: "10"},
		{Name: "vip_retryperiod", Value: "2"},
		{Name: "address", Value: c.Address},
		{Name: "prometheus_server", Value: ""},
	}
	return &corev1.Pod{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"},
		ObjectMeta: metav1.ObjectMeta{Name: PodName, Namespace: "kube-system"},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{
				Name:            PodName,
				Image:           c.Image,
				ImagePullPolicy: corev1.PullIfNotPresent,
				Args:            []string{"manager"},
				Env:             env,
				SecurityContext: &corev1.SecurityContext{
					Capabilities: &corev1.Capabilities{
						Add:  []corev1.Capability{"NET_ADMIN", "NET_RAW"},
						Drop: []corev1.Capability{"ALL"},
					},
				},
				VolumeMounts: []corev1.VolumeMount{{Name: "kubeconfig", MountPath: containerKubeconfig, ReadOnly: true}},
			}},
			// kube-vip 的 kubeconfig 指向控制面端点（VIP），选主要先连上 apiserver：容器里有 admin.conf 且 cp_enable
			// 时，kube-vip 改连 kubernetes:<端口>（v1.3.2 pkg/manager/manager.go），经 hostAliases 解析到本机的
			// apiserver（kubeadm 签的证书带 kubernetes 这个名字），不依赖它自己还没宣告的 VIP。
			HostAliases: []corev1.HostAlias{{IP: "127.0.0.1", Hostnames: []string{"kubernetes"}}},
			HostNetwork: true,
			Volumes: []corev1.Volume{{
				Name:         "kubeconfig",
				VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: hostPath, Type: &fileType}},
			}},
		},
	}, nil
}

// Manifest 返回 kube-vip 静态 Pod 清单的 YAML。同样的参数每次得到同样的字节（键按字母序）。
func Manifest(c Config, k Kubeconfig) ([]byte, error) {
	pod, err := Pod(c, k)
	if err != nil {
		return nil, err
	}
	out, err := yaml.Marshal(pod)
	if err != nil {
		return nil, fmt.Errorf("kube-vip: marshal manifest: %w", err)
	}
	return out, nil
}
