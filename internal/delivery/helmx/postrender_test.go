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
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/cli-runtime/pkg/resource"
	"sigs.k8s.io/kustomize/kyaml/kio"
)

const (
	testRegistry = "hub.matr.test:5000/matrspace/images"
	testDigest   = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	// filenameAnnotation 是 Helm 4 合流时加、拆回文件时用的注解（action.annotateAndMerge）。
	filenameAnnotation = "postrenderer.helm.sh/postrender-filename"
)

func testRenderer() *PostRenderer {
	return &PostRenderer{Extension: "e2e-probe", Namespace: "matr-ext-e2e-probe", ImageRegistry: testRegistry, Owner: "component.e2e-probe"}
}

// doc 给文档加上 Helm 合流时的文件名注解（已有 annotations 时加进去）。
func doc(file, body string) string {
	ann := fmt.Sprintf("    %s: %s\n", filenameAnnotation, file)
	if strings.Contains(body, "\n  annotations:\n") {
		return strings.Replace(body, "\n  annotations:\n", "\n  annotations:\n"+ann, 1)
	}
	return strings.Replace(body, "metadata:\n", "metadata:\n  annotations:\n"+ann, 1)
}

func pinned(path string) string { return testRegistry + "/" + path + "@" + testDigest }

func deployment(name, image string) string {
	return doc("e2e-probe/templates/deploy.yaml", fmt.Sprintf(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: %s
spec:
  selector:
    matchLabels: {app: probe}
  template:
    metadata:
      labels: {app: probe}
    spec:
      containers:
      - name: pause
        image: %q
`, name, image))
}

func run(t *testing.T, p *PostRenderer, docs ...string) (*bytes.Buffer, error) {
	t.Helper()
	return p.Run(bytes.NewBufferString(strings.Join(docs, "---\n")))
}

const listWithNamespace = `apiVersion: v1
kind: List
metadata:
  name: hidden
items:
- apiVersion: v1
  kind: Namespace
  metadata:
    name: kube-public
`

// configMapWithItems 是复核时实测能经 helmx.InstallOrUpgrade 装进集群的形状：kind 是 ConfigMap，顶层却有
// items，Helm 把三项逐个应用。
const configMapWithItems = `apiVersion: v1
kind: ConfigMap
metadata:
  name: carrier
items:
- apiVersion: v1
  kind: Namespace
  metadata:
    name: evil-ns
- apiVersion: v1
  kind: ConfigMap
  metadata:
    name: evil-cm
    namespace: kube-system
- apiVersion: v1
  kind: Pod
  metadata:
    name: evil-pod
    namespace: default
  spec:
    containers:
    - {name: c, image: "docker.io/library/busybox:latest"}
`

func TestPostRendererRejects(t *testing.T) {
	for _, tc := range []struct {
		desc string
		rule string
		docs []string
	}{
		{"CRD in templates", RejectCRDInTemplates, []string{doc("x/templates/crd.yaml", `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: probes.e2e.matrspace.com
spec: {}
`)}},
		{"Namespace object", RejectNamespaceObject, []string{doc("x/templates/ns.yaml", "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: other\n")}},
		{"foreign namespace", RejectNamespaceViolation, []string{doc("x/templates/cm.yaml", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: c\n  namespace: kube-system\n")}},
		{"tag image", RejectImageNotPinned, []string{deployment("d", "registry.k8s.io/pause:3.10.1")}},
		{"wrong registry prefix", RejectImageNotPinned, []string{deployment("d", "evil.example/images/registry.k8s.io/pause@"+testDigest)}},
		{"registry as a prefix of a longer host", RejectImageNotPinned, []string{deployment("d", testRegistry+".evil.example/pause@"+testDigest)}},
		{"canonical name without registry", RejectImageNotPinned, []string{deployment("d", "registry.k8s.io/pause@"+testDigest)}},
		{"short digest", RejectImageNotPinned, []string{deployment("d", pinned("registry.k8s.io/pause")[:len(pinned("registry.k8s.io/pause"))-1])}},
		{"empty image", RejectImageNotPinned, []string{deployment("d", "")}},
		// 只有一个文档的 List 由 kyaml（Helm 合流时同样如此）展开，里面的对象逐个检查。
		{"List as the only document", RejectNamespaceObject, []string{doc("x/templates/list.yaml", listWithNamespace)}},
		// 与别的文档在一起时 kyaml 不展开，kubectl 的资源构造器却会展开，所以整个拒绝。
		{"List among other documents", RejectListObject, []string{
			doc("x/templates/cm.yaml", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: c\n"),
			doc("x/templates/list.yaml", listWithNamespace)}},
		{"typed list", RejectListObject, []string{
			doc("x/templates/cm.yaml", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: c\n"),
			doc("x/templates/list.yaml", "apiVersion: v1\nkind: ConfigMapList\nmetadata:\n  name: l\nitems: []\n")}},
		// Helm 的解码器只看顶层有没有 items：kind 写成 ConfigMap 也按列表展开，里面的 Namespace、别的命名空间的
		// 对象与没钉 digest 的镜像都会被应用。整个文档拒绝。
		{"ConfigMap carrying items", RejectListObject, []string{doc("x/templates/cm.yaml", configMapWithItems)}},
		{"ConfigMap carrying items: null", RejectListObject, []string{doc("x/templates/cm.yaml", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: c\nitems: null\n")}},
		// YAML 合并键带进来的 namespace：kyaml 读 metadata 时看不到它，Helm 解码后的对象上有。
		{"namespace through a merge key", RejectNamespaceViolation, []string{doc("x/templates/cm.yaml", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: c\n  <<: {namespace: kube-system}\n")}},
		// 没写 apiVersion 的 Namespace 由 Helm 按核心组映射，照样是命名空间。
		{"Namespace without apiVersion", RejectNamespaceObject, []string{doc("x/templates/ns.yaml", "kind: Namespace\nmetadata:\n  name: other\n")}},
		{"init container in a CronJob", RejectImageNotPinned, []string{doc("x/templates/cj.yaml", fmt.Sprintf(`apiVersion: batch/v1
kind: CronJob
metadata:
  name: cj
spec:
  schedule: "@daily"
  jobTemplate:
    spec:
      template:
        spec:
          initContainers:
          - {name: init, image: "busybox:1.37"}
          containers:
          - {name: main, image: %q}
`, pinned("registry.k8s.io/pause")))}},
		{"ephemeral container in a Pod", RejectImageNotPinned, []string{doc("x/templates/pod.yaml", fmt.Sprintf(`apiVersion: v1
kind: Pod
metadata:
  name: p
spec:
  containers:
  - {name: main, image: %q}
  ephemeralContainers:
  - {name: debug, image: "busybox"}
`, pinned("registry.k8s.io/pause")))}},
		{"hook objects are checked too", RejectImageNotPinned, []string{doc("x/templates/hook.yaml", `apiVersion: batch/v1
kind: Job
metadata:
  name: hook
  annotations:
    helm.sh/hook: pre-install
spec:
  template:
    spec:
      restartPolicy: Never
      containers:
      - {name: main, image: "alpine"}
`)}},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			_, err := run(t, testRenderer(), tc.docs...)
			var pe *PostRenderError
			if !errors.As(err, &pe) {
				t.Fatalf("Run error = %v, want a PostRenderError", err)
			}
			if pe.Rule != tc.rule {
				t.Fatalf("rule = %s, want %s (%v)", pe.Rule, tc.rule, err)
			}
			if ReasonOf(fmt.Errorf("error while running post render on files: %w", err)) != ReasonPostRenderRejected {
				t.Fatal("ReasonOf does not see the wrapped PostRenderError")
			}
		})
	}
}

func TestPostRendererAcceptsAndLabels(t *testing.T) {
	in := []string{
		deployment("probe", pinned("registry.k8s.io/pause")),
		doc("e2e-probe/templates/cm.yaml", `apiVersion: v1
kind: ConfigMap
metadata:
  name: c
  namespace: matr-ext-e2e-probe
  labels:
    app: probe
  annotations:
    keep: "me"
data:
  "on": "yes"
  n: "1.0"
`),
		doc("e2e-probe/templates/rbac.yaml", "apiVersion: rbac.authorization.k8s.io/v1\nkind: ClusterRole\nmetadata:\n  name: r\nrules: []\n"),
		// 别的组里同名的种类不是工作负载，不按 PodSpec 检查。
		doc("e2e-probe/templates/cr.yaml", "apiVersion: example.com/v1\nkind: Deployment\nmetadata:\n  name: not-a-workload\nspec:\n  template:\n    spec:\n      containers:\n      - {name: x, image: anything}\n"),
	}
	out, err := run(t, testRenderer(), in...)
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := kio.ParseAll(out.String())
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != len(in) {
		t.Fatalf("got %d objects, want %d", len(nodes), len(in))
	}
	for _, n := range nodes {
		m, err := n.Map()
		if err != nil {
			t.Fatal(err)
		}
		u := unstructured.Unstructured{Object: m}
		l := u.GetLabels()
		if l[LabelExtensionName] != "e2e-probe" || l[LabelOwner] != "component.e2e-probe" {
			t.Errorf("%s/%s labels = %v", u.GetKind(), u.GetName(), l)
		}
		if u.GetAnnotations()[filenameAnnotation] == "" {
			t.Errorf("%s/%s lost the post-render filename annotation", u.GetKind(), u.GetName())
		}
		switch u.GetKind() + "/" + u.GetName() {
		case "Deployment/probe":
			tl, _, _ := unstructured.NestedStringMap(m, "spec", "template", "metadata", "labels")
			if _, ok := tl[LabelExtensionName]; ok || len(tl) != 1 {
				t.Errorf("pod template labels changed: %v", tl)
			}
		case "ConfigMap/c":
			if l["app"] != "probe" || u.GetAnnotations()["keep"] != "me" {
				t.Errorf("chart labels or annotations lost: %v %v", l, u.GetAnnotations())
			}
			data, _, _ := unstructured.NestedStringMap(m, "data")
			if data["on"] != "yes" || data["n"] != "1.0" {
				t.Errorf("data changed: %v", data)
			}
		}
	}
}

func TestPostRendererBootstrapHasNoOwnerLabel(t *testing.T) {
	p := testRenderer()
	p.Owner = ""
	out, err := run(t, p, doc("x/templates/rbac.yaml", "apiVersion: rbac.authorization.k8s.io/v1\nkind: ClusterRole\nmetadata:\n  name: r\nrules: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), LabelOwner) {
		t.Fatalf("bootstrap output carries %s (XK11):\n%s", LabelOwner, out)
	}
	if !strings.Contains(out.String(), LabelExtensionName) {
		t.Fatalf("bootstrap output lacks %s:\n%s", LabelExtensionName, out)
	}
}

func TestPostRendererEmptyRegistryRequiresDigest(t *testing.T) {
	p := testRenderer()
	p.ImageRegistry = ""
	if _, err := run(t, p, deployment("d", "registry.k8s.io/pause@"+testDigest)); err != nil {
		t.Fatalf("digest image rejected without a registry: %v", err)
	}
	if _, err := run(t, p, deployment("d", "registry.k8s.io/pause:3.10.1")); err == nil {
		t.Fatal("tag image accepted without a registry")
	}
}

func TestPostRendererReportsFirstFive(t *testing.T) {
	var docs []string
	for i := range 7 {
		docs = append(docs, deployment(fmt.Sprintf("d%d", i), "busybox"))
	}
	_, err := run(t, testRenderer(), docs...)
	var pe *PostRenderError
	if !errors.As(err, &pe) || len(pe.Offenders) != maxReportedOffenders || pe.More != 2 {
		t.Fatalf("error = %v", err)
	}
	if !strings.Contains(err.Error(), "and 2 more") {
		t.Fatalf("message %q does not count the rest", err)
	}
}

func TestPostRendererRequiresIdentity(t *testing.T) {
	if _, err := (&PostRenderer{Namespace: "matr-ext-x"}).Run(bytes.NewBufferString("")); err == nil {
		t.Fatal("post-renderer without an extension name ran")
	}
}

// FuzzPostRenderer：渲染结果来自 chart（成员集群上已验签，hub 上不验签，都按外来内容对待）。不变式：不
// panic；接受时，把输出按 Helm 建对象的路径（cli-runtime 的资源构造器 Unstructured().Flatten()，Helm 的
// kube.Client.Build 用的就是它）解码，得到的每个对象都不是 Namespace 或 CRD、没有落在 release 命名空间
// 之外、Pod 模板的镜像都钉在仓库与 digest 上，并且带扩展标签。断言读的是 Helm 的解码结果，不是后渲染器
// 自己用的 kyaml：两者对同一段 YAML 的理解不同时，这里能看出来。
func FuzzPostRenderer(f *testing.F) {
	f.Add(deployment("d", pinned("registry.k8s.io/pause")))
	f.Add(doc("x/templates/ns.yaml", "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: other\n"))
	f.Add("apiVersion: v1\nkind: List\nitems: []\n")
	f.Add(configMapWithItems)
	f.Add("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: c\n  <<: {namespace: kube-system}\n")
	f.Add("---\n---\n")
	f.Add("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: [x\n")
	r := testRenderer()
	imageRE := ImagePattern(r.ImageRegistry)
	f.Fuzz(func(t *testing.T, in string) {
		out, err := testRenderer().Run(bytes.NewBufferString(in))
		if err != nil {
			return
		}
		infos, err := resource.NewLocalBuilder().ContinueOnError().Unstructured().Flatten().
			Stream(strings.NewReader(out.String()), "fuzz").Do().Infos()
		if err != nil {
			t.Fatalf("accepted output does not decode the way Helm decodes it: %v\n%s", err, out)
		}
		for _, info := range infos {
			u, ok := info.Object.(*unstructured.Unstructured)
			if !ok {
				t.Fatalf("accepted output decodes to %T", info.Object)
			}
			gvk := u.GroupVersionKind()
			switch {
			case gvk.Group == "" && gvk.Kind == "Namespace":
				t.Fatalf("accepted a Namespace %q", u.GetName())
			case gvk.Group == "apiextensions.k8s.io" && gvk.Kind == "CustomResourceDefinition":
				t.Fatalf("accepted a CRD %q", u.GetName())
			}
			if ns := u.GetNamespace(); ns != "" && ns != r.Namespace {
				t.Fatalf("accepted %s %q in namespace %q", gvk.Kind, u.GetName(), ns)
			}
			if path, ok := podSpecPaths[gvk.GroupKind()]; ok {
				for _, list := range []string{"initContainers", "containers", "ephemeralContainers"} {
					cs, _, _ := unstructured.NestedSlice(u.Object, append(slices.Clone(path), list)...)
					for _, c := range cs {
						image, _, _ := unstructured.NestedString(c.(map[string]any), "image")
						if !imageRE.MatchString(image) {
							t.Fatalf("accepted %s %q with image %q", gvk.Kind, u.GetName(), image)
						}
					}
				}
			}
			if u.GetLabels()[LabelExtensionName] != r.Extension {
				t.Fatalf("object %s %q not labeled: %v", gvk.Kind, u.GetName(), u.GetLabels())
			}
		}
	})
}
