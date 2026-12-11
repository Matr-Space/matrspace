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

// 与其他包、chart 里同一批名字的比对放在外部测试包：租户控制器、断言等包以后要从本包取名字（租户规格
// §7.3、§7.4），包内测试再引用它们就成了测试的引用环。哪个包改成引用本包，这里对应的比对就可以删掉。
package names_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/assertion"
	tenantcontroller "matrspace.com/matrspace/internal/controllers/tenant"
	"matrspace.com/matrspace/internal/rbac/names"
)

// TestConsistentWithExistingConstants 核对仓库里其他地方已有的同一批名字，免得两处各改各的。
func TestConsistentWithExistingConstants(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{names.Prefix, assertion.Prefix},
		{string(names.ChannelConsole), string(assertion.ChannelConsole)},
		{string(names.ChannelMCP), string(assertion.ChannelMCP)},
		{names.GlobalGroup("platform-admin"), iamv1alpha1.GlobalRoleGroup("platform-admin")},
		{names.IdentityNamespace, iamv1alpha1.IdentityNamespace},
		{names.WorkspaceNamespace("shop"), tenantv1alpha1.WorkspaceNamespacePrefix + "shop"},
		{names.ClusterNamespace("prod"), clusterv1alpha1.NamespacePrefix + "prod"},
		{strconv.Itoa(names.MaxClusterNameLength), strconv.Itoa(clusterv1alpha1.MaxClusterNameLength)},
		{names.ServiceAccountAgent, clusterv1alpha1.AgentServiceAccount},
		// 企业空间分片的归属标签值与 BD 名同前缀，只是名字换成 UID。
		{names.TenantWorkspaceOwner("x"), deliveryv1alpha1.TenantWorkspacePrefix + "x"},
		{names.ImpersonatorRole(names.SideMember, names.ChannelConsole, names.ImpersonatorEnvironment), tenantcontroller.ImpersonatorEnvironmentRole},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
}

// TestChartUsesTheseNames 检查 hub chart 里 impersonator 的对象名与本包一致（chart 是 Helm 模板，这里只查
// 名字出现在模板文本里）。
func TestChartUsesTheseNames(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "charts", "matrspace", "templates", "impersonation.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, n := range []string{
		names.ImpersonatorRole(names.SideHub, names.ChannelConsole, names.ImpersonatorIdentity),
		names.ImpersonatorRole(names.SideHub, names.ChannelConsole, names.ImpersonatorCeiling),
		names.ImpersonatorRole(names.SideMember, names.ChannelConsole, names.ImpersonatorIdentity),
		names.ImpersonatorRole(names.SideMember, names.ChannelConsole, names.ImpersonatorHubRead),
		names.ImpersonatorRole(names.SideMember, names.ChannelConsole, names.ImpersonatorEnvironment),
		names.ImpersonatorServiceAccount(names.SideHub, names.ChannelConsole),
		names.ImpersonatorServiceAccount(names.SideMember, names.ChannelConsole),
	} {
		if !strings.Contains(text, n) {
			t.Errorf("charts/matrspace/templates/impersonation.yaml does not mention %q", n)
		}
	}
}

// TestParseGroupRejectsAssertionAudience 检查断言的受众不会被当成组：两者同前缀，段数不同。
func TestParseGroupRejectsAssertionAudience(t *testing.T) {
	aud := assertion.Audience("0123456789ab")
	if s, ok := names.ParseGroup(aud); ok {
		t.Errorf("ParseGroup(%q) = %+v, want rejection", aud, s)
	}
}
