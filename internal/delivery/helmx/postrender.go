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

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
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
	// RejectImageNotPinned：Pod 模板里的镜像不是 <matrspace.imageRegistry>/…@sha256:<digest>（契约第 3 条）。
	RejectImageNotPinned = "ImageNotPinned"
	// RejectListObject：渲染结果里有 List 类对象。kubectl 的资源构造器会把 List 展开，里面的对象就绕过了
	// 上面几条检查，所以组件 chart 不得用它（契约第 2–4 条的补充）。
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
// （RFC 0003 附录 A 第 8 条）。读写用 Helm 自己合流时用的 kyaml：除了加的两个标签，其余字段与注解
// 原样保留，其中 Helm 拆回文件要用的 postrenderer.helm.sh/postrender-filename 注解一定要留着。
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

var containerLists = []string{"initContainers", "containers", "ephemeralContainers"}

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
	imageRE := ImagePattern(p.ImageRegistry)
	var violations violationSet
	for _, n := range nodes {
		if n.IsNilOrEmpty() {
			continue
		}
		meta, err := n.GetMeta()
		if err != nil {
			return nil, fmt.Errorf("post-renderer: read object metadata: %w", err)
		}
		gv, err := schema.ParseGroupVersion(meta.APIVersion)
		if err != nil {
			return nil, fmt.Errorf("post-renderer: %s %q: %w", meta.Kind, meta.Name, err)
		}
		gk := schema.GroupKind{Group: gv.Group, Kind: meta.Kind}
		id := objectID(gk, meta.Namespace, meta.Name)
		switch {
		case meta.Kind == "":
			return nil, fmt.Errorf("post-renderer: object %q has no kind", meta.Name)
		case gk == schema.GroupKind{Group: "apiextensions.k8s.io", Kind: "CustomResourceDefinition"}:
			violations.add(RejectCRDInTemplates, id)
			continue
		case gk == schema.GroupKind{Kind: "Namespace"}:
			violations.add(RejectNamespaceObject, id)
			continue
		case strings.HasSuffix(meta.Kind, "List") && n.Field("items") != nil:
			violations.add(RejectListObject, id)
			continue
		}
		if meta.Namespace != "" && meta.Namespace != p.Namespace {
			violations.add(RejectNamespaceViolation, id)
		}
		if path, ok := podSpecPaths[gk]; ok {
			obj, err := n.Map()
			if err != nil {
				return nil, fmt.Errorf("post-renderer: %s: %w", id, err)
			}
			for _, bad := range unpinnedImages(obj, path, imageRE) {
				violations.add(RejectImageNotPinned, id+" "+bad)
			}
		}
		if err := n.PipeE(kyaml.SetLabel(LabelExtensionName, p.Extension)); err != nil {
			return nil, fmt.Errorf("post-renderer: label %s: %w", id, err)
		}
		if p.Owner != "" {
			if err := n.PipeE(kyaml.SetLabel(LabelOwner, p.Owner)); err != nil {
				return nil, fmt.Errorf("post-renderer: label %s: %w", id, err)
			}
		}
	}
	if err := violations.err(); err != nil {
		return nil, err
	}
	out, err := kio.StringAll(nodes)
	if err != nil {
		return nil, fmt.Errorf("post-renderer: write manifests: %w", err)
	}
	return bytes.NewBufferString(out), nil
}

// unpinnedImages 返回 PodSpec 里不匹配 re 的容器镜像，形如 container <名>: <镜像>。
func unpinnedImages(obj map[string]any, path []string, re *regexp.Regexp) []string {
	spec, found, err := unstructured.NestedMap(obj, path...)
	if err != nil || !found {
		// 没有 PodSpec（或形状不对）的对象交给 apiserver 校验；这里只检查实际会拉的镜像。
		return nil
	}
	var bad []string
	for _, list := range containerLists {
		cs, _, _ := unstructured.NestedSlice(spec, list)
		for _, c := range cs {
			cm, ok := c.(map[string]any)
			if !ok {
				continue
			}
			name, _ := cm["name"].(string)
			image, _ := cm["image"].(string)
			if !re.MatchString(image) {
				bad = append(bad, fmt.Sprintf("container %s: %q", name, image))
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
