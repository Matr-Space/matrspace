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

package system

import (
	_ "embed" // About API 的 CRD
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

// aboutCRDYAML 是 About API（KEP-2149）的 ClusterProperty CRD，来源与许可见文件头与 assets/LICENSE.about-api。
//
//go:embed assets/about.k8s.io_clusterproperties.yaml
var aboutCRDYAML []byte

// AboutCRDName 是 About API 的 CRD 名。agent 入网后在成员集群上写 ClusterProperty cluster.clusterset.k8s.io，
// 值为集群 ID（RFC 0002 §4.1），要先有这个 CRD。
const AboutCRDName = "clusterproperties.about.k8s.io"

var aboutCRDObject = mustParseAboutCRD()

func mustParseAboutCRD() *unstructured.Unstructured {
	var m map[string]any
	if err := yaml.Unmarshal(aboutCRDYAML, &m); err != nil {
		panic(fmt.Sprintf("system: parse the embedded About API CRD: %v", err))
	}
	u := &unstructured.Unstructured{Object: m}
	if u.GetKind() != "CustomResourceDefinition" || u.GetName() != AboutCRDName {
		panic(fmt.Sprintf("system: the embedded About API CRD is %s %s", u.GetKind(), u.GetName()))
	}
	return u
}

// aboutCRD 返回 system.about 的内容：About API 的 CRD（新副本）。
//
// 已知的局限：成员集群上若已有别的多集群系统装的同名 CRD，system 类的强制应用会把它改成这一版；版本更旧时
// 可能去掉对方在用的版本。agent 写 ClusterProperty 时发现值不同会报 AboutAPIConflict（RFC 0002 §4.1），CRD
// 本身的冲突在 v0.3.0 没有单独检测（跟进项）。
func aboutCRD() *unstructured.Unstructured { return aboutCRDObject.DeepCopy() }
