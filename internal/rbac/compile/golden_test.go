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
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/yaml"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
)

// 黄金文件在 testdata/golden/ 下。内置目录或编译规则改动后，先确认改动是有意的，再重新生成：
//
//	go test ./internal/rbac/compile -run TestGolden -update
//
// 生成的文件随改动一起提交，评审看文件的差异就知道下发内容怎样变了。
var update = flag.Bool("update", false, "rewrite the golden files under testdata/golden")

const goldenHeader = "# 由 internal/rbac/compile 的 TestGolden 生成，不要手改：go test ./internal/rbac/compile -run TestGolden -update\n"

func checkGolden(t *testing.T, name string, v any) {
	t.Helper()
	b, err := yaml.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %s: %v", name, err)
	}
	got := append([]byte(goldenHeader), b...)
	path := filepath.Join("testdata", "golden", name)
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s (run with -update to create it): %v", path, err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from the golden file; if the change is intended, rerun with -update and review the diff.\n%s",
			path, lineDiff(string(want), string(got)))
	}
}

// lineDiff 给出第一处不同的行附近，免得失败信息是两个整文件。
func lineDiff(want, got string) string {
	wl, gl := bytes.Split([]byte(want), []byte("\n")), bytes.Split([]byte(got), []byte("\n"))
	for i := 0; i < len(wl) || i < len(gl); i++ {
		var w, g []byte
		if i < len(wl) {
			w = wl[i]
		}
		if i < len(gl) {
			g = gl[i]
		}
		if !bytes.Equal(w, g) {
			return "line " + itoa(i+1) + ":\n  golden: " + string(w) + "\n  got:    " + string(g)
		}
	}
	return ""
}

func itoa(i int) string {
	b, _ := yaml.Marshal(i)
	return string(bytes.TrimSpace(b))
}

func toU[T runtime.Object](t *testing.T, objs []T) []*unstructured.Unstructured {
	t.Helper()
	in := make([]runtime.Object, len(objs))
	for i, o := range objs {
		in[i] = o
	}
	out, err := Unstructured(in...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

type hubView struct {
	ClusterRoles        []*unstructured.Unstructured `json:"clusterRoles"`
	Roles               []*unstructured.Unstructured `json:"roles"`
	ClusterRoleBindings []*unstructured.Unstructured `json:"clusterRoleBindings"`
	RoleBindings        []*unstructured.Unstructured `json:"roleBindings"`
	GroupShards         []shardView                  `json:"groupShards"`
	ShardRoles          []*unstructured.Unstructured `json:"shardRoles"`
	ShardBindings       []*unstructured.Unstructured `json:"shardBindings"`
	GroupNames          int32                        `json:"groupNames"`
	GroupNameBudget     int32                        `json:"groupNameBudget"`
}

type shardView struct {
	Name   string   `json:"name"`
	Groups []string `json:"groups"`
}

func shardViews(shards []GroupShard) []shardView {
	out := make([]shardView, len(shards))
	for i, s := range shards {
		out[i] = shardView{s.Name, s.Groups}
	}
	return out
}

func viewHub(t *testing.T, h *HubProducts) hubView {
	return hubView{
		ClusterRoles:        toU(t, h.ClusterRoles),
		Roles:               toU(t, h.Roles),
		ClusterRoleBindings: toU(t, h.ClusterRoleBindings),
		RoleBindings:        toU(t, h.RoleBindings),
		GroupShards:         shardViews(h.GroupShards),
		ShardRoles:          toU(t, h.ShardRoles),
		ShardBindings:       toU(t, h.ShardBindings),
		GroupNames:          h.GroupNames,
		GroupNameBudget:     h.GroupNameBudget,
	}
}

type clusterView struct {
	Cluster                string                            `json:"cluster"`
	Profile                Profile                           `json:"profile"`
	TenantRoles            []*unstructured.Unstructured      `json:"tenant.roles"`
	TenantCluster          []*unstructured.Unstructured      `json:"tenant.cluster"`
	SystemAdmin            []*unstructured.Unstructured      `json:"system.admin"`
	Workspaces             []workspaceView                   `json:"tenant.ws"`
	ImpersonationGroups    []shardView                       `json:"impersonationGroups"`
	HubEnvironmentBindings []*unstructured.Unstructured      `json:"hubEnvironmentBindings"`
	RBAC                   clusterv1alpha1.ClusterRBACStatus `json:"rbac"`
	Undelivered            []map[string]string               `json:"undelivered"`
	Skipped                []map[string]string               `json:"skipped"`
}

type workspaceView struct {
	Workspace    string                       `json:"workspace"`
	WorkspaceUID string                       `json:"workspaceUID"`
	Objects      []*unstructured.Unstructured `json:"objects"`
}

func viewCluster(t *testing.T, p *ClusterProducts) clusterView {
	v := clusterView{
		Cluster:                p.Cluster,
		Profile:                p.Profile,
		TenantRoles:            toU(t, p.Roles),
		TenantCluster:          toU(t, p.ClusterBindings),
		SystemAdmin:            append(toU(t, p.AdminRoles), toU(t, p.AdminBindings)...),
		ImpersonationGroups:    shardViews(p.ImpersonationGroups),
		HubEnvironmentBindings: toU(t, p.HubEnvironmentBindings),
		RBAC:                   p.RBAC,
	}
	for i := range p.Workspaces {
		w := &p.Workspaces[i]
		v.Workspaces = append(v.Workspaces, workspaceView{w.Workspace, w.WorkspaceUID, toU(t, w.Objects())})
	}
	for _, u := range p.Undelivered {
		v.Undelivered = append(v.Undelivered, map[string]string{"role": u.Role.String(), "reason": u.Reason})
	}
	for _, s := range p.Skipped {
		v.Skipped = append(v.Skipped, map[string]string{"workspace": s.Workspace, "project": s.Project, "namespace": s.Namespace, "reason": s.Reason})
	}
	return v
}

type roleView struct {
	Role               string              `json:"role"`
	Reason             string              `json:"reason"`
	Message            string              `json:"message,omitempty"`
	EffectiveTemplates []string            `json:"effectiveTemplates"`
	Hub                []rbacv1.PolicyRule `json:"hub"`
	ScopeObject        []rbacv1.PolicyRule `json:"scopeObject"`
	Member             []rbacv1.PolicyRule `json:"member"`
	Full               map[string]string   `json:"full"`
	HubType            map[string]string   `json:"hubType"`
}

func viewClassification(c Classification) map[string]string {
	out := map[string]string{}
	for k, v := range map[string]string{"member": string(c.Member), "memberReason": c.MemberReason,
		"clusterAdmin": string(c.ClusterAdmin), "clusterAdminReason": c.ClusterAdminReason} {
		if v != "" {
			out[k] = v
		}
	}
	return out
}

// TestGolden 对内置目录与标准场景核对编译产物：每个内置角色展平后的规则与在两个档位上的去向，hub 产物，
// Hub 类型集群与完整档纳管集群的成员产物（tenancy 规格 §19.1）。
func TestGolden(t *testing.T) {
	c := compileFixture(t, standardFixture(t).s)

	var roles []roleView
	for _, r := range c.Roles() {
		f, _ := c.Flat(r.Key)
		roles = append(roles, roleView{
			Role: r.Key.String(), Reason: r.Reason, Message: r.Message, EffectiveTemplates: r.EffectiveTemplates,
			Hub: f.Hub, ScopeObject: f.ScopeObject, Member: f.Member,
			Full: viewClassification(Classify(f, ProfileFull)), HubType: viewClassification(Classify(f, ProfileHub)),
		})
	}
	checkGolden(t, "roles.yaml", roles)
	checkGolden(t, "hub.yaml", viewHub(t, mustHub(t, c)))
	checkGolden(t, "cluster-host.yaml", viewCluster(t, mustCluster(t, c, clusterv1alpha1.HubClusterName)))
	checkGolden(t, "cluster-prod.yaml", viewCluster(t, mustCluster(t, c, "prod")))
	undelivered := map[string][]iamv1alpha1.UndeliveredCluster{}
	for k, v := range c.UndeliveredClusters() {
		undelivered[k.String()] = v
	}
	checkGolden(t, "undelivered.yaml", undelivered)
}
