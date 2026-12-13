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

package helmx_test

import (
	"testing"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/delivery/componentname"
	"matrspace.com/matrspace/internal/delivery/helmx"
)

// TestNamesMatchAPI 是批次 1 整合的跨项核对：阶段一的字段管理者、标签、注解与名字前缀在 API 包
// （X3-W1，api/delivery/v1alpha1）、Helm 引擎（X3-W3，本包）与组件命名（componentname）里各写了一份，
// 都是阶段二接管与成员集群护栏要认的契约（集成计划 §12.2.3；RFC 0003 §12.3）。三处必须逐字相同。
func TestNamesMatchAPI(t *testing.T) {
	for _, tc := range []struct{ what, got, want string }{
		{"field manager helm", helmx.FieldManagerHelm, deliveryv1alpha1.FieldManagerHelm},
		{"field manager extension", helmx.FieldManagerExtension, deliveryv1alpha1.FieldManagerExtension},
		{"extension name label", helmx.LabelExtensionName, deliveryv1alpha1.LabelExtensionName},
		{"installation-uid annotation", helmx.AnnotationInstallationUID, deliveryv1alpha1.AnnotationInstallationUID},
		{"extension state label", helmx.LabelExtensionState, deliveryv1alpha1.LabelExtensionState},
		{"uninstalled state", helmx.StateUninstalled, deliveryv1alpha1.ExtensionStateUninstalled},
		{"bundledeployment label", helmx.LabelBundleDeployment, deliveryv1alpha1.LabelBundleDeployment},
		{"owner label", helmx.LabelOwner, deliveryv1alpha1.LabelOwner},
		{"registry pull secret", helmx.RegistryPullSecretName, deliveryv1alpha1.RegistryPullSecretName},
		{"pod security restricted", helmx.PodSecurityRestricted, string(deliveryv1alpha1.PodSecurityRestricted)},
		{"pod security baseline", helmx.PodSecurityBaseline, string(deliveryv1alpha1.PodSecurityBaseline)},
		{"pod security privileged", helmx.PodSecurityPrivileged, string(deliveryv1alpha1.PodSecurityPrivileged)},
		{"component BD prefix", componentname.BDPrefix, deliveryv1alpha1.ComponentBDPrefix},
		{"values secret prefix", componentname.ValuesSecretPrefix, deliveryv1alpha1.ValuesSecretPrefix},
		{"extension namespace prefix", componentname.NamespacePrefix, deliveryv1alpha1.ExtensionNamespacePrefix},
		{"cluster release suffix", componentname.ClusterSuffix, deliveryv1alpha1.ClusterReleaseSuffix},
		{"installation-uid prefix", componentname.InstallationUIDPrefix, deliveryv1alpha1.InstallationUIDStage1Prefix},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: %q here, %q in api/delivery/v1alpha1", tc.what, tc.got, tc.want)
		}
	}
	if helmx.DefaultTimeout != deliveryv1alpha1.DefaultComponentTimeout || helmx.MaxTimeout != deliveryv1alpha1.MaxComponentTimeout {
		t.Errorf("timeouts: default %v, max %v here; %v, %v in api/delivery/v1alpha1",
			helmx.DefaultTimeout, helmx.MaxTimeout, deliveryv1alpha1.DefaultComponentTimeout, deliveryv1alpha1.MaxComponentTimeout)
	}
	// 由名字算出的 CRD 注解值也要与 API 的前缀一致。
	if got, want := componentname.InstallationUID("obs"), deliveryv1alpha1.InstallationUIDStage1Prefix+"obs"; got != want {
		t.Errorf("InstallationUID(obs) = %q, want %q", got, want)
	}
}
