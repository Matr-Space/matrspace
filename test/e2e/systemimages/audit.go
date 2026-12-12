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

package systemimages

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/opencontainers/go-digest"
	corev1 "k8s.io/api/core/v1"

	"matrspace.com/matrspace/internal/hostops"
)

// 版本清单给镜像标的角色（实现规格 supplychain §4.3）。
const (
	// RoleHubSystem：安装时导入 hub 节点的 containerd 并钉住。
	RoleHubSystem = "hub-system"
	// RoleMemberSystem：系统镜像包 host/images 的成员，主机 agent 导入成员节点并钉住。
	RoleMemberSystem = "member-system"
	// RoleHubExtensionPrefix 后接系统扩展名，如 hub-extension:cluster-lifecycle：按 digest 从 hub 仓库拉取。
	RoleHubExtensionPrefix = "hub-extension:"
)

// roleRE 是合法的角色。
var roleRE = regexp.MustCompile(`^(?:hub-system|member-system|hub-extension:[a-z0-9]([a-z0-9-]*[a-z0-9])?)$`)

// Image 是版本清单里的一个镜像。
type Image struct {
	// Ref 是规范名 <仓库>:<标签>（CRI 规范化之后的写法）。
	Ref string `json:"ref"`
	// Digest 是平台清单的 digest（linux/amd64 的那一个，不是多架构索引）。
	Digest digest.Digest `json:"digest"`
	// Roles 是它的角色。
	Roles []string `json:"roles"`
}

// LoadImages 读镜像表：一个 Image 的 JSON 数组，未知字段、不规范的名字、不合法的 digest 或角色都拒绝。
// 镜像表由验过签的版本清单导出（P2.11 的 matrctl 或 P4.3 的 e2e 准备步骤），这里不验签。
func LoadImages(r io.Reader) ([]Image, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var imgs []Image
	if err := dec.Decode(&imgs); err != nil {
		return nil, fmt.Errorf("decode image list: %w", err)
	}
	if dec.More() {
		return nil, errors.New("decode image list: trailing data after the JSON array")
	}
	if len(imgs) == 0 {
		return nil, errors.New("image list is empty")
	}
	seen := map[string]bool{}
	for _, img := range imgs {
		if _, err := checkImage(img); err != nil {
			return nil, err
		}
		if seen[img.Ref] {
			return nil, fmt.Errorf("image %s is listed twice", img.Ref)
		}
		seen[img.Ref] = true
	}
	return imgs, nil
}

// checkImage 核对镜像表里的一项：名字是规范的 <仓库>:<标签>，digest 合法，至少有一个合法的角色。返回规范化
// 之后的名字。
func checkImage(img Image) (hostops.ImageName, error) {
	n, err := hostops.NormalizeImageRef(img.Ref)
	if err != nil {
		return hostops.ImageName{}, err
	}
	if n.Digest != "" || n.String() != img.Ref {
		return hostops.ImageName{}, fmt.Errorf("image %q is not a normalized <repository>:<tag> name", img.Ref)
	}
	if err := img.Digest.Validate(); err != nil {
		return hostops.ImageName{}, fmt.Errorf("image %s: invalid digest %q: %w", img.Ref, img.Digest, err)
	}
	if len(img.Roles) == 0 {
		return hostops.ImageName{}, fmt.Errorf("image %s has no roles", img.Ref)
	}
	for _, r := range img.Roles {
		if !roleRE.MatchString(r) {
			return hostops.ImageName{}, fmt.Errorf("image %s: invalid role %q", img.Ref, r)
		}
	}
	return n, nil
}

// NamespacePolicy 是一个命名空间里的 Pod 要满足的规则。
type NamespacePolicy struct {
	Namespace string
	// Roles 是这里的 Pod 可以用的镜像角色（任一即可）。
	Roles []string
	// RequirePinned：节点上的这个镜像必须钉住（出口第 8 条的系统 Pod）。
	RequirePinned bool
	// RequireDigest：Pod 必须按 digest 引用镜像（lc §11.2：系统扩展的组件从 hub 仓库按 digest 拉取）。
	RequireDigest bool
	// RequireRegistry：Pod 必须经 hub 仓库引用镜像，即 <RegistryPrefix>/images/<规范仓库>（决定 K-100 的映射）。
	RequireRegistry bool
	// RegistryPrefix 是 hub 仓库的 <地址>/<前缀>，如 10.0.0.10:5000/matrspace。非空时 <前缀>/images/ 下的引用
	// 映射回规范名再查版本清单。
	RegistryPrefix string
	// Optional：命名空间可以不存在或没有 Pod（如没装系统扩展的 hub）。
	Optional bool
}

// LifecycleNamespace 是系统扩展 cluster-lifecycle 的命名空间：组件按 digest 从 hub 仓库拉取（lc §11.2）。
const LifecycleNamespace = "matr-ext-cluster-lifecycle"

// HubPolicies 是 hub 集群的审计规则（实现规格 supplychain §14.3，lc §11.2）。registryPrefix 是 hub 仓库的
// <地址>/<前缀>。系统扩展命名空间总是要求经 hub 仓库引用：registryPrefix 为空时无从核对来源，那里的每个容器
// 都记一条 NotFromRegistry，而不是把经仓库的引用当成规范名去比（那样合规的引用对不上清单，直接拉上游的
// 引用反倒通过）。
func HubPolicies(registryPrefix string) []NamespacePolicy {
	return []NamespacePolicy{
		{Namespace: "kube-system", Roles: []string{RoleHubSystem}, RequirePinned: true},
		{Namespace: "matr-platform", Roles: []string{RoleHubSystem}, RequirePinned: true},
		{Namespace: "matr-system", Roles: []string{RoleHubSystem, RoleMemberSystem}, RequirePinned: true, Optional: true},
		{
			Namespace: LifecycleNamespace, Roles: []string{RoleHubExtensionPrefix + "cluster-lifecycle"},
			RequireDigest: true, RequireRegistry: true, RegistryPrefix: registryPrefix, Optional: true,
		},
	}
}

// MemberPolicies 是自建成员集群的审计规则（lc §11.2，Gate A9）。
func MemberPolicies() []NamespacePolicy {
	return []NamespacePolicy{
		{Namespace: "kube-system", Roles: []string{RoleMemberSystem}, RequirePinned: true},
		{Namespace: "matr-system", Roles: []string{RoleMemberSystem}, RequirePinned: true},
	}
}

// CRIImage 是 crictl images -o json 里的一个镜像。
type CRIImage struct {
	ID          string   `json:"id"`
	RepoTags    []string `json:"repoTags"`
	RepoDigests []string `json:"repoDigests"`
	Pinned      bool     `json:"pinned"`
}

// ParseCRIImages 解析 crictl images -o json 的输出（protojson：{"images":[…]}）。crictl 的版本会加字段，未知
// 字段忽略；没有 images 键视为格式不对。
func ParseCRIImages(data []byte) ([]CRIImage, error) {
	var out struct {
		Images *[]CRIImage `json:"images"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("decode crictl images output: %w", err)
	}
	if out.Images == nil {
		return nil, errors.New(`crictl images output has no "images" list`)
	}
	return *out.Images, nil
}

// Reason 是一条审计发现的类别。
type Reason string

const (
	// ReasonInvalidImageEntry：Input.Images 里的一项不合法或重复（没经过 LoadImages 的输入），这一项不参与比对。
	ReasonInvalidImageEntry     Reason = "InvalidImageEntry"
	ReasonNamespaceMissing      Reason = "NamespaceMissing"
	ReasonNamespaceEmpty        Reason = "NamespaceEmpty"
	ReasonPullPolicyAlways      Reason = "PullPolicyAlways"
	ReasonInvalidReference      Reason = "InvalidReference"
	ReasonDigestRequired        Reason = "DigestRequired"
	ReasonNotFromRegistry       Reason = "NotFromRegistry"
	ReasonNotInManifest         Reason = "NotInManifest"
	ReasonRoleNotAllowed        Reason = "RoleNotAllowed"
	ReasonRunningDigestMismatch Reason = "RunningDigestMismatch"
	ReasonUnscheduled           Reason = "Unscheduled"
	ReasonNodeNotInspected      Reason = "NodeNotInspected"
	ReasonNotOnNode             Reason = "NotOnNode"
	ReasonNotPinned             Reason = "NotPinned"
)

// Finding 是一条审计发现。
type Finding struct {
	Namespace string `json:"namespace"`
	Pod       string `json:"pod,omitempty"`
	Container string `json:"container,omitempty"`
	Node      string `json:"node,omitempty"`
	Image     string `json:"image,omitempty"`
	Reason    Reason `json:"reason"`
	Detail    string `json:"detail,omitempty"`
}

func (f Finding) String() string {
	where := f.Namespace
	if where == "" {
		where = "image list"
	}
	if f.Pod != "" {
		where += "/" + f.Pod
	}
	if f.Container != "" {
		where += "[" + f.Container + "]"
	}
	s := where + ": " + string(f.Reason)
	if f.Image != "" {
		s += " " + f.Image
	}
	if f.Node != "" {
		s += " on " + f.Node
	}
	if f.Detail != "" {
		s += ": " + f.Detail
	}
	return s
}

// Input 是一次审计的输入。
type Input struct {
	// Images 是版本清单里的镜像，通常由 LoadImages 读出；直接在代码里构造的也逐项核对，不合法或重复的一项记一条
	// InvalidImageEntry。
	Images []Image
	// Policies 是要审计的命名空间及其规则。
	Policies []NamespacePolicy
	// Namespaces 是集群里存在的命名空间；为 nil 时不检查命名空间是否存在。
	Namespaces []string
	// Pods 是集群里的 Pod（别的命名空间的 Pod 忽略）。
	Pods []corev1.Pod
	// NodeImages 是各节点 crictl images 的结果，按节点名。
	NodeImages map[string][]CRIImage
}

// Audit 按规则审计，返回全部发现（按命名空间、Pod、容器排序）；没有发现即通过。
//
// 一个系统命名空间里没有 Pod 也算发现（除非 Optional）：审计连错集群时结果是空的，空结果不能当作通过。
// 临时容器（kubectl debug）不审计：它们是人加进来排障的，不随 Pod 重启。
func Audit(in Input) []Finding {
	var findings []Finding
	byRef := map[string]Image{}
	byDigest := map[string]Image{}
	for _, img := range in.Images {
		n, err := checkImage(img)
		if err != nil {
			findings = append(findings, Finding{Image: img.Ref, Reason: ReasonInvalidImageEntry, Detail: err.Error()})
			continue
		}
		key := n.Repository + ":" + n.Tag
		if _, dup := byRef[key]; dup {
			findings = append(findings, Finding{Image: img.Ref, Reason: ReasonInvalidImageEntry, Detail: "listed twice"})
			continue
		}
		byRef[key] = img
		byDigest[n.Repository+"@"+img.Digest.String()] = img
	}
	podsByNS := map[string][]corev1.Pod{}
	for _, p := range in.Pods {
		podsByNS[p.Namespace] = append(podsByNS[p.Namespace], p)
	}

	for _, pol := range in.Policies {
		if in.Namespaces != nil && !slices.Contains(in.Namespaces, pol.Namespace) {
			if !pol.Optional {
				findings = append(findings, Finding{Namespace: pol.Namespace, Reason: ReasonNamespaceMissing})
			}
			continue
		}
		pods := podsByNS[pol.Namespace]
		if len(pods) == 0 && !pol.Optional {
			findings = append(findings, Finding{Namespace: pol.Namespace, Reason: ReasonNamespaceEmpty,
				Detail: "a system namespace without Pods usually means the audit looked at the wrong cluster"})
		}
		for _, pod := range pods {
			statuses := map[string]corev1.ContainerStatus{}
			for _, s := range append(slices.Clone(pod.Status.InitContainerStatuses), pod.Status.ContainerStatuses...) {
				statuses[s.Name] = s
			}
			for _, c := range append(slices.Clone(pod.Spec.InitContainers), pod.Spec.Containers...) {
				a := containerAudit{pol: pol, pod: pod, c: c, status: statuses[c.Name], byRef: byRef, byDigest: byDigest, nodes: in.NodeImages}
				findings = append(findings, a.run()...)
			}
		}
	}
	slices.SortStableFunc(findings, func(a, b Finding) int {
		return cmp.Or(cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Pod, b.Pod), cmp.Compare(a.Container, b.Container),
			cmp.Compare(a.Reason, b.Reason))
	})
	return findings
}

type containerAudit struct {
	pol      NamespacePolicy
	pod      corev1.Pod
	c        corev1.Container
	status   corev1.ContainerStatus
	byRef    map[string]Image
	byDigest map[string]Image
	nodes    map[string][]CRIImage
}

func (a containerAudit) finding(r Reason, detail string) Finding {
	return Finding{Namespace: a.pod.Namespace, Pod: a.pod.Name, Container: a.c.Name, Node: a.pod.Spec.NodeName,
		Image: a.c.Image, Reason: r, Detail: detail}
}

func (a containerAudit) run() []Finding {
	var out []Finding
	if effectivePullPolicy(a.c) == corev1.PullAlways {
		out = append(out, a.finding(ReasonPullPolicyAlways, "the kubelet pulls on every start, so the Pod cannot restart while the registry is down"))
	}
	name, err := hostops.NormalizeImageRef(a.c.Image)
	if err != nil {
		return append(out, a.finding(ReasonInvalidReference, err.Error()))
	}
	if a.pol.RequireDigest && name.Digest == "" {
		out = append(out, a.finding(ReasonDigestRequired, "images in this namespace must be referenced by digest"))
	}
	if a.pol.RequireRegistry && a.pol.RegistryPrefix == "" {
		// 不知道 hub 仓库的前缀，既判断不了来源，也映射不回规范名；后面的比对都没有意义。
		return append(out, a.finding(ReasonNotFromRegistry, "registry prefix not configured: cannot check that the image comes from the hub registry"))
	}

	// 经 hub 仓库的引用 <前缀>/images/<规范仓库> 映射回规范名。
	canonical := name
	viaRegistry := false
	if a.pol.RegistryPrefix != "" {
		// 映射里总带着规范主机（registry.k8s.io/…），所以剩下的部分规范化之后必须不变。
		if rest, ok := strings.CutPrefix(name.Repository, strings.TrimSuffix(a.pol.RegistryPrefix, "/")+"/images/"); ok {
			if n, err := hostops.NormalizeImageRef(rest); err == nil && n.Repository == rest {
				canonical.Repository = rest
				viaRegistry = true
			}
		}
	}
	if a.pol.RequireRegistry && !viaRegistry {
		out = append(out, a.finding(ReasonNotFromRegistry, fmt.Sprintf("want %s/images/<canonical repository>@<digest>", a.pol.RegistryPrefix)))
	}

	var img Image
	var found bool
	if canonical.Digest != "" {
		img, found = a.byDigest[canonical.Repository+"@"+canonical.Digest.String()]
	} else {
		img, found = a.byRef[canonical.Repository+":"+canonical.Tag]
	}
	if !found {
		return append(out, a.finding(ReasonNotInManifest, "resolved as "+canonical.CRIRef()))
	}
	if !slices.ContainsFunc(img.Roles, func(r string) bool { return slices.Contains(a.pol.Roles, r) }) {
		out = append(out, a.finding(ReasonRoleNotAllowed, fmt.Sprintf("image roles %v, namespace allows %v", img.Roles, a.pol.Roles)))
	}
	if running := runningDigest(a.status.ImageID); running != "" && running != img.Digest {
		out = append(out, a.finding(ReasonRunningDigestMismatch, fmt.Sprintf("running %s, release manifest has %s", running, img.Digest)))
	}

	if !a.pol.RequirePinned {
		return out
	}
	node := a.pod.Spec.NodeName
	if node == "" {
		return append(out, a.finding(ReasonUnscheduled, "cannot check pinning before the Pod is scheduled"))
	}
	images, ok := a.nodes[node]
	if !ok {
		return append(out, a.finding(ReasonNodeNotInspected, "no crictl images output for this node"))
	}
	ref := name.CRIRef() // CRI 按 Pod 里写的引用查本地镜像，不是按映射回的规范名
	i := slices.IndexFunc(images, func(ci CRIImage) bool {
		return slices.Contains(ci.RepoTags, ref) || slices.Contains(ci.RepoDigests, ref)
	})
	switch {
	case i < 0:
		out = append(out, a.finding(ReasonNotOnNode, "the CRI image service does not resolve "+ref))
	case !images[i].Pinned:
		out = append(out, a.finding(ReasonNotPinned, "kubelet image garbage collection may delete it"))
	}
	return out
}

// effectivePullPolicy 是 kubelet 实际用的拉取策略：Pod 里没写时按 API 的缺省（标签是 latest、或既没有标签也
// 没有 digest 时 Always，否则 IfNotPresent）。从 API 读到的 Pod 已经带了缺省值，这里只是兜底。
func effectivePullPolicy(c corev1.Container) corev1.PullPolicy {
	if c.ImagePullPolicy != "" {
		return c.ImagePullPolicy
	}
	if n, err := hostops.NormalizeImageRef(c.Image); err == nil && n.Digest == "" && n.Tag == "latest" {
		return corev1.PullAlways
	}
	return corev1.PullIfNotPresent
}

// runningDigest 从容器状态的 imageID（containerd 报的是 <仓库>@sha256:…，没有仓库摘要时是镜像配置的
// sha256:…）取出清单 digest；取不到时返回空。
func runningDigest(imageID string) digest.Digest {
	if _, rest, ok := strings.Cut(imageID, "://"); ok {
		imageID = rest
	}
	i := strings.LastIndex(imageID, "@")
	if i < 0 {
		return ""
	}
	d, err := digest.Parse(imageID[i+1:])
	if err != nil {
		return ""
	}
	return d
}
