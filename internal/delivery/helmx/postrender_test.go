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
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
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

// FuzzPostRenderer：渲染结果来自 chart（已验签，但仍是外来内容）。不变式：不 panic；接受时输出里每个对象
// 都带扩展标签，且没有 Namespace、CRD 与 List。
func FuzzPostRenderer(f *testing.F) {
	f.Add(deployment("d", pinned("registry.k8s.io/pause")))
	f.Add(doc("x/templates/ns.yaml", "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: other\n"))
	f.Add("apiVersion: v1\nkind: List\nitems: []\n")
	f.Add("---\n---\n")
	f.Add("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: [x\n")
	f.Fuzz(func(t *testing.T, in string) {
		out, err := testRenderer().Run(bytes.NewBufferString(in))
		if err != nil {
			return
		}
		nodes, err := kio.ParseAll(out.String())
		if err != nil {
			t.Fatalf("output does not parse: %v\n%s", err, out)
		}
		for _, n := range nodes {
			if n.IsNilOrEmpty() {
				continue
			}
			meta, err := n.GetMeta()
			if err != nil {
				continue
			}
			switch meta.Kind {
			case "Namespace", "CustomResourceDefinition":
				if meta.APIVersion == "v1" || strings.HasPrefix(meta.APIVersion, "apiextensions.k8s.io/") {
					t.Fatalf("accepted %s/%s", meta.APIVersion, meta.Kind)
				}
			}
			if meta.Labels[LabelExtensionName] != "e2e-probe" {
				t.Fatalf("object %s %q not labelled: %v", meta.Kind, meta.Name, meta.Labels)
			}
		}
	})
}
