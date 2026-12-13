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

package helmx

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/cli-runtime/pkg/resource"
	"sigs.k8s.io/kustomize/kyaml/kio"
	kyaml "sigs.k8s.io/kustomize/kyaml/yaml"
)

// 违反组件 chart 契约时 PostRenderError 的具体原因（实现规格 X3 §5.4、§7.5）。
const (
	// RejectCRDInTemplates：templates/ 里出现 CRD。CRD 只能放在 crds/，由 ApplyCRDs 先于 chart 应用（契约第 4 条）。
	RejectCRDInTemplates = "CRDInTemplates"
	// RejectNamespaceObject：chart 自己建 Namespace。命名空间由平台建并写 Pod 安全标签（契约第 2 条，决定 X3-D6）。
	RejectNamespaceObject = "NamespaceObject"
	// RejectNamespaceViolation：命名空间级对象落在 release 命名空间之外（契约第 2 条）。
	RejectNamespaceViolation = "NamespaceViolation"
	// RejectImageNotPinned：PodSpec 里会被拉取的镜像（容器镜像与镜像卷，见 podImageFields）不是
	// <matrspace.imageRegistry>/…@sha256:<digest>（契约第 3 条）。
	RejectImageNotPinned = "ImageNotPinned"
	// RejectListObject：渲染结果里有按列表解码的文档。Helm 用 kubectl 的资源构造器（Unstructured().Flatten()）
	// 建对象，unstructured.UnstructuredJSONScheme 把任何带顶层 items 字段的文档都当作列表，不管 kind 写的
	// 是什么（kind: ConfigMap 加 items 也一样），再把每一项当作独立的对象应用；这些项就绕过了上面几条
	// 检查，所以组件 chart 不得出现这样的文档（契约第 2–4 条的补充）。
	RejectListObject = "ListObject"
)

// maxReportedOffenders 是错误消息里至多列出的违规对象数（实现规格 X3 §7.5“前五个”）。
const maxReportedOffenders = 5

// PostRenderError 是渲染结果违反组件 chart 契约的错误。Helm 用 %w 把它包进自己的错误里返回，调用方用
// errors.As 取出。
type PostRenderError struct {
	// Rule 是 Reject* 之一。
	Rule string
	// Offenders 是违规的对象（或容器镜像），至多 maxReportedOffenders 个。
	Offenders []string
	// More 是没有列出的违规个数。
	More int
}

func (e *PostRenderError) Error() string {
	msg := e.Rule + ": " + strings.Join(e.Offenders, "; ")
	if e.More > 0 {
		msg += fmt.Sprintf(" (and %d more)", e.More)
	}
	return msg
}

// PostRenderer 实现 Helm 4 的 postrenderer.PostRenderer：检查组件 chart 契约第 2–4 条，并在每个顶层对象
// 的 metadata.labels 上加 extension.matrspace.com/name（BundleDeployment 驱动的应用另加
// delivery.matrspace.com/owner，决定 XK11）。Pod 模板的标签不动，阶段二接管时模板哈希不变（RFC 0003
// §12.3 第 4 条）。
//
// Helm 4 默认的 PostRenderStrategyCombined 把钩子与普通模板合成一个流交给它，所以钩子对象同样受检查
// （RFC 0003 附录 A 第 8 条）。加标签用 Helm 自己合流时用的 kyaml：除了加的两个标签，其余字段与注解
// 原样保留，其中 Helm 拆回文件要用的 postrenderer.helm.sh/postrender-filename 注解一定要留着。
//
// 检查不看 kyaml 读到的样子，而是把加完标签的输出按 Helm 建对象的同一条路径解码（cli-runtime 的资源
// 构造器 Unstructured().Stream()：YAMLOrJSONDecoder 切文档、转成 JSON、UnstructuredJSONScheme 解码），
// 在解出来的对象上检查。两个解析器对同一段 YAML 的理解可以不同（顶层 items 字段让文档变成列表、合并键
// << 带进来的 namespace 等），检查必须落在 Helm 真正要应用的那一份上。
type PostRenderer struct {
	// Extension 是扩展名（Bundle 名）。
	Extension string
	// Namespace 是 release 命名空间。
	Namespace string
	// ImageRegistry 是 values 里的 matrspace.imageRegistry。为空时只要求镜像按 digest 引用，只用于没有
	// 仓库的开发安装（bootstrap）；agent 不会给空值。
	ImageRegistry string
	// Owner 非空时加 delivery.matrspace.com/owner=<Owner>。
	Owner string
}

// podSpecPaths 给出带 Pod 模板的内置种类里 PodSpec 的位置（契约第 3 条列的种类）。
var podSpecPaths = map[schema.GroupKind][]string{
	{Group: "", Kind: "Pod"}:                   {"spec"},
	{Group: "", Kind: "ReplicationController"}: {"spec", "template", "spec"},
	{Group: "apps", Kind: "Deployment"}:        {"spec", "template", "spec"},
	{Group: "apps", Kind: "ReplicaSet"}:        {"spec", "template", "spec"},
	{Group: "apps", Kind: "StatefulSet"}:       {"spec", "template", "spec"},
	{Group: "apps", Kind: "DaemonSet"}:         {"spec", "template", "spec"},
	{Group: "batch", Kind: "Job"}:              {"spec", "template", "spec"},
	{Group: "batch", Kind: "CronJob"}:          {"spec", "jobTemplate", "spec", "template", "spec"},
}

// podImageField 是 PodSpec 里一处会让 kubelet 拉镜像的字段：list 是 PodSpec 下的列表字段，ref 是列表元素里
// 镜像引用的路径，kind 写进违规消息。
type podImageField struct {
	list string
	ref  []string
	kind string
	// source 非空时这一项只对带这个键（且值不为 null）的元素生效：卷有多种来源，只有镜像卷拉镜像。为空时
	// 每个元素都必须有合规的镜像，没写镜像的容器同样拒绝。
	source string
}

// podImageFields 是 PodSpec 里全部带镜像引用的字段，契约第 3 条对每一项都要求钉在本集群仓库与 digest 上
// （复核修正 S14）。只列容器的三个列表不够：镜像卷（volumes[].image，K8s 1.36 起 GA、默认开启）由 kubelet
// 像容器镜像一样拉取、挂进容器，常见的 extraVolumes 写法能把 values 里的任意镜像挂成 /tools 再由容器执行，
// 离线集群上也只会在运行时拉取失败而不是在这里被拒绝。
//
// k8s.io/api 的 PodSpec 新增带镜像的字段时加在这里：TestPodImageFieldsCoverPodSpec 反射遍历 corev1.PodSpec，
// 名字里带 image 的字段没有在这里或它的“不是镜像引用”名单里出现时失败，升级 k8s.io/api 时不会漏看。
var podImageFields = []podImageField{
	{list: "initContainers", ref: []string{"image"}, kind: "container"},
	{list: "containers", ref: []string{"image"}, kind: "container"},
	{list: "ephemeralContainers", ref: []string{"image"}, kind: "container"},
	{list: "volumes", ref: []string{"image", "reference"}, kind: "volume", source: "image"},
}

// ImagePattern 返回镜像必须匹配的正则：<registry>/<路径>@sha256:<64 位十六进制>；registry 为空时只要求
// 按 digest 引用。
func ImagePattern(registry string) *regexp.Regexp {
	if registry == "" {
		return regexp.MustCompile(`^[^@\s/][^@\s]*@sha256:[0-9a-f]{64}$`)
	}
	return regexp.MustCompile(`^` + regexp.QuoteMeta(registry) + `/[^@\s]+@sha256:[0-9a-f]{64}$`)
}

// Run 实现 postrenderer.PostRenderer。
func (p *PostRenderer) Run(in *bytes.Buffer) (*bytes.Buffer, error) {
	if p.Extension == "" || p.Namespace == "" {
		return nil, fmt.Errorf("post-renderer: extension and namespace are required")
	}
	nodes, err := kio.ParseAll(in.String())
	if err != nil {
		return nil, fmt.Errorf("post-renderer: parse rendered manifests: %w", err)
	}
	for _, n := range nodes {
		if n.IsNilOrEmpty() {
			continue
		}
		if err := n.PipeE(kyaml.SetLabel(LabelExtensionName, p.Extension)); err != nil {
			return nil, fmt.Errorf("post-renderer: label rendered object: %w", err)
		}
		if p.Owner != "" {
			if err := n.PipeE(kyaml.SetLabel(LabelOwner, p.Owner)); err != nil {
				return nil, fmt.Errorf("post-renderer: label rendered object: %w", err)
			}
		}
	}
	out, err := kio.StringAll(nodes)
	if err != nil {
		return nil, fmt.Errorf("post-renderer: write manifests: %w", err)
	}
	if err := p.check(out); err != nil {
		return nil, err
	}
	return bytes.NewBufferString(out), nil
}

// check 按 Helm 建对象的路径解码 manifests（见 PostRenderer 的说明），检查契约第 2–4 条。解码失败时返回
// 普通错误：Helm 建对象时同样会失败，这样的输出不能交出去。
func (p *PostRenderer) check(manifests string) error {
	infos, err := resource.NewLocalBuilder().
		ContinueOnError().
		Unstructured().
		Stream(strings.NewReader(manifests), "post-render").
		Do().
		Infos()
	if err != nil {
		return fmt.Errorf("post-renderer: decode rendered manifests as Helm does: %w", err)
	}
	imageRE := ImagePattern(p.ImageRegistry)
	var violations violationSet
	for _, info := range infos {
		if meta.IsListType(info.Object) {
			gvk := info.Object.GetObjectKind().GroupVersionKind()
			violations.add(RejectListObject, objectID(gvk.GroupKind(), info.Namespace, info.Name))
			continue
		}
		u, ok := info.Object.(*unstructured.Unstructured)
		if !ok {
			return fmt.Errorf("post-renderer: unexpected decoded object %T", info.Object)
		}
		p.checkObject(u, imageRE, &violations)
	}
	return violations.err()
}

// checkObject 检查一个解码后的对象。种类按 GroupKind 认：没写 apiVersion 的文档 Helm 按核心组映射
// （kind: Namespace 照样是命名空间），GroupKind 一样能认出来。
func (p *PostRenderer) checkObject(u *unstructured.Unstructured, imageRE *regexp.Regexp, violations *violationSet) {
	gk := u.GroupVersionKind().GroupKind()
	id := objectID(gk, u.GetNamespace(), u.GetName())
	switch gk {
	case schema.GroupKind{Group: "apiextensions.k8s.io", Kind: "CustomResourceDefinition"}:
		violations.add(RejectCRDInTemplates, id)
		return
	case schema.GroupKind{Kind: "Namespace"}:
		violations.add(RejectNamespaceObject, id)
		return
	}
	if ns := u.GetNamespace(); ns != "" && ns != p.Namespace {
		violations.add(RejectNamespaceViolation, id)
	}
	if path, ok := podSpecPaths[gk]; ok {
		for _, bad := range unpinnedImages(u.Object, path, imageRE) {
			violations.add(RejectImageNotPinned, id+" "+bad)
		}
	}
}

// unpinnedImages 返回 PodSpec 里不匹配 re 的镜像引用（podImageFields 的每一项），形如 container <名>: <镜像>
// 或 volume <名>: <引用>。列表里不是对象的元素看不出带不带镜像，同样报告（apiserver 也不收这样的元素）。
func unpinnedImages(obj map[string]any, path []string, re *regexp.Regexp) []string {
	spec, found, err := unstructured.NestedMap(obj, path...)
	if err != nil || !found {
		// 没有 PodSpec（或形状不对）的对象交给 apiserver 校验；这里只检查实际会拉的镜像。
		return nil
	}
	var bad []string
	for _, f := range podImageFields {
		items, _, _ := unstructured.NestedSlice(spec, f.list)
		for i, it := range items {
			m, ok := it.(map[string]any)
			if !ok {
				bad = append(bad, fmt.Sprintf("%s #%d in %s: not an object", f.kind, i, f.list))
				continue
			}
			if f.source != "" {
				if v, has := m[f.source]; !has || v == nil {
					continue
				}
			}
			name, _ := m["name"].(string)
			// 路径中途不是对象、或引用不是字符串时按空串处理：不合规，拒绝。
			v, _, _ := unstructured.NestedFieldNoCopy(m, f.ref...)
			ref, _ := v.(string)
			if !re.MatchString(ref) {
				bad = append(bad, fmt.Sprintf("%s %s: %q", f.kind, name, ref))
			}
		}
	}
	return bad
}

func objectID(gk schema.GroupKind, ns, name string) string {
	kind := gk.Kind
	if gk.Group != "" {
		kind = gk.Group + "/" + gk.Kind
	}
	if ns == "" {
		return kind + " " + name
	}
	return kind + " " + ns + "/" + name
}

// violationSet 按规则收集违规，报告第一条被违反的规则（按 Reject* 的固定顺序）。
type violationSet struct {
	byRule map[string][]string
}

var ruleOrder = []string{RejectCRDInTemplates, RejectNamespaceObject, RejectListObject, RejectNamespaceViolation, RejectImageNotPinned}

func (v *violationSet) add(rule, offender string) {
	if v.byRule == nil {
		v.byRule = map[string][]string{}
	}
	v.byRule[rule] = append(v.byRule[rule], offender)
}

func (v *violationSet) err() error {
	for _, r := range ruleOrder {
		offenders := v.byRule[r]
		if len(offenders) == 0 {
			continue
		}
		e := &PostRenderError{Rule: r}
		if len(offenders) > maxReportedOffenders {
			e.More = len(offenders) - maxReportedOffenders
			offenders = offenders[:maxReportedOffenders]
		}
		e.Offenders = offenders
		return e
	}
	return nil
}
