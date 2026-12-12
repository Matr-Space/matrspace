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

package compile

import (
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

func TestParseImpersonators(t *testing.T) {
	got, err := ParseImpersonators(ss(
		"console=matr-platform/matr-hub-impersonator-console",
		"mcp=matr-platform/matr-hub-impersonator-mcp",
		"console=matr-platform/matr-hub-impersonator-console", // 重复只算一次
		"console=other/extra",
	))
	if err != nil {
		t.Fatal(err)
	}
	want := Impersonators{
		names.ChannelConsole: {serviceAccount("matr-platform", "matr-hub-impersonator-console"), serviceAccount("other", "extra")},
		names.ChannelMCP:     {serviceAccount("matr-platform", "matr-hub-impersonator-mcp")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParseImpersonators = %v, want %v", got, want)
	}
	if ch := got.Channels(); !reflect.DeepEqual(ch, []names.Channel{names.ChannelConsole, names.ChannelMCP}) {
		t.Errorf("Channels = %v", ch)
	}
	if empty, err := ParseImpersonators(nil); err != nil || len(empty) != 0 || len(empty.Channels()) != 0 {
		t.Errorf("ParseImpersonators(nil) = %v, %v", empty, err)
	}

	for _, bad := range []string{
		"console",                   // 没有 =
		"console=matr-platform",     // 没有 /
		"ops=matr-platform/x",       // 未知通道
		"=matr-platform/x",          // 空通道
		"console=/x",                // 空命名空间
		"console=matr-platform/",    // 空名字
		"console=Matr/x",            // 命名空间不是 DNS 标签
		"console=matr-platform/x y", // 名字不是 DNS 子域名
		"console=a.b/x",             // 命名空间不能带点
		"mcp=matr-platform/x/y",     // 名字里有 /
	} {
		if _, err := ParseImpersonators([]string{bad}); err == nil {
			t.Errorf("ParseImpersonators(%q): expected an error", bad)
		}
	}
}

func TestDefaultImpersonators(t *testing.T) {
	hub := DefaultHubImpersonators()[names.ChannelConsole]
	member := DefaultMemberImpersonators()[names.ChannelConsole]
	if len(hub) != 1 || hub[0] != serviceAccount("matr-platform", "matr-hub-impersonator-console") {
		t.Errorf("hub default = %v", hub)
	}
	if len(member) != 1 || member[0] != serviceAccount("matr-system", "matr-impersonator-console") {
		t.Errorf("member default = %v", member)
	}
}

func TestOptionsValidate(t *testing.T) {
	if err := DefaultOptions().validate(); err != nil {
		t.Fatalf("defaults invalid: %v", err)
	}
	for _, tc := range []struct {
		name   string
		modify func(*Options)
	}{
		{"zero shard names", func(o *Options) { o.MaxShardNames = 0 }},
		{"tiny shard bytes", func(o *Options) { o.MaxShardBytes = 100 }},
		{"zero group budget", func(o *Options) { o.GroupListBudget = 0 }},
		{"negative binding budget", func(o *Options) { o.RoleBindingBudget = -1 }},
		{"unknown channel", func(o *Options) { o.HubImpersonators = Impersonators{"ops": {serviceAccount("a", "b")}} }},
		{"not a ServiceAccount", func(o *Options) {
			o.HubImpersonators = Impersonators{names.ChannelConsole: {{Kind: rbacv1.UserKind, Name: "u"}}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := DefaultOptions()
			tc.modify(&o)
			if err := o.validate(); err == nil {
				t.Error("expected an error")
			}
			if _, err := Compile(&Snapshot{}, o); err == nil {
				t.Error("Compile accepted invalid options")
			}
		})
	}
}

func TestProfileOf(t *testing.T) {
	for _, tc := range []struct {
		spec clusterv1alpha1.ClusterSpec
		want Profile
	}{
		{clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeHub}, ProfileHub},
		// Hub 类型不看 agent 的档位。
		{clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeHub,
			Agent: &clusterv1alpha1.AgentSpec{PrivilegeProfile: clusterv1alpha1.PrivilegeProfileRestricted}}, ProfileHub},
		{clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeManaged}, ProfileFull},
		{clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeManaged,
			Agent: &clusterv1alpha1.AgentSpec{PrivilegeProfile: clusterv1alpha1.PrivilegeProfileFull}}, ProfileFull},
		{clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeSelfBuilt, Agent: &clusterv1alpha1.AgentSpec{}}, ProfileFull},
		{clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeManaged,
			Agent: &clusterv1alpha1.AgentSpec{PrivilegeProfile: clusterv1alpha1.PrivilegeProfileRestricted}}, ProfileRestricted},
	} {
		if got := ProfileOf(&clusterv1alpha1.Cluster{Spec: tc.spec}); got != tc.want {
			t.Errorf("ProfileOf(%+v) = %s, want %s", tc.spec, got, tc.want)
		}
	}
}

func TestCompileRejectsDuplicates(t *testing.T) {
	s := catalogSnapshot(t)
	s.GlobalRoles = append(s.GlobalRoles, s.GlobalRoles[0])
	s.ProjectRoleBindings = append(s.ProjectRoleBindings,
		iamv1alpha1.ProjectRoleBinding{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "b"}},
		iamv1alpha1.ProjectRoleBinding{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "b"}},
		// 不同命名空间里同名的绑定不算重名。
		iamv1alpha1.ProjectRoleBinding{ObjectMeta: metav1.ObjectMeta{Namespace: "other", Name: "b"}},
	)
	_, err := Compile(s, DefaultOptions())
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{`duplicate GlobalRole "platform-admin"`, `duplicate ProjectRoleBinding "ns/b"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "other/b") {
		t.Errorf("bindings in different namespaces reported as duplicates: %v", err)
	}
}

func TestBudgetReason(t *testing.T) {
	for _, tc := range []struct {
		used, budget int32
		want         string
	}{
		{0, 100, clusterv1alpha1.BudgetReasonWithinLimit},
		{79, 100, clusterv1alpha1.BudgetReasonWithinLimit},
		{80, 100, clusterv1alpha1.BudgetReasonNearLimit},
		{99, 100, clusterv1alpha1.BudgetReasonNearLimit},
		{100, 100, clusterv1alpha1.BudgetReasonExhausted},
		{150, 100, clusterv1alpha1.BudgetReasonExhausted},
		{3999, 5000, clusterv1alpha1.BudgetReasonWithinLimit},
		{4000, 5000, clusterv1alpha1.BudgetReasonNearLimit},
		{0, 0, clusterv1alpha1.BudgetReasonExhausted},
		{1 << 30, 1<<31 - 1, clusterv1alpha1.BudgetReasonWithinLimit}, // 不溢出
	} {
		if got := BudgetReason(tc.used, tc.budget); got != tc.want {
			t.Errorf("BudgetReason(%d, %d) = %s, want %s", tc.used, tc.budget, got, tc.want)
		}
	}
}

func TestUnstructured(t *testing.T) {
	objs, err := Unstructured(
		newClusterRole("r", []rbacv1.PolicyRule{pr(ss(""), ss("pods"), ss("get"))}, nil),
		&corev1.Namespace{TypeMeta: namespaceType, ObjectMeta: metav1.ObjectMeta{Name: "ns", Labels: map[string]string{"a": "b"}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range objs {
		md := u.Object["metadata"].(map[string]any)
		if _, ok := md["creationTimestamp"]; ok {
			t.Errorf("%s: creationTimestamp kept: %v", u.GetKind(), md)
		}
		for _, f := range []string{"spec", "status"} {
			if _, ok := u.Object[f]; ok {
				t.Errorf("%s: empty %s kept", u.GetKind(), f)
			}
		}
	}
	if objs[0].GetAPIVersion() != "rbac.authorization.k8s.io/v1" || objs[1].GetKind() != "Namespace" {
		t.Errorf("type meta lost: %v / %v", objs[0].GroupVersionKind(), objs[1].GroupVersionKind())
	}
	// 没有 TypeMeta 的对象是调用方的错，拒绝而不是写出没有 kind 的内容。
	if _, err := Unstructured(&rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "x"}}); err == nil {
		t.Error("expected an error for an object without apiVersion and kind")
	}
	var _ runtime.Object = objs[0]
}
