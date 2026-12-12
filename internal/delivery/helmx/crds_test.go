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
