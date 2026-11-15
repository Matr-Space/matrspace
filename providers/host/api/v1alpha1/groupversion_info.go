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

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var (
	// GroupVersion 是本包注册对象所用的组与版本。
	GroupVersion = schema.GroupVersion{Group: "infrastructure.cluster.x-k8s.io", Version: "v1alpha1"}

	// SchemeBuilder 收集把本包的类型注册进 runtime.Scheme 的函数，各类型在自己的 init() 里调用
	// Register。API 包只依赖 k8s.io/apimachinery，不用 controller-runtime 的 scheme.Builder
	// （controller-runtime v0.25 起已弃用它，理由是 API 包应当容易被引用、依赖尽量少）。
	SchemeBuilder = runtime.NewSchemeBuilder(addGroupVersion)

	// AddToScheme 把本包的全部类型加入给定的 runtime.Scheme。
	AddToScheme = SchemeBuilder.AddToScheme
)

// addGroupVersion 为本组版本注册公共的元数据类型（ListOptions 等）。
func addGroupVersion(s *runtime.Scheme) error {
	metav1.AddToGroupVersion(s, GroupVersion)
	return nil
}

// knownTypes 返回把给定对象注册到 GroupVersion 的函数，供各类型的 init() 交给 SchemeBuilder.Register。
func knownTypes(objects ...runtime.Object) func(*runtime.Scheme) error {
	return func(s *runtime.Scheme) error {
		s.AddKnownTypes(GroupVersion, objects...)
		return nil
	}
}
