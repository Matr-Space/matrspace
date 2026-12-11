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

package iam

import (
	ctrl "sigs.k8s.io/controller-runtime"

	"matrspace.com/matrspace/internal/controllers"
)

// 本包的控制器在这里登记到 matr-controller-manager 的登记表（internal/controllers/registry.go）。
func init() {
	controllers.Register(ControllerName, func(mgr ctrl.Manager, _ controllers.Options) error {
		return (&UserReconciler{Client: mgr.GetClient()}).SetupWithManager(mgr)
	})
	controllers.Register(MCPAccessPolicyControllerName, func(mgr ctrl.Manager, _ controllers.Options) error {
		return (&MCPAccessPolicyReconciler{Client: mgr.GetClient()}).SetupWithManager(mgr)
	})
}
