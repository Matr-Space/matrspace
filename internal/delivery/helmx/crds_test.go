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
	"slices"
	"strings"
	"testing"

	"helm.sh/helm/v4/pkg/chart/common"
	chart "helm.sh/helm/v4/pkg/chart/v2"
)

const crdV1 = `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: probes.e2e.matrspace.com
spec:
  group: e2e.matrspace.com
  names: {kind: Probe, plural: probes}
  scope: Namespaced
  versions:
  - name: v1alpha1
    served: true
    storage: true
    schema:
      openAPIV3Schema: {type: object, x-kubernetes-preserve-unknown-fields: true}
`

func chartWithCRDs(files map[string]string, sub ...*chart.Chart) *chart.Chart {
	ch := &chart.Chart{Metadata: &chart.Metadata{APIVersion: chart.APIVersionV2, Name: "e2e-probe", Version: "0.1.0"}}
	for name, data := range files {
		ch.Files = append(ch.Files, &common.File{Name: name, Data: []byte(data)})
	}
	for _, s := range sub {
		ch.AddDependency(s)
	}
	return ch
}

func TestCRDsFromChart(t *testing.T) {
	other := `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: widgets.e2e.matrspace.com
spec: {}
`
	sub := chartWithCRDs(map[string]string{"crds/widgets.yaml": other})
	sub.Metadata.Name = "sub"
	ch := chartWithCRDs(map[string]string{"crds/probes.yaml": crdV1, "templates/cm.yaml": "kind: ConfigMap"}, sub)
	crds, err := CRDsFromChart(ch)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, c := range crds {
		names[c.GetName()] = true
	}
	if len(crds) != 2 || !names["probes.e2e.matrspace.com"] || !names["widgets.e2e.matrspace.com"] {
		t.Fatalf("CRDs = %v (subchart CRDs must be included)", names)
	}

	for desc, files := range map[string]map[string]string{
		"v1beta1 CRD":         {"crds/a.yaml": "apiVersion: apiextensions.k8s.io/v1beta1\nkind: CustomResourceDefinition\nmetadata:\n  name: a.example.com\n"},
		"not a CRD":           {"crds/a.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\n"},
		"no name":             {"crds/a.yaml": "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata: {}\n"},
		"duplicate in a file": {"crds/a.yaml": crdV1 + "---\n" + crdV1},
		"malformed YAML":      {"crds/a.yaml": "apiVersion: [\n"},
	} {
		if _, err := CRDsFromChart(chartWithCRDs(files)); ReasonOf(err) != ReasonChartInvalid {
			t.Errorf("%s: error = %v, want %s", desc, err, ReasonChartInvalid)
		}
	}
	// 空文档与多文档文件。
	crds, err = CRDsFromChart(chartWithCRDs(map[string]string{"crds/a.yaml": "---\n" + crdV1 + "---\n"}))
	if err != nil || len(crds) != 1 {
		t.Fatalf("CRDs = %v, %v", crds, err)
	}
}

// TestEnabledCRDs：按 condition 或 tags 关掉的子 chart 的 crds/ 不算进来（Helm 的 install 与 upgrade 在读
// crds/ 之前处理依赖），开着的照算；vals 不被改动。
func TestEnabledCRDs(t *testing.T) {
	nfdCRD := strings.ReplaceAll(strings.ReplaceAll(crdV1, "probes.e2e", "nodefeatures.nfd"), "e2e.matrspace.com", "nfd.matrspace.com")
	nfdCRD = strings.ReplaceAll(nfdCRD, "{kind: Probe, plural: probes}", "{kind: NodeFeature, plural: nodefeatures}")
	hamiCRD := strings.ReplaceAll(strings.ReplaceAll(crdV1, "probes.e2e", "devices.hami"), "e2e.matrspace.com", "hami.matrspace.com")
	hamiCRD = strings.ReplaceAll(hamiCRD, "{kind: Probe, plural: probes}", "{kind: Device, plural: devices}")
	build := func() *chart.Chart {
		nfd := chartWithCRDs(map[string]string{"crds/nfd.yaml": nfdCRD})
		nfd.Metadata.Name = "nfd"
		hami := chartWithCRDs(map[string]string{"crds/hami.yaml": hamiCRD})
		hami.Metadata.Name = "hami"
		ch := chartWithCRDs(map[string]string{"crds/probes.yaml": crdV1}, nfd, hami)
		ch.Metadata.Dependencies = []*chart.Dependency{
			{Name: "nfd", Version: "0.1.0", Condition: "nfd.enabled"},
			{Name: "hami", Version: "0.1.0", Tags: []string{"scheduler"}},
		}
		ch.Values = map[string]any{"nfd": map[string]any{"enabled": true}}
		return ch
	}
	names := func(vals map[string]any) []string {
		t.Helper()
		crds, err := EnabledCRDs(build(), vals)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range crds {
			out = append(out, c.GetName())
		}
		slices.Sort(out)
		return out
	}
	all := []string{"devices.hami.matrspace.com", "nodefeatures.nfd.matrspace.com", "probes.e2e.matrspace.com"}
	if got := names(map[string]any{}); !slices.Equal(got, all) {
		t.Fatalf("defaults: %v, want %v", got, all)
	}
	off := map[string]any{"nfd": map[string]any{"enabled": false}}
	if got := names(off); !slices.Equal(got, []string{"devices.hami.matrspace.com", "probes.e2e.matrspace.com"}) {
		t.Fatalf("nfd.enabled=false: %v", got)
	}
	if off["nfd"].(map[string]any)["enabled"] != false || len(off) != 1 {
		t.Fatalf("vals were modified: %v", off)
	}
	if got := names(map[string]any{"tags": map[string]any{"scheduler": false}}); !slices.Equal(got, []string{"nodefeatures.nfd.matrspace.com", "probes.e2e.matrspace.com"}) {
		t.Fatalf("tags.scheduler=false: %v", got)
	}
	// 未处理的 chart 上 CRDsFromChart 仍返回全部（它不看 values）。
	if crds, err := CRDsFromChart(build()); err != nil || len(crds) != 3 {
		t.Fatalf("CRDsFromChart = %d, %v", len(crds), err)
	}
	if _, err := EnabledCRDs(nil, nil); ReasonOf(err) != ReasonChartInvalid {
		t.Fatalf("nil chart = %v", err)
	}
}
