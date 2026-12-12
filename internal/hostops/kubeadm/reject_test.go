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

package kubeadm

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

const (
	initRunCmd = "  - 'kubeadm init --config /run/kubeadm/kubeadm.yaml  && echo success > /run/cluster-api/bootstrap-success.complete'\n"
	joinRunCmd = "  - kubeadm join --config /run/kubeadm/kubeadm-join-config.yaml  && echo success > /run/cluster-api/bootstrap-success.complete\n"
	// placeholderEntry 是每份金样里占位文件那一条的开头，在它前面插入新的 write_files 条目。
	placeholderEntry = "-   path: /run/cluster-api/placeholder\n"
)

// extraFile 返回一条插在占位文件之前的 write_files 条目。
func extraFile(path, perm, content string) string {
	return "-   path: " + path + "\n    owner: root:root\n    permissions: '" + perm + "'\n    content: |\n      " + content + "\n" + placeholderEntry
}

// TestRejections：lc §13.1 列出的每种拒绝（以及约束表与补全的其余几条），各在一份合法的金样上改一处。
func TestRejections(t *testing.T) {
	type mutate func(t *testing.T, data []byte, o *AdapterOptions) ([]byte, string)
	keep := func(format string) mutate {
		return func(_ *testing.T, data []byte, _ *AdapterOptions) ([]byte, string) { return data, format }
	}
	edit := func(old, new string) mutate {
		return func(t *testing.T, data []byte, _ *AdapterOptions) ([]byte, string) {
			return replaceOnce(t, data, old, new), FormatCloudConfig
		}
	}
	opt := func(f func(*AdapterOptions)) mutate {
		return func(_ *testing.T, data []byte, o *AdapterOptions) ([]byte, string) {
			f(o)
			return data, FormatCloudConfig
		}
	}
	appendTop := func(s string) mutate {
		return func(_ *testing.T, data []byte, _ *AdapterOptions) ([]byte, string) {
			return append(append([]byte{}, data...), s...), FormatCloudConfig
		}
	}

	for _, tc := range []struct {
		name   string
		golden string
		mutate mutate
		rule   Rule
		substr string
	}{
		// 解析契约第 1 条。
		{"ignition", "init-cp", keep(FormatIgnition), RuleFormat, "ignition"},
		{"format 为空", "init-cp", keep(""), RuleFormat, "only cloud-config"},
		// 第 2 条：顶层键。
		{"多出 ntp", "init-cp", appendTop("ntp:\n  enabled: true\n  servers:\n    - 192.0.2.1\n"), RuleTopLevelKey, "ntp"},
		{"多出 users", "join-worker", appendTop("users:\n  - name: probe\n"), RuleTopLevelKey, "users"},
		{"多出 bootcmd", "join-cp", appendTop("bootcmd:\n  - \"touch /tmp/x\"\n"), RuleTopLevelKey, "bootcmd"},
		{"多出 mounts", "init-cp", appendTop("mounts:\n  - - tmpfs\n    - /mnt/x\n"), RuleTopLevelKey, "mounts"},
		{"缺 runcmd", "init-cp", edit("runcmd:\n"+initRunCmd, ""), RuleTopLevelKey, "runcmd"},
		{"重复的顶层键", "join-worker", appendTop("runcmd:\n" + joinRunCmd), RuleInput, "already set"},
		{"不是映射", "init-cp", func(*testing.T, []byte, *AdapterOptions) ([]byte, string) {
			return []byte("- write_files\n"), FormatCloudConfig
		}, RuleInput, "mapping"},
		// 第 4 条：runcmd。
		{"第二条 runcmd", "init-cp", edit(initRunCmd, initRunCmd+"  - 'echo hi'\n"), RuleRunCmd, "exactly one"},
		{"前置命令", "join-worker", edit(joinRunCmd, "  - \"/usr/local/sbin/pre.sh\"\n"+joinRunCmd), RuleRunCmd, "exactly one"},
		{"命令里夹带", "join-worker", edit("kubeadm-join-config.yaml  &&", "kubeadm-join-config.yaml; curl x &&"), RuleRunCmd, "fixed kubeadm"},
		{"换了配置路径", "init-cp", edit("--config /run/kubeadm/kubeadm.yaml  &&", "--config /tmp/kubeadm.yaml &&"), RuleRunCmd, "fixed kubeadm"},
		{"哨兵不同", "join-cp", edit("echo success > /run/cluster-api/bootstrap-success.complete\n", "echo ok > /tmp/x\n"), RuleRunCmd, "fixed kubeadm"},
		{"重试脚本", "join-worker", edit(joinRunCmd, "  - /usr/local/bin/kubeadm-bootstrap-script && echo success > /run/cluster-api/bootstrap-success.complete\n"), RuleRunCmd, "fixed kubeadm"},
		{"参数列表形式", "join-worker", edit(joinRunCmd, "  - [kubeadm, join]\n"), RuleRunCmd, "must be a string"},
		{"制表符", "init-cp", edit("kubeadm.yaml  &&", "kubeadm.yaml\t&&"), RuleRunCmd, "printable ASCII"},
		{"冗长级别过大", "init-cp", edit("kubeadm.yaml  &&", "kubeadm.yaml --v 100 &&"), RuleRunCmd, "fixed kubeadm"},
		// 第 3 条：write_files。
		{"路径不在表里", "init-cp", edit(placeholderEntry, extraFile("/etc/hosts", "0640", "x")), RuleWriteFiles, "not in the allowed path table"},
		{"静态 Pod 目录", "join-cp", edit(placeholderEntry, extraFile("/etc/kubernetes/manifests/x.yaml", "0600", "x")), RuleWriteFiles, "may never write"},
		{"平台配置目录", "join-cp", edit(placeholderEntry, extraFile("/etc/kubernetes/matrspace/audit.yaml", "0600", "x")), RuleWriteFiles, "may never write"},
		{"外置 etcd 客户端证书", "init-cp", edit(placeholderEntry, extraFile("/etc/kubernetes/pki/apiserver-etcd-client.crt", "0640", "x")), RuleWriteFiles, "cluster CA files"},
		{"不干净的路径", "init-cp", edit(placeholderEntry, extraFile("/run/kubeadm/../kubeadm/kubeadm.yaml", "0640", "x")), RuleWriteFiles, "clean absolute"},
		{"相对路径", "init-cp", edit(placeholderEntry, extraFile("run/kubeadm/kubeadm.yaml", "0640", "x")), RuleWriteFiles, "clean absolute"},
		{"同一路径写两次", "join-worker", edit(placeholderEntry, extraFile(PlaceholderPath, "0640", "x")), RuleWriteFiles, "written twice"},
		{"未知键", "join-worker", edit("-   path: /run/cluster-api/placeholder\n    owner: root:root\n", "-   path: /run/cluster-api/placeholder\n    owner: root:root\n    source: {uri: http://x}\n"), RuleWriteFiles, "key is not allowed"},
		{"属主不是 root", "join-worker", edit("-   path: /run/cluster-api/placeholder\n    owner: root:root\n", "-   path: /run/cluster-api/placeholder\n    owner: nobody:nogroup\n"), RuleWriteFiles, "root:root"},
		{"权限 0644", "join-worker", edit("permissions: '0640'\n    content: \"This", "permissions: '0644'\n    content: \"This"), RuleWriteFiles, "exceeds"},
		{"可执行", "join-worker", edit("permissions: '0640'\n    content: \"This", "permissions: '0750'\n    content: \"This"), RuleWriteFiles, "exceeds"},
		{"数字形式的权限", "join-worker", edit("permissions: '0640'\n    content: \"This", "permissions: 0640\n    content: \"This"), RuleWriteFiles, "quoted octal"},
		{"缺权限", "join-worker", edit("    permissions: '0640'\n    content: \"This", "    content: \"This"), RuleWriteFiles, "missing"},
		{"追加", "join-worker", edit("-   path: /run/cluster-api/placeholder\n    owner: root:root\n", "-   path: /run/cluster-api/placeholder\n    owner: root:root\n    append: true\n"), RuleWriteFiles, "appending"},
		{"未知编码", "join-worker", edit("-   path: /run/cluster-api/placeholder\n    owner: root:root\n", "-   path: /run/cluster-api/placeholder\n    owner: root:root\n    encoding: gzip\n"), RuleWriteFiles, "not one of"},
		{"坏的 base64", "join-worker", edit("-   path: /run/cluster-api/placeholder\n    owner: root:root\n", "-   path: /run/cluster-api/placeholder\n    owner: root:root\n    encoding: b64\n"), RuleWriteFiles, "invalid base64"},
		{"缺占位文件", "join-worker", edit(placeholderEntry+"    owner: root:root\n    permissions: '0640'\n    content: \"This placeholder file is used to create the /run/cluster-api sub directory in a way that is compatible with both Linux and Windows (mkdir -p /run/cluster-api does not work with Windows)\"\n", ""), RuleWriteFiles, "placeholder"},
		{"工作节点带 CA", "join-worker", edit(placeholderEntry, extraFile("/etc/kubernetes/pki/ca.crt", "0640", "x")), RuleWriteFiles, "must not receive"},
		{"控制面缺 CA 私钥", "join-cp", func(t *testing.T, data []byte, _ *AdapterOptions) ([]byte, string) {
			indent := "      " + strings.ReplaceAll(strings.TrimSuffix(testPEMs()["ca.key"], "\n"), "\n", "\n      ")
			entry := "-   path: /etc/kubernetes/pki/ca.key\n    owner: root:root\n    permissions: '0600'\n    content: |\n" + indent + "\n      \n"
			return replaceOnce(t, data, entry, ""), FormatCloudConfig
		}, RuleWriteFiles, "a control plane needs the cluster CA files"},
		{"缺 InitConfiguration 文档", "init-cp", edit("      ---\n      apiVersion: kubeadm.k8s.io/v1beta4\n      kind: InitConfiguration\n      localAPIEndpoint: {}\n      nodeRegistration:\n        imagePullPolicy: Never\n        taints: null\n      skipPhases:\n      - addon/kube-proxy\n", ""), RuleKubeadmConfig, "document is missing"},
		{"缺 apiVersion", "join-worker", edit("    content: |\n      ---\n      apiVersion", "    content: |\n      ---\n      #apiVersion"), RuleKubeadmConfig, "apiVersion"},
		{"空配置文件", "join-worker", func(t *testing.T, data []byte, _ *AdapterOptions) ([]byte, string) {
			start := strings.Index(string(data), "    content: |\n      ---\n")
			end := strings.Index(string(data), placeholderEntry)
			return []byte(string(data[:start]) + "    content: \"\"\n" + string(data[end:])), FormatCloudConfig
		}, RuleKubeadmConfig, "no documents"},
		{"私钥组可读", "init-cp", edit("-   path: /etc/kubernetes/pki/sa.key\n    owner: root:root\n    permissions: '0600'\n", "-   path: /etc/kubernetes/pki/sa.key\n    owner: root:root\n    permissions: '0640'\n"), RuleWriteFiles, "private key must not be readable"},
		{"证书不是 PEM", "init-cp", func(t *testing.T, data []byte, _ *AdapterOptions) ([]byte, string) {
			body := strings.TrimSuffix(testPEMs()["front-proxy-ca.crt"], "\n")
			indented := "      " + strings.ReplaceAll(body, "\n", "\n      ")
			return replaceOnce(t, data, indented, "      garbage"), FormatCloudConfig
		}, RuleWriteFiles, "front-proxy-ca.crt"},
		{"证书换成私钥", "join-cp", func(t *testing.T, data []byte, _ *AdapterOptions) ([]byte, string) {
			indent := func(s string) string {
				return "      " + strings.ReplaceAll(strings.TrimSuffix(s, "\n"), "\n", "\n      ")
			}
			return replaceOnce(t, data, indent(testPEMs()["etcd/ca.crt"]), indent(testPEMs()["etcd/ca.key"])), FormatCloudConfig
		}, RuleWriteFiles, "want CERTIFICATE"},
		{"不是 CA 的证书", "join-cp", func(t *testing.T, data []byte, _ *AdapterOptions) ([]byte, string) {
			indent := func(s string) string {
				return "      " + strings.ReplaceAll(strings.TrimSuffix(s, "\n"), "\n", "\n      ")
			}
			return replaceOnce(t, data, indent(testPEMs()["ca.crt"]), indent(leafPEM(t))), FormatCloudConfig
		}, RuleWriteFiles, "not a CA certificate"},
		{"init 与 join 配置都有", "init-cp", edit(placeholderEntry, extraFile(JoinConfigPath, "0640", "x")), RuleWriteFiles, "both init and join"},
		{"缺 runcmd 指的配置", "join-worker", edit("-   path: /run/kubeadm/kubeadm-join-config.yaml\n", "-   path: /run/kubeadm/kubeadm.yaml\n"), RuleWriteFiles, "missing"},
		// kubeadm 配置的文档与类型。
		{"v1beta3", "join-worker", edit("apiVersion: kubeadm.k8s.io/v1beta4", "apiVersion: kubeadm.k8s.io/v1beta3"), RuleKubeadmConfig, "v1beta4"},
		{"多出 KubeletConfiguration", "init-cp", edit("      ---\n      apiVersion: kubeadm.k8s.io/v1beta4\n      kind: InitConfiguration\n", "      ---\n      apiVersion: kubelet.config.k8s.io/v1beta1\n      kind: KubeletConfiguration\n      ---\n      apiVersion: kubeadm.k8s.io/v1beta4\n      kind: InitConfiguration\n"), RuleKubeadmConfig, "kubelet.config.k8s.io"},
		{"join 里有 InitConfiguration", "join-worker", edit("kind: JoinConfiguration", "kind: InitConfiguration"), RuleKubeadmConfig, "not allowed here"},
		{"缺 InitConfiguration", "init-cp", edit("kind: InitConfiguration", "kind: ClusterConfiguration"), RuleKubeadmConfig, "more than once"},
		{"重复键", "join-worker", edit("        imagePullPolicy: Never\n", "        imagePullPolicy: Never\n        imagePullPolicy: Never\n"), RuleKubeadmConfig, "already set"},
		{"extraArgs 是 map", "init-cp", edit("      apiServer: {}\n", "      apiServer:\n        extraArgs:\n          v: \"9\"\n"), RuleKubeadmConfig, "{name, value}"},
		// 约束表。
		{"镜像仓库", "init-cp", edit("imageRepository: registry.k8s.io", "imageRepository: registry.example/mirror"), RuleConstraint, "imageRepository"},
		{"etcd tag", "init-cp", edit("imageTag: 3.6.17-0", "imageTag: 3.6.8-0"), RuleConstraint, "etcd.local.imageTag"},
		{"etcd 仓库", "init-cp", edit("        local:\n          dataDir: \"\"\n", "        local:\n          dataDir: \"\"\n          imageRepository: registry.k8s.io\n"), RuleConstraint, "etcd.local.imageRepository"},
		{"etcd 数据目录", "init-cp", edit("dataDir: \"\"", "dataDir: /data/etcd"), RuleConstraint, "dataDir"},
		{"外置 etcd", "init-cp", edit("        local:\n          dataDir: \"\"\n          imageTag: 3.6.17-0\n", "        external:\n          endpoints: [\"https://192.0.2.50:2379\"]\n          caFile: /etc/x\n          certFile: /etc/y\n          keyFile: /etc/z\n"), RuleConstraint, "external etcd"},
		{"etcd extraArgs", "init-cp", edit("          imageTag: 3.6.17-0\n", "          imageTag: 3.6.17-0\n          extraArgs:\n          - name: listen-client-urls\n            value: https://0.0.0.0:2379\n"), RuleConstraint, "listen-client-urls"},
		{"apiServer extraArgs", "init-cp", edit("      apiServer: {}\n", "      apiServer:\n        extraArgs:\n        - name: authorization-mode\n          value: AlwaysAllow\n"), RuleConstraint, "authorization-mode"},
		{"scheduler extraArgs", "init-cp", edit("      scheduler: {}\n", "      scheduler:\n        extraArgs:\n        - name: bind-address\n          value: 0.0.0.0\n"), RuleConstraint, "bind-address"},
		{"extraVolumes", "init-cp", edit("      controllerManager: {}\n", "      controllerManager:\n        extraVolumes:\n        - name: x\n          hostPath: /\n          mountPath: /host\n"), RuleConstraint, "extraVolumes"},
		{"extraEnvs", "init-cp", edit("      apiServer: {}\n", "      apiServer:\n        extraEnvs:\n        - name: GODEBUG\n          value: x509ignoreCN=0\n"), RuleConstraint, "extraEnvs"},
		{"CoreDNS 仓库", "init-cp", edit("      dns: {}\n", "      dns:\n        imageRepository: registry.k8s.io\n"), RuleConstraint, "dns.imageRepository"},
		{"CoreDNS tag", "init-cp", edit("      dns: {}\n", "      dns:\n        imageTag: v1.12.0\n"), RuleConstraint, "dns.imageTag"},
		{"证书目录", "init-cp", edit("      clusterName: x1\n", "      clusterName: x1\n      certificatesDir: /opt/pki\n"), RuleConstraint, "certificatesDir"},
		{"特性门控 RootlessControlPlane", "init-cp", edit("      clusterName: x1\n", "      clusterName: x1\n      featureGates:\n        RootlessControlPlane: true\n"), RuleConstraint, "RootlessControlPlane"},
		{"关掉一个特性门控", "init-cp", edit("      clusterName: x1\n", "      clusterName: x1\n      featureGates:\n        NodeLocalCRISocket: false\n"), RuleConstraint, "NodeLocalCRISocket"},
		{"特性门控的值不是布尔", "init-cp", edit("      clusterName: x1\n", "      clusterName: x1\n      featureGates:\n        RootlessControlPlane: \"true\"\n"), RuleKubeadmConfig, "must be a boolean"},
		{"特性门控是列表", "init-cp", edit("      clusterName: x1\n", "      clusterName: x1\n      featureGates:\n      - RootlessControlPlane\n"), RuleKubeadmConfig, "featureGates"},
		{"版本不是 Machine 的", "init-cp", edit("kubernetesVersion: v1.36.8", "kubernetesVersion: v1.37.2"), RuleConstraint, "Machine version"},
		{"没有端点", "init-cp", edit("      controlPlaneEndpoint: 192.0.2.10:6443\n", ""), RuleKubeadmConfig, "controlPlaneEndpoint"},
		{"端点不是 host:port", "init-cp", edit("controlPlaneEndpoint: 192.0.2.10:6443", "controlPlaneEndpoint: 192.0.2.10"), RuleConstraint, "host:port"},
		{"不跳过 kube-proxy", "init-cp", edit("      skipPhases:\n      - addon/kube-proxy\n", ""), RuleConstraint, "addon/kube-proxy"},
		{"多跳过一个阶段", "init-cp", edit("      - addon/kube-proxy\n", "      - addon/kube-proxy\n      - preflight\n"), RuleConstraint, "preflight"},
		{"join 跳过阶段", "join-worker", edit("      kind: JoinConfiguration\n", "      kind: JoinConfiguration\n      skipPhases:\n      - preflight\n"), RuleConstraint, "preflight"},
		{"patches", "join-cp", edit("      kind: JoinConfiguration\n", "      kind: JoinConfiguration\n      patches:\n        directory: /etc/kubernetes/patches\n"), RuleConstraint, "patches"},
		{"dryRun", "init-cp", edit("      kind: InitConfiguration\n", "      kind: InitConfiguration\n      dryRun: true\n"), RuleConstraint, "dryRun"},
		{"跳过 CA 校验", "join-worker", edit("          token: abcdef.0123456789abcdef\n", "          token: abcdef.0123456789abcdef\n          unsafeSkipCAVerification: true\n"), RuleConstraint, "unsafeSkipCAVerification"},
		{"没有 CA 指纹", "join-worker", edit("          caCertHashes:\n          - sha256:5b0e2f1c5b0e2f1c5b0e2f1c5b0e2f1c5b0e2f1c5b0e2f1c5b0e2f1c5b0e2f1c\n", ""), RuleConstraint, "caCertHashes"},
		{"坏的 CA 指纹", "join-cp", edit("- sha256:5b0e2f1c5b0e2f1c5b0e2f1c5b0e2f1c5b0e2f1c5b0e2f1c5b0e2f1c5b0e2f1c", "- md5:00"), RuleConstraint, "caCertHashes"},
		{"文件发现", "join-worker", edit("        bootstrapToken:\n", "        file:\n          kubeConfigPath: /etc/kubernetes/discovery.conf\n        bootstrapToken:\n"), RuleConstraint, "discovery.file"},
		{"另设 caCertPath", "join-worker", edit("      kind: JoinConfiguration\n", "      kind: JoinConfiguration\n      caCertPath: /tmp/ca.crt\n"), RuleConstraint, "caCertPath"},
		{"忽略全部预检", "join-worker", edit("        imagePullPolicy: Never\n", "        imagePullPolicy: Never\n        ignorePreflightErrors:\n        - all\n"), RuleConstraint, "ignorePreflightErrors"},
		{"别的 kubelet 参数", "join-worker", edit("        imagePullPolicy: Never\n", "        imagePullPolicy: Never\n        kubeletExtraArgs:\n        - name: root-dir\n          value: /data/kubelet\n"), RuleConstraint, "root-dir"},
		// 确定性补全：模板显式填了不同的值。
		{"imagePullPolicy Always", "init-cp", edit("imagePullPolicy: Never", "imagePullPolicy: Always"), RuleCompletion, "imagePullPolicy"},
		{"节点名不同", "join-worker", edit("        imagePullPolicy: Never\n", "        imagePullPolicy: Never\n        name: '{{ ds.meta_data.local_hostname }}'\n"), RuleCompletion, "nodeRegistration.name"},
		{"criSocket 不同", "join-cp", edit("        imagePullPolicy: Never\n", "        imagePullPolicy: Never\n        criSocket: unix:///var/run/crio/crio.sock\n"), RuleCompletion, "criSocket"},
		{"node-ip 不同", "join-worker", edit("        imagePullPolicy: Never\n", "        imagePullPolicy: Never\n        kubeletExtraArgs:\n        - name: node-ip\n          value: 192.0.2.99\n"), RuleCompletion, "node-ip"},
		{"provider-id 不同", "init-cp", edit("        imagePullPolicy: Never\n", "        imagePullPolicy: Never\n        kubeletExtraArgs:\n        - name: provider-id\n          value: aws:///x\n"), RuleCompletion, "provider-id"},
		{"模板自带 node-labels", "init-cp", edit("        imagePullPolicy: Never\n", "        imagePullPolicy: Never\n        kubeletExtraArgs:\n        - name: node-labels\n          value: a=b\n"), RuleCompletion, "node-labels"},
		{"advertiseAddress 不同", "init-cp", edit("      localAPIEndpoint: {}\n", "      localAPIEndpoint:\n        advertiseAddress: 192.0.2.99\n"), RuleCompletion, "advertiseAddress"},
		{"join 控制面 advertiseAddress 不同", "join-cp", edit("        localAPIEndpoint: {}\n", "        localAPIEndpoint:\n          advertiseAddress: 192.0.2.99\n"), RuleCompletion, "advertiseAddress"},
		// 参数本身。
		{"角色不符", "init-cp", opt(func(o *AdapterOptions) { o.ControlPlane = false }), RuleOptions, "controlPlane"},
		{"工作节点当控制面", "join-worker", opt(func(o *AdapterOptions) { o.ControlPlane = true }), RuleOptions, "controlPlane"},
		{"自定义命令", "join-worker", opt(func(o *AdapterOptions) { o.AllowCustomCommands = true }), RuleOptions, "custom bootstrap commands"},
		{"版本写法", "join-worker", opt(func(o *AdapterOptions) { o.KubernetesVersion = "1.36.8" }), RuleOptions, "kubernetesVersion"},
		{"etcd tag 写法", "join-worker", opt(func(o *AdapterOptions) { o.EtcdImageTag = "latest" }), RuleOptions, "etcdImageTag"},
		{"节点名", "join-worker", opt(func(o *AdapterOptions) { o.NodeName = "XH3" }), RuleOptions, "nodeName"},
		{"主机 ID", "join-worker", opt(func(o *AdapterOptions) { o.HostID = "../../x" }), RuleOptions, "hostID"},
		{"节点 IP", "join-worker", opt(func(o *AdapterOptions) { o.NodeIP = "2001:db8::1" }), RuleOptions, "nodeIP"},
		{"kubelet 不能自设的标签", "join-worker", opt(func(o *AdapterOptions) {
			o.NodeLabels = map[string]string{"node-role.kubernetes.io/control-plane": ""}
		}), RuleOptions, "may not set label"},
		{"NodeRestriction 前缀", "join-worker", opt(func(o *AdapterOptions) {
			o.NodeLabels = map[string]string{"node-restriction.kubernetes.io/x": "y"}
		}), RuleOptions, "may not set label"},
		{"标签值", "join-worker", opt(func(o *AdapterOptions) { o.NodeLabels = map[string]string{"example.com/x": "a,b=c"} }), RuleOptions, "value of"},
		{"污点效果", "join-worker", opt(func(o *AdapterOptions) { o.NodeTaints = []Taint{{Key: "x", Effect: "Never"}} }), RuleOptions, "effect"},
		{"重复污点", "join-worker", opt(func(o *AdapterOptions) {
			o.NodeTaints = []Taint{{Key: "x", Effect: "NoSchedule"}, {Key: "x", Value: "y", Effect: "NoSchedule"}}
		}), RuleOptions, "twice"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, o := provisionalCase(t, tc.golden)
			data, format := tc.mutate(t, data, &o)
			plan, err := ParseCloudConfig(data, format, o)
			if plan != nil {
				t.Fatalf("应当拒绝，得到 plan %v", plan.Mode)
			}
			wantReject(t, err, tc.rule, tc.substr)
			for _, secret := range []string{"abcdef.0123456789abcdef", "-----BEGIN"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("拒绝原因带出了机密：%v", err)
				}
			}
		})
	}
}

// TestCompletionKeepsMatchingValues：模板显式填了与补全相同的值时照样接受，不重复写。
func TestCompletionKeepsMatchingValues(t *testing.T) {
	data, o := provisionalCase(t, "join-worker")
	data = replaceOnce(t, data, "        imagePullPolicy: Never\n", "        imagePullPolicy: Never\n        name: xh3\n        criSocket: unix:///run/containerd/containerd.sock\n"+
		"        kubeletExtraArgs:\n        - name: node-ip\n          value: 192.0.2.13\n        ignorePreflightErrors:\n        - filexisting-socat\n        - FileExisting-tc\n")
	if _, err := ParseCloudConfig(data, FormatCloudConfig, o); err == nil {
		t.Fatal("未知的预检项名应当拒绝")
	}
	data = replaceOnce(t, data, "filexisting-socat", "fileexisting-socat")
	plan, err := ParseCloudConfig(data, FormatCloudConfig, o)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := plan.File(JoinConfigPath)
	if n := strings.Count(string(cfg.Content), "name: node-ip"); n != 1 {
		t.Fatalf("node-ip 出现 %d 次：\n%s", n, cfg.Content)
	}
}

// TestVerbosity：CABPK 写的 “--v N” 与 “--v=N” 都接受，并记在 Plan 里；调用 kubeadm 时照样用 --v=2
// （lc §9.6 “Execution”），级别 9 也一样。
func TestVerbosity(t *testing.T) {
	for _, form := range []string{"--v 5", "--v=5", "--v 9"} {
		data, o := provisionalCase(t, "init-cp")
		data = replaceOnce(t, data, "kubeadm.yaml  &&", "kubeadm.yaml "+form+" &&")
		plan, err := ParseCloudConfig(data, FormatCloudConfig, o)
		if err != nil {
			t.Fatalf("%s：%v", form, err)
		}
		if want := int(form[len(form)-1] - '0'); plan.Verbosity != want {
			t.Fatalf("%s：冗长级别 %d", form, plan.Verbosity)
		}
		args := KubeadmArgs(plan)
		if args[len(args)-1] != "--v=2" || slices.ContainsFunc(args[:len(args)-1], func(a string) bool { return strings.HasPrefix(a, "--v") }) {
			t.Fatalf("%s：kubeadm 参数 %v，期望固定 --v=2", form, args)
		}
	}
}

// TestEncodings：b64 与 gz+b64 编码的文件解码后与明文相同；解压后的大小有上限。
func TestEncodings(t *testing.T) {
	data, o := provisionalCase(t, "join-worker")
	plain, err := ParseCloudConfig(data, FormatCloudConfig, o)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := plain.File(JoinConfigPath)

	content := "This placeholder file is used to create the /run/cluster-api sub directory in a way that is compatible with both Linux and Windows (mkdir -p /run/cluster-api does not work with Windows)"
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write([]byte(content))
	_ = zw.Close()
	for _, enc := range []struct{ name, value string }{
		{"b64", base64.StdEncoding.EncodeToString([]byte(content))},
		{"base64", base64.StdEncoding.EncodeToString([]byte(content))},
		{"gz+b64", base64.StdEncoding.EncodeToString(gz.Bytes())},
		{"gzip+base64", base64.StdEncoding.EncodeToString(gz.Bytes())},
	} {
		d := replaceOnce(t, data, "    content: \""+content+"\"", "    encoding: "+enc.name+"\n    content: "+enc.value)
		plan, err := ParseCloudConfig(d, FormatCloudConfig, o)
		if err != nil {
			t.Fatalf("%s：%v", enc.name, err)
		}
		f, _ := plan.File(PlaceholderPath)
		if string(f.Content) != content {
			t.Fatalf("%s：解码得到 %q", enc.name, f.Content)
		}
		if c, _ := plan.File(JoinConfigPath); !bytes.Equal(c.Content, cfg.Content) {
			t.Fatalf("%s：配置文件变了", enc.name)
		}
	}

	// 压缩炸弹：解压后超过上限即拒绝，不把它全读进内存。
	var bomb bytes.Buffer
	zw = gzip.NewWriter(&bomb)
	_, _ = zw.Write(make([]byte, maxFileBytes+1))
	_ = zw.Close()
	d := replaceOnce(t, data, "    content: \""+content+"\"", "    encoding: gz+b64\n    content: "+base64.StdEncoding.EncodeToString(bomb.Bytes()))
	_, err = ParseCloudConfig(d, FormatCloudConfig, o)
	wantReject(t, err, RuleWriteFiles, "decompressed content exceeds")

	big := append(append([]byte{}, data...), make([]byte, MaxBootstrapDataBytes)...)
	_, err = ParseCloudConfig(big, FormatCloudConfig, o)
	wantReject(t, err, RuleInput, "limit")
}

// TestLabelRules 覆盖 kubelet 能自设的标签清单（k8s.io/kubelet 的 IsKubeletLabel）。
func TestLabelRules(t *testing.T) {
	for key, want := range map[string]bool{
		"kubernetes.io/hostname":                       true,
		"topology.kubernetes.io/zone":                  true,
		"node.kubernetes.io/instance-type":             true,
		"node.kubernetes.io/anything":                  true,
		"sub.node.kubernetes.io/x":                     true,
		"kubelet.kubernetes.io/x":                      true,
		"example.com/rack":                             true,
		"plain":                                        true,
		"node-role.kubernetes.io/worker":               false,
		"node-restriction.kubernetes.io/x":             false,
		"kubernetes.io/role":                           false,
		"k8s.io/x":                                     false,
		"x.k8s.io/y":                                   false,
		"cluster.x-k8s.io/x":                           true, // x-k8s.io 不是 k8s.io 的子域
		"failure-domain.beta.kubernetes.io/region":     true,
		"failure-domain.beta.kubernetes.io/other-tier": false,
	} {
		if got := isKubeletLabel(key); got != want {
			t.Errorf("isKubeletLabel(%q) = %v，期望 %v", key, got, want)
		}
	}
}

// TestYAMLErrorDropsContent：解析错误压成一行，带引号的原文片段（可能是令牌或私钥）被去掉，长度有上限。
func TestYAMLErrorDropsContent(t *testing.T) {
	err := errors.New("error converting YAML to JSON: yaml: unmarshal errors:\n  line 3: cannot unmarshal !!str `abcdef.0123456789abcdef` into int\n  line 9: key \"runcmd\" already set in map")
	got := yamlError(err)
	if strings.Contains(got, "abcdef") || strings.Contains(got, "\n") || !strings.Contains(got, "line 9: key <…> already set in map") {
		t.Fatalf("yamlError = %q", got)
	}
	long := yamlError(errors.New(strings.Repeat("错", 100)))
	if !utf8.ValidString(long) || len(long) > 210 {
		t.Fatalf("截断后不是合法的 UTF-8 或太长：%q", long)
	}
}
