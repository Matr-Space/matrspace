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
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"

	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

// KubeadmAPIVersion 是唯一接受的 kubeadm 配置版本：Kubernetes 1.36 的 kubeadm 用 v1beta4，CABPK 按 Machine
// 的版本选它（MarshalClusterConfigurationForVersion）。
const KubeadmAPIVersion = "kubeadm.k8s.io/v1beta4"

// 暂定的允许清单（lc §9.6 约束表）。v0.3.0 都为空：集群模板（lc §7.6.3）不设这些字段，按 CABPK v1.15.0 的
// 源码 KCP 与 CABPK 也不往里加（InitConfiguration.skipPhases 的 addon/kube-proxy 是 lc L-25 要求的，另算）。
// X1-14 采集到真实输出（K2）后冻结；之后加任何一项都要有采集的金样（不是手写的暂定金样）证明 KCP 或 CABPK
// 确实在同一位置写它（TestAllowlistsBackedByGoldens 检查这一点）。
var (
	// allowedExtraArgs 是各组件 extraArgs 允许的参数名。apiServer 的审计与认证配置参数（§15.3）是阶段二。
	allowedExtraArgs = map[string][]string{
		"apiServer":         nil,
		"controllerManager": nil,
		"scheduler":         nil,
		"etcd":              nil,
	}
	// allowedKubeletExtraArgs 是引导数据自带的 kubelet 参数里允许的名字。补全自己写的四个参数
	// （completionKubeletArgs）另算：引导数据带了它们，就必须与补全的值相同。
	allowedKubeletExtraArgs []string
	// allowedInitSkipPhases 是 InitConfiguration.skipPhases 允许的阶段：只有 kube-proxy（Cilium 替代它）。
	allowedInitSkipPhases = []string{KubeProxyPhase}
	// allowedJoinSkipPhases 是 JoinConfiguration.skipPhases 允许的阶段：没有。
	allowedJoinSkipPhases []string
	// allowedFeatureGates 是 ClusterConfiguration.featureGates 允许的门控名。kubeadm 的特性门控能改它对主机
	// 做的事：1.36 仍有的 alpha 门控 RootlessControlPlane 会让 kubeadm 改 /etc/passwd 与 /etc/group 建系统用户、
	// 改 PKI 与 etcd 文件的属主，这些既不在安装清单里，也不在 RFC 0004 §11.2 的清理白名单里。Cluster API 按
	// 版本写过 ControlPlaneKubeletLocalMode，1.36 起不再写（门控在 1.36 移除，RFC 0004 附录 A 第 5 条；验证 1
	// 报告 §11.5 看到的差异），所以 v0.3.0 为空。
	allowedFeatureGates []string
)

// completionKubeletArgs 是确定性补全写进 kubeletExtraArgs 的参数，按写入顺序。
var completionKubeletArgs = []string{"node-ip", "provider-id", "node-labels", "register-with-taints"}

// obj 是解析成通用结构的一个 YAML 对象。kubeadm 配置按通用结构处理（lc §9.6 “parsed as unstructured”），
// 不引入 kubeadm 的 Go 类型：主机 agent 只需要认识它要检查与补全的字段。
type obj = map[string]any

var caCertHashPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// completeConfig 解析 kubeadm 配置文件，按约束表检查，做确定性补全，返回补全后的内容、模式与端点。
func completeConfig(cmdMode Mode, raw []byte, o AdapterOptions) ([]byte, Mode, string, error) {
	docs, err := parseDocs(raw)
	if err != nil {
		return nil, "", "", err
	}
	allowed := []string{"JoinConfiguration"}
	if cmdMode == ModeInit {
		allowed = []string{"ClusterConfiguration", "InitConfiguration"}
	}
	byKind := map[string]obj{}
	for i, d := range docs {
		field := fmt.Sprintf("document[%d]", i)
		apiVersion, _, err := stringAt(d, field+".apiVersion", "apiVersion")
		if err != nil {
			return nil, "", "", err
		}
		kind, _, err := stringAt(d, field+".kind", "kind")
		if err != nil {
			return nil, "", "", err
		}
		if apiVersion != KubeadmAPIVersion {
			return nil, "", "", reject(RuleKubeadmConfig, field+".apiVersion", "%q is not %s", apiVersion, KubeadmAPIVersion)
		}
		if !slices.Contains(allowed, kind) {
			return nil, "", "", reject(RuleKubeadmConfig, field+".kind", "%q is not allowed here (want %s)", kind, strings.Join(allowed, ", "))
		}
		if _, dup := byKind[kind]; dup {
			return nil, "", "", reject(RuleKubeadmConfig, kind, "appears more than once")
		}
		byKind[kind] = d
	}
	for _, k := range allowed {
		if byKind[k] == nil {
			return nil, "", "", reject(RuleKubeadmConfig, k, "document is missing")
		}
	}

	if cmdMode == ModeInit {
		cc, ic := byKind["ClusterConfiguration"], byKind["InitConfiguration"]
		endpoint, err := checkClusterConfiguration(cc, o)
		if err != nil {
			return nil, "", "", err
		}
		if err := completeInit(ic, o); err != nil {
			return nil, "", "", err
		}
		out, err := marshalDocs(cc, ic)
		return out, ModeInit, endpoint, err
	}
	jc := byKind["JoinConfiguration"]
	mode, endpoint, err := completeJoin(jc, o)
	if err != nil {
		return nil, "", "", err
	}
	out, err := marshalDocs(jc)
	return out, mode, endpoint, err
}

// parseDocs 把多文档 YAML 拆开，每份严格解析（重复键即拒绝），数字保持原样。空文档跳过（CABPK 的文件以
// “---” 开头，末尾还有一行空白）。
func parseDocs(raw []byte) ([]obj, error) {
	r := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(raw)))
	var docs []obj
	for {
		b, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, reject(RuleKubeadmConfig, "", "cannot split the kubeadm configuration into documents")
		}
		var m obj
		if err := yaml.UnmarshalStrict(b, &m, func(d *json.Decoder) *json.Decoder { d.UseNumber(); return d }); err != nil {
			return nil, reject(RuleKubeadmConfig, fmt.Sprintf("document[%d]", len(docs)), "not a YAML mapping: %s", yamlError(err))
		}
		if m == nil {
			continue
		}
		docs = append(docs, m)
	}
	if len(docs) == 0 {
		return nil, reject(RuleKubeadmConfig, "", "the kubeadm configuration file has no documents")
	}
	return docs, nil
}

// checkClusterConfiguration 按约束表检查 ClusterConfiguration，返回控制面端点。它不补全任何字段。
func checkClusterConfiguration(cc obj, o AdapterOptions) (string, error) {
	const f = "ClusterConfiguration"
	version, _, err := stringAt(cc, f+".kubernetesVersion", "kubernetesVersion")
	if err != nil {
		return "", err
	}
	// 决定 H-6：主机按 Machine.spec.version 选已落盘的二进制，配置里的版本必须是同一个。
	if version != o.KubernetesVersion {
		return "", reject(RuleConstraint, f+".kubernetesVersion", "%q differs from the Machine version %q", version, o.KubernetesVersion)
	}
	endpoint, _, err := stringAt(cc, f+".controlPlaneEndpoint", "controlPlaneEndpoint")
	if err != nil {
		return "", err
	}
	// RFC 0004 §9.1：端点必填，单控制面也一样（VIP 或域名）。
	if err := checkHostPort(endpoint, f+".controlPlaneEndpoint"); err != nil {
		return "", err
	}
	// lc L-4：系统镜像以规范名导入，镜像仓库只能是规范仓库（为空时 kubeadm 的默认值就是它）。
	if err := oneOf(cc, f, "imageRepository", "", ImageRepository); err != nil {
		return "", err
	}
	// 证书目录必须是 RFC 路径表所在的目录，否则 kubeadm 会在别处另签一套 CA，清理白名单也管不到。
	if err := oneOf(cc, f, "certificatesDir", "", PKIDir); err != nil {
		return "", err
	}
	if err := checkFeatureGates(cc, f+".featureGates"); err != nil {
		return "", err
	}

	etcd, _, err := objAt(cc, f+".etcd", "etcd")
	if err != nil {
		return "", err
	}
	if v, ok := etcd["external"]; ok && v != nil {
		return "", reject(RuleConstraint, f+".etcd.external", "external etcd is not supported")
	}
	local, _, err := objAt(etcd, f+".etcd.local", "local")
	if err != nil {
		return "", err
	}
	// etcd 的镜像 tag 为空（kubeadm 默认值）或等于版本元组（RFC 0004 §8.2）；仓库不能另设，否则镜像名对不上
	// 导入的规范名。数据目录不另设：清理白名单按 /var/lib/etcd 删。
	if err := oneOf(local, f+".etcd.local", "imageTag", "", o.EtcdImageTag); err != nil {
		return "", err
	}
	if err := oneOf(local, f+".etcd.local", "imageRepository", ""); err != nil {
		return "", err
	}
	if err := oneOf(local, f+".etcd.local", "dataDir", "", EtcdDataDir); err != nil {
		return "", err
	}
	if err := checkExtraArgs(local, f+".etcd.local", allowedExtraArgs["etcd"]); err != nil {
		return "", err
	}
	if err := absent(local, f+".etcd.local", "extraEnvs"); err != nil {
		return "", err
	}

	// CoreDNS 的镜像由 kubeadm 按 imageRepository 推出（registry.k8s.io/coredns/coredns）；另设仓库或 tag
	// 都会得到一个没有导入的镜像名。
	dns, _, err := objAt(cc, f+".dns", "dns")
	if err != nil {
		return "", err
	}
	if err := oneOf(dns, f+".dns", "imageRepository", ""); err != nil {
		return "", err
	}
	if err := oneOf(dns, f+".dns", "imageTag", ""); err != nil {
		return "", err
	}

	for _, component := range []string{"apiServer", "controllerManager", "scheduler"} {
		c, _, err := objAt(cc, f+"."+component, component)
		if err != nil {
			return "", err
		}
		if err := checkExtraArgs(c, f+"."+component, allowedExtraArgs[component]); err != nil {
			return "", err
		}
		// extraVolumes 的 hostPath 只能是平台清单里的路径（RFC 0004 §5.6），v0.3.0 没有这样的路径。
		if err := absent(c, f+"."+component, "extraVolumes", "extraEnvs"); err != nil {
			return "", err
		}
	}
	return endpoint, nil
}

// completeInit 检查并补全 InitConfiguration。
func completeInit(ic obj, o AdapterOptions) error {
	const f = "InitConfiguration"
	if err := checkCommon(ic, f, allowedInitSkipPhases); err != nil {
		return err
	}
	phases, err := stringsAt(ic, f+".skipPhases", "skipPhases")
	if err != nil {
		return err
	}
	// lc L-25：不装 kube-proxy（Cilium 替代它，KCP 另带 skip-kube-proxy 注解，由 hub 准入要求）。
	if !slices.Contains(phases, KubeProxyPhase) {
		return reject(RuleConstraint, f+".skipPhases", "must contain %s", KubeProxyPhase)
	}
	ep, err := ensureObj(ic, f+".localAPIEndpoint", "localAPIEndpoint")
	if err != nil {
		return err
	}
	if err := completeString(ep, f+".localAPIEndpoint", "advertiseAddress", o.NodeIP); err != nil {
		return err
	}
	nr, err := ensureObj(ic, f+".nodeRegistration", "nodeRegistration")
	if err != nil {
		return err
	}
	// init 的污点由 kubeadm 的 mark-control-plane 阶段经 API 打上，不经 kubelet 的注册参数。
	return completeNodeRegistration(nr, f+".nodeRegistration", o, false)
}

// completeJoin 检查并补全 JoinConfiguration，返回模式与发现用的端点。
func completeJoin(jc obj, o AdapterOptions) (Mode, string, error) {
	const f = "JoinConfiguration"
	if err := checkCommon(jc, f, allowedJoinSkipPhases); err != nil {
		return "", "", err
	}
	if err := oneOf(jc, f, "caCertPath", "", PKIDir+"/ca.crt"); err != nil {
		return "", "", err
	}

	discovery, ok, err := objAt(jc, f+".discovery", "discovery")
	if err != nil {
		return "", "", err
	}
	if !ok {
		return "", "", reject(RuleKubeadmConfig, f+".discovery", "missing")
	}
	// 文件发现会让 kubeadm 读主机上任意一份 kubeconfig；CABPK 默认用令牌发现。
	if err := absent(discovery, f+".discovery", "file"); err != nil {
		return "", "", err
	}
	bt, ok, err := objAt(discovery, f+".discovery.bootstrapToken", "bootstrapToken")
	if err != nil {
		return "", "", err
	}
	if !ok {
		return "", "", reject(RuleKubeadmConfig, f+".discovery.bootstrapToken", "missing")
	}
	if token, _, err := stringAt(bt, f+".discovery.bootstrapToken.token", "token"); err != nil {
		return "", "", err
	} else if token == "" {
		return "", "", reject(RuleKubeadmConfig, f+".discovery.bootstrapToken.token", "missing")
	}
	endpoint, _, err := stringAt(bt, f+".discovery.bootstrapToken.apiServerEndpoint", "apiServerEndpoint")
	if err != nil {
		return "", "", err
	}
	if err := checkHostPort(endpoint, f+".discovery.bootstrapToken.apiServerEndpoint"); err != nil {
		return "", "", err
	}
	// 不按 CA 指纹核对就加入，等于信任网络上任何冒充端点的服务器。CABPK 总按集群 CA 算出指纹。
	if skip, ok := bt["unsafeSkipCAVerification"]; ok && skip != nil && skip != false {
		return "", "", reject(RuleConstraint, f+".discovery.bootstrapToken.unsafeSkipCAVerification", "must not be set")
	}
	hashes, err := stringsAt(bt, f+".discovery.bootstrapToken.caCertHashes", "caCertHashes")
	if err != nil {
		return "", "", err
	}
	if len(hashes) == 0 {
		return "", "", reject(RuleConstraint, f+".discovery.bootstrapToken.caCertHashes", "at least one CA certificate hash is required")
	}
	for _, h := range hashes {
		if !caCertHashPattern.MatchString(h) {
			return "", "", reject(RuleConstraint, f+".discovery.bootstrapToken.caCertHashes", "%q is not sha256:<64 hex>", h)
		}
	}

	mode := ModeJoinWorker
	cp, isCP, err := objAt(jc, f+".controlPlane", "controlPlane")
	if err != nil {
		return "", "", err
	}
	if isCP {
		mode = ModeJoinControlPlane
		ep, err := ensureObj(cp, f+".controlPlane.localAPIEndpoint", "localAPIEndpoint")
		if err != nil {
			return "", "", err
		}
		if err := completeString(ep, f+".controlPlane.localAPIEndpoint", "advertiseAddress", o.NodeIP); err != nil {
			return "", "", err
		}
	}
	nr, err := ensureObj(jc, f+".nodeRegistration", "nodeRegistration")
	if err != nil {
		return "", "", err
	}
	// 工作节点的 join 由 kubeadm 把 nodeRegistration.taints 转成 kubelet 的 --register-with-taints；控制面的
	// join 与 init 一样由 mark-control-plane 阶段打污点。
	if err := completeNodeRegistration(nr, f+".nodeRegistration", o, !isCP); err != nil {
		return "", "", err
	}
	return mode, endpoint, nil
}

// checkCommon 检查 Init 与 Join 共有的几个字段：patches 会让 kubeadm 读主机上一个目录里的补丁去改静态 Pod
// 清单，dryRun 会让引导“成功”而什么也没做，skipPhases 只许清单里的阶段。
func checkCommon(m obj, f string, allowedPhases []string) error {
	if err := absent(m, f, "patches"); err != nil {
		return err
	}
	if dry, ok := m["dryRun"]; ok && dry != nil && dry != false {
		return reject(RuleConstraint, f+".dryRun", "must not be set")
	}
	phases, err := stringsAt(m, f+".skipPhases", "skipPhases")
	if err != nil {
		return err
	}
	for _, p := range phases {
		if !slices.Contains(allowedPhases, p) {
			return reject(RuleConstraint, f+".skipPhases", "phase %q may not be skipped", p)
		}
	}
	return nil
}

// completeNodeRegistration 补全 nodeRegistration：节点名、criSocket、imagePullPolicy 与 kubelet 参数。
// registerTaintsUsingFlags 为真时（工作节点的 join），kubeadm 把 nodeRegistration.taints 作为 kubelet 的
// --register-with-taints 传入，而 kubeletExtraArgs 里同名的参数会整个覆盖它；所以补全写的 register-with-taints
// 要把这些污点（CABPK 给工作节点加的 node.cluster.x-k8s.io/uninitialized）放在前面一并带上。
func completeNodeRegistration(nr obj, f string, o AdapterOptions, registerTaintsUsingFlags bool) error {
	if err := completeString(nr, f, "name", o.NodeName); err != nil {
		return err
	}
	if err := completeString(nr, f, "criSocket", CRISocket); err != nil {
		return err
	}
	if err := completeString(nr, f, "imagePullPolicy", ImagePullPolicy); err != nil {
		return err
	}
	ignore, err := stringsAt(nr, f+".ignorePreflightErrors", "ignorePreflightErrors")
	if err != nil {
		return err
	}
	for _, e := range ignore {
		if !slices.ContainsFunc(IgnorePreflightErrors, func(s string) bool { return strings.EqualFold(s, e) }) {
			return reject(RuleConstraint, f+".ignorePreflightErrors", "%q may not be ignored", e)
		}
	}

	want := map[string]string{
		"node-ip":     o.NodeIP,
		"provider-id": ProviderIDPrefix + o.HostID,
		"node-labels": nodeLabelsArg(o.NodeLabels),
	}
	if len(o.NodeTaints) > 0 {
		var taints []string
		if registerTaintsUsingFlags {
			existing, err := taintsAt(nr, f+".taints")
			if err != nil {
				return err
			}
			taints = existing
		}
		for _, t := range o.NodeTaints {
			if s := t.String(); !slices.Contains(taints, s) {
				taints = append(taints, s)
			}
		}
		want["register-with-taints"] = strings.Join(taints, ",")
	}

	args, err := argsAt(nr, f+".kubeletExtraArgs", "kubeletExtraArgs")
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, a := range args {
		field := f + ".kubeletExtraArgs[" + a.name + "]"
		if slices.Contains(completionKubeletArgs, a.name) {
			if seen[a.name] {
				return reject(RuleCompletion, field, "is set more than once")
			}
			seen[a.name] = true
			if w := want[a.name]; w == "" || a.value != w {
				return reject(RuleCompletion, field, "is %q; the adapter sets %q and does not override an explicit value", a.value, w)
			}
			continue
		}
		if !slices.Contains(allowedKubeletExtraArgs, a.name) {
			return reject(RuleConstraint, field, "kubelet argument is not in the allowlist")
		}
	}
	for _, name := range completionKubeletArgs {
		if seen[name] || want[name] == "" {
			continue
		}
		args = append(args, arg{name: name, value: want[name]})
	}
	if len(args) > 0 {
		list := make([]any, 0, len(args))
		for _, a := range args {
			list = append(list, obj{"name": a.name, "value": a.value})
		}
		nr["kubeletExtraArgs"] = list
	}
	return nil
}

// arg 是 v1beta4 的一项参数（extraArgs、kubeletExtraArgs 都是 {name, value} 列表，同名可以重复）。
type arg struct{ name, value string }

func argsAt(m obj, field, key string) ([]arg, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return nil, nil
	}
	list, isList := v.([]any)
	if !isList {
		return nil, reject(RuleKubeadmConfig, field, "must be a list of {name, value} (kubeadm v1beta4)")
	}
	out := make([]arg, 0, len(list))
	for i, e := range list {
		item, isObj := e.(obj)
		if !isObj {
			return nil, reject(RuleKubeadmConfig, fmt.Sprintf("%s[%d]", field, i), "must be a {name, value} mapping")
		}
		name, _, err := stringAt(item, fmt.Sprintf("%s[%d].name", field, i), "name")
		if err != nil {
			return nil, err
		}
		value, _, err := stringAt(item, fmt.Sprintf("%s[%d].value", field, i), "value")
		if err != nil {
			return nil, err
		}
		if name == "" {
			return nil, reject(RuleKubeadmConfig, fmt.Sprintf("%s[%d].name", field, i), "missing")
		}
		for k := range item {
			if k != "name" && k != "value" {
				return nil, reject(RuleKubeadmConfig, fmt.Sprintf("%s[%d].%s", field, i, k), "unknown key")
			}
		}
		out = append(out, arg{name: name, value: value})
	}
	return out, nil
}

// checkExtraArgs 检查一个组件的 extraArgs：名字都在允许清单里。错误里只给名字，不给值。
func checkExtraArgs(m obj, field string, allowed []string) error {
	args, err := argsAt(m, field+".extraArgs", "extraArgs")
	if err != nil {
		return err
	}
	for _, a := range args {
		if !slices.Contains(allowed, a.name) {
			return reject(RuleConstraint, field+".extraArgs", "argument %q is not in the allowlist", a.name)
		}
	}
	return nil
}

// checkFeatureGates 检查 ClusterConfiguration.featureGates：门控名到布尔值的映射，名字都在允许清单里。
// 打开与关闭一样要在清单里：关掉一个默认开着的门控同样改变 kubeadm 的行为。
func checkFeatureGates(cc obj, field string) error {
	gates, _, err := objAt(cc, field, "featureGates")
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(gates)) {
		if _, isBool := gates[name].(bool); !isBool {
			return reject(RuleKubeadmConfig, field+"."+name, "must be a boolean")
		}
		if !slices.Contains(allowedFeatureGates, name) {
			return reject(RuleConstraint, field, "feature gate %q is not in the allowlist", name)
		}
	}
	return nil
}

// taintsAt 读 nodeRegistration.taints，返回 kubelet 的写法。null 与缺省都是没有。
func taintsAt(m obj, field string) ([]string, error) {
	v, ok := m["taints"]
	if !ok || v == nil {
		return nil, nil
	}
	list, isList := v.([]any)
	if !isList {
		return nil, reject(RuleKubeadmConfig, field, "must be a list")
	}
	var out []string
	for i, e := range list {
		item, isObj := e.(obj)
		if !isObj {
			return nil, reject(RuleKubeadmConfig, fmt.Sprintf("%s[%d]", field, i), "must be a mapping")
		}
		t := Taint{}
		var err error
		if t.Key, _, err = stringAt(item, fmt.Sprintf("%s[%d].key", field, i), "key"); err != nil {
			return nil, err
		}
		if t.Value, _, err = stringAt(item, fmt.Sprintf("%s[%d].value", field, i), "value"); err != nil {
			return nil, err
		}
		if t.Effect, _, err = stringAt(item, fmt.Sprintf("%s[%d].effect", field, i), "effect"); err != nil {
			return nil, err
		}
		if err := validateTaints([]Taint{t}); err != nil {
			detail := err.Error()
			var re *RejectError
			if errors.As(err, &re) {
				detail = re.Detail
			}
			return nil, reject(RuleKubeadmConfig, fmt.Sprintf("%s[%d]", field, i), "invalid taint: %s", detail)
		}
		out = append(out, t.String())
	}
	return out, nil
}

// completeString 只补空字段：缺省、null 或空串时写入 want；已有相同的值不动；已有不同的值即拒绝。
func completeString(m obj, field, key, want string) error {
	got, ok, err := stringAt(m, field+"."+key, key)
	if err != nil {
		return err
	}
	switch {
	case !ok || got == "":
		m[key] = want
		return nil
	case got == want:
		return nil
	default:
		return reject(RuleCompletion, field+"."+key, "is %q; the adapter sets %q and does not override an explicit value", got, want)
	}
}

// oneOf 检查一个可选字符串字段的值在 values 里（缺省、null 当作空串）。
func oneOf(m obj, field, key string, values ...string) error {
	got, _, err := stringAt(m, field+"."+key, key)
	if err != nil {
		return err
	}
	if slices.Contains(values, got) {
		return nil
	}
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = strconv.Quote(v)
	}
	return reject(RuleConstraint, field+"."+key, "%q is not allowed (want one of %s)", got, strings.Join(quoted, ", "))
}

// absent 检查这些键不存在（或为 null、空列表、空对象）。
func absent(m obj, field string, keys ...string) error {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		if l, isList := v.([]any); isList && len(l) == 0 {
			continue
		}
		if o, isObj := v.(obj); isObj && len(o) == 0 {
			continue
		}
		return reject(RuleConstraint, field+"."+k, "must not be set")
	}
	return nil
}

// stringAt 读一个可选的字符串字段；null 与缺省都返回 ok=false。
func stringAt(m obj, field, key string) (string, bool, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return "", false, nil
	}
	s, isString := v.(string)
	if !isString {
		return "", false, reject(RuleKubeadmConfig, field, "must be a string")
	}
	return s, true, nil
}

// stringsAt 读一个可选的字符串列表。
func stringsAt(m obj, field, key string) ([]string, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return nil, nil
	}
	list, isList := v.([]any)
	if !isList {
		return nil, reject(RuleKubeadmConfig, field, "must be a list of strings")
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		s, isString := e.(string)
		if !isString {
			return nil, reject(RuleKubeadmConfig, field, "must be a list of strings")
		}
		out = append(out, s)
	}
	return out, nil
}

// objAt 读一个可选的对象字段；缺省与 null 返回空对象与 ok=false。
func objAt(m obj, field, key string) (obj, bool, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return obj{}, false, nil
	}
	o, isObj := v.(obj)
	if !isObj {
		return nil, false, reject(RuleKubeadmConfig, field, "must be a mapping")
	}
	return o, true, nil
}

// ensureObj 读一个对象字段，没有时建一个空的放进去（补全要往里写）。
func ensureObj(m obj, field, key string) (obj, error) {
	o, ok, err := objAt(m, field, key)
	if err != nil {
		return nil, err
	}
	if !ok {
		m[key] = o
	}
	return o, nil
}

// checkHostPort 检查 host:port：端点必填，端口是 1–65535 的数。
func checkHostPort(s, field string) error {
	if s == "" {
		return reject(RuleKubeadmConfig, field, "missing")
	}
	host, port, err := net.SplitHostPort(s)
	if err != nil || host == "" {
		return reject(RuleConstraint, field, "%q is not host:port", s)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return reject(RuleConstraint, field, "%q has an invalid port", s)
	}
	return nil
}

// marshalDocs 把补全后的文档写回 YAML：键按字母序，文档之间用 “---”。同样的输入每次得到同样的字节。
func marshalDocs(docs ...obj) ([]byte, error) {
	var buf bytes.Buffer
	for i, d := range docs {
		out, err := yaml.Marshal(d)
		if err != nil {
			return nil, fmt.Errorf("marshal kubeadm configuration: %w", err)
		}
		if i > 0 {
			buf.WriteString("---\n")
		}
		buf.Write(out)
	}
	return buf.Bytes(), nil
}
