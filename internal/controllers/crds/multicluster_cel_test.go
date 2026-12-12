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

package crds

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
	"matrspace.com/matrspace/internal/envtestutil"
)

// TestMulticlusterCRDValidation 在 envtest（真实的 kube-apiserver）上检查多集群与下发几类 CRD 的
// 默认值与校验规则：Cluster、Enrollment、ClusterReport、BundleDeployment、HubEpoch（计划 P0.5a）。
// 重点是 RFC 0002 §4.1 的 C3：clusterID 的不可变规则在 spec 这一层，“先删后写”被拒。
//
// 所有子测试共用一个 envtest，各用自己的对象名。
func TestMulticlusterCRDValidation(t *testing.T) {
	if testing.Short() {
		t.Skip("-short：跳过 envtest 校验测试")
	}
	assets := envtestutil.Assets(t)
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{envtestutil.KernelCRDDir(t)},
		ErrorIfCRDPathMissing: true,
		BinaryAssetsDirectory: assets,
	}
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("启动 envtest 失败：%v", err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("停止 envtest 失败：%v", err)
		}
	})

	s := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		corev1.AddToScheme, clusterv1alpha1.AddToScheme, deliveryv1alpha1.AddToScheme, opsv1alpha1.AddToScheme,
	} {
		if err := add(s); err != nil {
			t.Fatal(err)
		}
	}
	c, err := client.New(cfg, client.Options{Scheme: s})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	const ns = "matr-cluster-prod-2"
	if err := c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}); err != nil {
		t.Fatal(err)
	}

	t.Run("Cluster", func(t *testing.T) { mcTestCluster(ctx, t, c) })
	t.Run("Enrollment", func(t *testing.T) { mcTestEnrollment(ctx, t, c, ns) })
	t.Run("ClusterReport", func(t *testing.T) { mcTestClusterReport(ctx, t, c, ns) })
	t.Run("BundleDeployment", func(t *testing.T) { mcTestBundleDeployment(ctx, t, c, ns) })
	t.Run("HubEpoch", func(t *testing.T) { mcTestHubEpoch(ctx, t, c) })
	t.Run("samples", func(t *testing.T) { mcTestSamples(ctx, t, c) })
}

// mcTestSamples 确认 config/samples 里这几类的样例能被 CRD 接受，样例不随字段变化而失效。
func mcTestSamples(ctx context.Context, t *testing.T, c client.Client) {
	if err := c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "matr-cluster-member-1"}}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cluster_v1alpha1_cluster.yaml", "delivery_v1alpha1_bundledeployment.yaml"} {
		f, err := os.Open(filepath.Join(envtestutil.RootDir(t), "config", "samples", name))
		if err != nil {
			t.Fatal(err)
		}
		obj := &unstructured.Unstructured{}
		err = utilyaml.NewYAMLOrJSONDecoder(f, 4096).Decode(&obj.Object)
		_ = f.Close()
		if err != nil {
			t.Fatalf("%s：%v", name, err)
		}
		mcExpect(t, name, c.Create(ctx, obj), "")
	}
}

// mcExpect 断言一次写入：want 为空时必须成功；否则必须是 Invalid，且错误里含 want。
func mcExpect(t *testing.T, what string, err error, want string) {
	t.Helper()
	switch {
	case want == "" && err != nil:
		t.Fatalf("%s：期望成功，得到 %v", what, err)
	case want != "" && err == nil:
		t.Fatalf("%s：期望被拒（%s），却成功了", what, want)
	case want != "" && !apierrors.IsInvalid(err):
		t.Fatalf("%s：期望 Invalid，得到 %v", what, err)
	case want != "" && !strings.Contains(err.Error(), want):
		t.Fatalf("%s：错误里没有 %q：%v", what, want, err)
	}
}

func mcMergePatch(patch string) client.Patch {
	return client.RawPatch(types.MergePatchType, []byte(patch))
}

func mcTestCluster(ctx context.Context, t *testing.T, c client.Client) {
	const clusterID = "3b8e2f6a-91c4-4d0b-8a7e-2c5f0d9b1e47"
	managed := func(name string, mut func(*clusterv1alpha1.ClusterSpec)) *clusterv1alpha1.Cluster {
		obj := &clusterv1alpha1.Cluster{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec:       clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeManaged},
		}
		if mut != nil {
			mut(&obj.Spec)
		}
		return obj
	}
	capiRef := &clusterv1alpha1.CAPIClusterReference{Namespace: "matr-capi-edge-1", Name: "edge-1", UID: "5d1c6c1e-0f3b-4a3c-9d55-0a4c2f8b7e11"}

	t.Run("create", func(t *testing.T) {
		cases := []struct {
			name string
			obj  *clusterv1alpha1.Cluster
			want string
		}{
			{"managed", managed("ok-managed", nil), ""},
			{"hub may confirm (h1)", &clusterv1alpha1.Cluster{
				ObjectMeta: metav1.ObjectMeta{Name: "ok-hub"},
				Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeHub,
					Impersonation: &clusterv1alpha1.ImpersonationSpec{Mode: clusterv1alpha1.ImpersonationHubLegacyScoped}},
			}, ""},
			{"selfbuilt", &clusterv1alpha1.Cluster{
				ObjectMeta: metav1.ObjectMeta{Name: "ok-selfbuilt"},
				Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeSelfBuilt, CAPIClusterRef: capiRef,
					Registration: &clusterv1alpha1.RegistrationSpec{Approval: clusterv1alpha1.ApprovalAutomatic}},
			}, ""},
			{"restricted and manual", managed("ok-restricted", func(s *clusterv1alpha1.ClusterSpec) {
				s.Agent = &clusterv1alpha1.AgentSpec{PrivilegeProfile: clusterv1alpha1.PrivilegeProfileRestricted,
					UpgradePolicy: clusterv1alpha1.UpgradePolicyManual, CertificateValidity: &metav1.Duration{Duration: 720 * time.Hour}}
				s.Registry = &clusterv1alpha1.RegistrySpec{Endpoint: "registry.example.internal:5000/mirror"}
			}), ""},
			{"name too long", managed(strings.Repeat("a", 51), nil), "cluster name must be a DNS label"},
			{"name with a dot", managed("a.b", nil), "cluster name must be a DNS label"},
			{"capiClusterRef on Managed", managed("bad-capi", func(s *clusterv1alpha1.ClusterSpec) { s.CAPIClusterRef = capiRef }),
				"capiClusterRef is only for SelfBuilt clusters"},
			{"HubLegacyScoped on Managed", managed("bad-h1", func(s *clusterv1alpha1.ClusterSpec) {
				s.Impersonation = &clusterv1alpha1.ImpersonationSpec{Mode: clusterv1alpha1.ImpersonationHubLegacyScoped}
			}), "only a Hub cluster may set impersonation.mode"},
			{"SelfBuilt with Manual approval", &clusterv1alpha1.Cluster{
				ObjectMeta: metav1.ObjectMeta{Name: "bad-sb-manual"},
				Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeSelfBuilt,
					Registration: &clusterv1alpha1.RegistrationSpec{Approval: clusterv1alpha1.ApprovalManual}},
			}, "SelfBuilt clusters are approved Automatically"},
			// registration 给了但没写 approval：CRD 默认值 Manual 先生效，再被规则拒绝。
			{"SelfBuilt with defaulted approval", &clusterv1alpha1.Cluster{
				ObjectMeta: metav1.ObjectMeta{Name: "bad-sb-default"},
				Spec:       clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeSelfBuilt, Registration: &clusterv1alpha1.RegistrationSpec{}},
			}, "SelfBuilt clusters are approved Automatically"},
			{"SelfBuilt with Restricted", &clusterv1alpha1.Cluster{
				ObjectMeta: metav1.ObjectMeta{Name: "bad-sb-restricted"},
				Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeSelfBuilt,
					Agent: &clusterv1alpha1.AgentSpec{PrivilegeProfile: clusterv1alpha1.PrivilegeProfileRestricted, UpgradePolicy: clusterv1alpha1.UpgradePolicyManual}},
			}, "SelfBuilt clusters are approved Automatically and use the Full profile"},
			{"Restricted with Platform upgrades", managed("bad-restricted", func(s *clusterv1alpha1.ClusterSpec) {
				s.Agent = &clusterv1alpha1.AgentSpec{PrivilegeProfile: clusterv1alpha1.PrivilegeProfileRestricted}
			}), "a Restricted agent must use upgradePolicy Manual"},
			{"DigestOnly with Restricted", managed("bad-digestonly", func(s *clusterv1alpha1.ClusterSpec) {
				s.Agent = &clusterv1alpha1.AgentSpec{PrivilegeProfile: clusterv1alpha1.PrivilegeProfileRestricted,
					UpgradePolicy: clusterv1alpha1.UpgradePolicyManual, ArtifactVerification: clusterv1alpha1.ArtifactVerificationDigestOnly}
			}), "artifactVerification DigestOnly is only for the Full profile"},
			{"certificate validity too short", managed("bad-validity-short", func(s *clusterv1alpha1.ClusterSpec) {
				s.Agent = &clusterv1alpha1.AgentSpec{CertificateValidity: &metav1.Duration{Duration: 24 * time.Hour}}
			}), "certificateValidity must be between"},
			{"certificate validity too long", managed("bad-validity-long", func(s *clusterv1alpha1.ClusterSpec) {
				s.Agent = &clusterv1alpha1.AgentSpec{CertificateValidity: &metav1.Duration{Duration: 2161 * time.Hour}}
			}), "certificateValidity must be between"},
			{"registry with a scheme", managed("bad-registry", func(s *clusterv1alpha1.ClusterSpec) {
				s.Registry = &clusterv1alpha1.RegistrySpec{Endpoint: "https://registry.example.internal"}
			}), "endpoint must not include a scheme"},
			// 接管时 clusterID 由管理员给出：UUID 与 alpha.1 的 c-<12 位十六进制> 都收，字符集限为 DNS 标签。
			{"adopt with an alpha.1 ID", managed("ok-adopt-alpha1", func(s *clusterv1alpha1.ClusterSpec) { s.ClusterID = "c-0123456789ab" }), ""},
			{"adopt with a UUID", managed("ok-adopt-uuid", func(s *clusterv1alpha1.ClusterSpec) { s.ClusterID = "7d4c2b19-5e8a-4f63-b0c1-9a2e3f4d5b6c" }), ""},
			{"clusterID with path characters", managed("bad-id-path", func(s *clusterv1alpha1.ClusterSpec) { s.ClusterID = "Evil:ID/../x y" }),
				"spec.clusterID"},
			{"clusterID in upper case", managed("bad-id-upper", func(s *clusterv1alpha1.ClusterSpec) { s.ClusterID = "3B8E2F6A-91C4-4D0B-8A7E-2C5F0D9B1E47" }),
				"spec.clusterID"},
			{"clusterID with a dot", managed("bad-id-dot", func(s *clusterv1alpha1.ClusterSpec) { s.ClusterID = "c-1.ns" }), "spec.clusterID"},
			{"clusterID ending with a dash", managed("bad-id-dash", func(s *clusterv1alpha1.ClusterSpec) { s.ClusterID = "c-" }), "spec.clusterID"},
		}
		for _, tc := range cases {
			mcExpect(t, tc.name, c.Create(ctx, tc.obj), tc.want)
		}

		// pullSecretRef 只有名字：Secret 固定在 matr-cluster-<名>，写不进别的命名空间（如 matr-keys）。
		withNS := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": clusterv1alpha1.GroupVersion.String(), "kind": "Cluster",
			"metadata": map[string]any{"name": "pull-secret-ns"},
			"spec": map[string]any{"type": "Managed", "registry": map[string]any{
				"endpoint":      "registry.example.internal",
				"pullSecretRef": map[string]any{"namespace": "matr-keys", "name": "matr-key-assertion"},
			}},
		}}
		if err := c.Create(ctx, withNS); err != nil {
			t.Fatalf("创建带 pullSecretRef 的 Cluster：%v", err)
		}
		var stored clusterv1alpha1.Cluster
		if err := c.Get(ctx, client.ObjectKey{Name: "pull-secret-ns"}, &stored); err != nil {
			t.Fatal(err)
		}
		ref, _, err := unstructured.NestedMap(withNS.Object, "spec", "registry", "pullSecretRef")
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := ref["namespace"]; ok {
			t.Fatalf("pullSecretRef.namespace 不应被保存：%v", ref)
		}
		if r := stored.Spec.Registry.PullSecretRef; r == nil || r.Name != "matr-key-assertion" {
			t.Fatalf("pullSecretRef 没有按名字保存：%+v", r)
		}

		// 显式写空的 clusterID 不算“未设”，否则之后集群控制器就再也写不进 ID 了。
		raw := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": clusterv1alpha1.GroupVersion.String(), "kind": "Cluster",
			"metadata": map[string]any{"name": "bad-empty-id"},
			"spec":     map[string]any{"type": "Managed", "clusterID": ""},
		}}
		mcExpect(t, "explicit empty clusterID", c.Create(ctx, raw), "spec.clusterID")
	})

	t.Run("defaults", func(t *testing.T) {
		obj := managed("defaults", func(s *clusterv1alpha1.ClusterSpec) {
			s.Registration = &clusterv1alpha1.RegistrationSpec{}
			s.Agent = &clusterv1alpha1.AgentSpec{}
			s.Tenancy = &clusterv1alpha1.ClusterTenancy{}
		})
		if err := c.Create(ctx, obj); err != nil {
			t.Fatal(err)
		}
		var got clusterv1alpha1.Cluster
		if err := c.Get(ctx, client.ObjectKeyFromObject(obj), &got); err != nil {
			t.Fatal(err)
		}
		s := got.Spec
		if s.DeletionPolicy != clusterv1alpha1.DeletionPolicyCleanup || s.Registration.Approval != clusterv1alpha1.ApprovalManual ||
			s.Agent.PrivilegeProfile != clusterv1alpha1.PrivilegeProfileFull || s.Agent.UpgradePolicy != clusterv1alpha1.UpgradePolicyPlatform ||
			s.Agent.ArtifactVerification != clusterv1alpha1.ArtifactVerificationSignature {
			t.Fatalf("默认值不对：%+v %+v %+v", s, s.Registration, s.Agent)
		}
		// 决定 H-2：allowNewEnvironments 没有 CRD 默认值，“未设”与“假”要分得开。
		if s.Tenancy == nil || s.Tenancy.AllowNewEnvironments != nil {
			t.Fatalf("allowNewEnvironments 不应有默认值：%+v", s.Tenancy)
		}
		no := false
		got.Spec.Tenancy.AllowNewEnvironments = &no
		if err := c.Update(ctx, &got); err != nil {
			t.Fatal(err)
		}
		if err := c.Get(ctx, client.ObjectKeyFromObject(obj), &got); err != nil {
			t.Fatal(err)
		}
		if v := got.Spec.Tenancy.AllowNewEnvironments; v == nil || *v {
			t.Fatalf("allowNewEnvironments=false 没有保留：%v", v)
		}
	})

	// RFC 0002 §4.1、附录 A 第 19 条（C3）：从无写成有可以，之后改、删、整个删掉 spec 都被拒。
	t.Run("clusterID is immutable", func(t *testing.T) {
		obj := managed("prod-2", nil)
		if err := c.Create(ctx, obj); err != nil {
			t.Fatal(err)
		}
		obj.Spec.ClusterID = clusterID
		mcExpect(t, "set clusterID", c.Update(ctx, obj), "")

		changed := obj.DeepCopy()
		changed.Spec.ClusterID = "c-0123456789ab"
		mcExpect(t, "change clusterID", c.Update(ctx, changed), "clusterID is immutable once set")

		// “先删后写”的第一步就被拒：字段上的规则管不到删除，spec 层的规则管得到。
		removed := obj.DeepCopy()
		removed.Spec.ClusterID = ""
		mcExpect(t, "delete clusterID by update", c.Update(ctx, removed), "clusterID is immutable once set")
		mcExpect(t, "delete clusterID by merge patch", c.Patch(ctx, obj.DeepCopy(), mcMergePatch(`{"spec":{"clusterID":null}}`)),
			"clusterID is immutable once set")
		mcExpect(t, "delete the whole spec", c.Patch(ctx, obj.DeepCopy(), mcMergePatch(`{"spec":null}`)), "spec: Required value")

		retyped := obj.DeepCopy()
		retyped.Spec.Type = clusterv1alpha1.ClusterTypeSelfBuilt
		mcExpect(t, "change type", c.Update(ctx, retyped), "type is immutable")

		var got clusterv1alpha1.Cluster
		if err := c.Get(ctx, client.ObjectKeyFromObject(obj), &got); err != nil {
			t.Fatal(err)
		}
		if got.Spec.ClusterID != clusterID {
			t.Fatalf("clusterID 被改成了 %q", got.Spec.ClusterID)
		}

		// 状态：新字段可写，阶段只取枚举值。
		got.Status.Phase = clusterv1alpha1.ClusterPhaseConnected
		got.Status.Agent = &clusterv1alpha1.ClusterAgentStatus{Version: "v0.3.0", Contract: 1, JWKSVersion: 1765000000000}
		got.Status.RBAC = &clusterv1alpha1.ClusterRBACStatus{RoleBindings: 12, RoleBindingBudget: 20000, GroupNames: 3, GroupNameBudget: 5000}
		got.Status.Conditions = []metav1.Condition{{
			Type: clusterv1alpha1.ClusterRoleBindingBudget, Status: metav1.ConditionFalse,
			Reason: clusterv1alpha1.BudgetReasonWithinLimit, LastTransitionTime: metav1.Now(),
		}}
		mcExpect(t, "write status", c.Status().Update(ctx, &got), "")
		got.Status.Phase = "Online"
		mcExpect(t, "unknown phase", c.Status().Update(ctx, &got), "status.phase")
	})

	// RFC 0002 §4.5、§12.4：吊销时刻只能往后移；往前移、删掉字段或整个删掉 agent 都会让已吊销的证书
	// 重新有效，一律被拒。
	t.Run("certificatesNotBefore only moves forward", func(t *testing.T) {
		revokedAt := metav1.NewTime(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
		obj := managed("revoked", func(s *clusterv1alpha1.ClusterSpec) {
			s.Agent = &clusterv1alpha1.AgentSpec{CertificatesNotBefore: &revokedAt}
		})
		if err := c.Create(ctx, obj); err != nil {
			t.Fatal(err)
		}
		const msg = "agent.certificatesNotBefore can only move forward once set"
		cases := []struct {
			name string
			mut  func(*clusterv1alpha1.ClusterSpec)
			want string
		}{
			{"move it back", func(s *clusterv1alpha1.ClusterSpec) {
				s.Agent.CertificatesNotBefore = &metav1.Time{Time: revokedAt.Add(-time.Hour)}
			}, msg},
			{"remove it", func(s *clusterv1alpha1.ClusterSpec) { s.Agent.CertificatesNotBefore = nil }, msg},
			{"remove the whole agent block", func(s *clusterv1alpha1.ClusterSpec) { s.Agent = nil }, msg},
			{"keep it while changing another field", func(s *clusterv1alpha1.ClusterSpec) {
				s.Agent.CertificateValidity = &metav1.Duration{Duration: 720 * time.Hour}
			}, ""},
		}
		for _, tc := range cases {
			var cur clusterv1alpha1.Cluster
			if err := c.Get(ctx, client.ObjectKeyFromObject(obj), &cur); err != nil {
				t.Fatal(err)
			}
			tc.mut(&cur.Spec)
			mcExpect(t, tc.name, c.Update(ctx, &cur), tc.want)
		}
		mcExpect(t, "remove it by merge patch", c.Patch(ctx, obj.DeepCopy(), mcMergePatch(`{"spec":{"agent":{"certificatesNotBefore":null}}}`)), msg)

		// 再次吊销：往后移可以。
		var cur clusterv1alpha1.Cluster
		if err := c.Get(ctx, client.ObjectKeyFromObject(obj), &cur); err != nil {
			t.Fatal(err)
		}
		later := metav1.NewTime(revokedAt.Add(24 * time.Hour))
		cur.Spec.Agent.CertificatesNotBefore = &later
		mcExpect(t, "move it forward", c.Update(ctx, &cur), "")

		// 从未设过的集群可以第一次写入。
		fresh := managed("revoke-fresh", nil)
		if err := c.Create(ctx, fresh); err != nil {
			t.Fatal(err)
		}
		fresh.Spec.Agent = &clusterv1alpha1.AgentSpec{CertificatesNotBefore: &revokedAt}
		mcExpect(t, "first revocation", c.Update(ctx, fresh), "")
	})

	t.Run("capiClusterRef is immutable", func(t *testing.T) {
		obj := &clusterv1alpha1.Cluster{
			ObjectMeta: metav1.ObjectMeta{Name: "edge-1"},
			Spec:       clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeSelfBuilt, CAPIClusterRef: capiRef.DeepCopy()},
		}
		if err := c.Create(ctx, obj); err != nil {
			t.Fatal(err)
		}
		changed := obj.DeepCopy()
		changed.Spec.CAPIClusterRef.UID = "00000000-0000-4000-8000-000000000000"
		mcExpect(t, "change capiClusterRef", c.Update(ctx, changed), "capiClusterRef is immutable once set")
		removed := obj.DeepCopy()
		removed.Spec.CAPIClusterRef = nil
		mcExpect(t, "remove capiClusterRef", c.Update(ctx, removed), "capiClusterRef is immutable once set")
	})
}

func mcTestEnrollment(ctx context.Context, t *testing.T, c client.Client, ns string) {
	hash := "sha256:" + strings.Repeat("9a", 32)
	initial := func(name string, mut func(*clusterv1alpha1.EnrollmentSpec)) *clusterv1alpha1.Enrollment {
		obj := &clusterv1alpha1.Enrollment{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
			Spec: clusterv1alpha1.EnrollmentSpec{
				Type:            clusterv1alpha1.EnrollmentInitial,
				Subject:         clusterv1alpha1.EnrollmentSubject{Kind: clusterv1alpha1.SubjectAgent, ClusterID: "3b8e2f6a-91c4-4d0b-8a7e-2c5f0d9b1e47"},
				RequestID:       "1f0c9a7e-4b2d-4c8e-9a1b-2c3d4e5f6a7b",
				TokenID:         "k3x9p2ab0c",
				TokenSecretHash: hash,
				PublicKey:       "-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n",
				CSR:             "-----BEGIN CERTIFICATE REQUEST-----\nAAAA\n-----END CERTIFICATE REQUEST-----\n",
				Reported:        &clusterv1alpha1.EnrollmentFacts{KubeSystemUID: "9e2d7c1a-0000-4000-8000-000000000001", Nodes: 3},
			},
		}
		if mut != nil {
			mut(&obj.Spec)
		}
		return obj
	}
	// Host 的 Initial 请求必带主机的事实（生命周期规格 §6.7，X1-1 加的规则；那里另有完整的用例）。
	hostFacts := &clusterv1alpha1.EnrollmentFacts{Host: &clusterv1alpha1.HostEnrollmentFacts{
		Pool: "general-x86", Hostname: "rack3-node07", MachineID: "4f1c9e2d7a3b4c5d6e7f8091a2b3c4e2",
		ProductUUID: "2b5e1c3d-4f6a-4b8c-9d0e-1f2a3b4c5d91", MACs: []string{"52:54:00:3a:7c:11"},
	}}

	cases := []struct {
		name string
		obj  *clusterv1alpha1.Enrollment
		want string
	}{
		{"initial", initial("prod-2-initial-ok", nil), ""},
		{"recovery with a token", initial("prod-2-recovery-ok", func(s *clusterv1alpha1.EnrollmentSpec) { s.Type = clusterv1alpha1.EnrollmentRecovery }), ""},
		{"renewal", initial("prod-2-renewal-ok", func(s *clusterv1alpha1.EnrollmentSpec) {
			s.Type, s.TokenID, s.TokenSecretHash, s.Proof = clusterv1alpha1.EnrollmentRenewal, "", "", "MEUCIQ=="
		}), ""},
		{"recovery window", &clusterv1alpha1.Enrollment{
			ObjectMeta: metav1.ObjectMeta{Name: "prod-2-window-ok", Namespace: ns},
			Spec: clusterv1alpha1.EnrollmentSpec{Type: clusterv1alpha1.EnrollmentRecoveryWindow,
				Subject:   clusterv1alpha1.EnrollmentSubject{Kind: clusterv1alpha1.SubjectAgent, ClusterID: "3b8e2f6a-91c4-4d0b-8a7e-2c5f0d9b1e47"},
				ExpiresAt: &metav1.Time{Time: time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)}},
		}, ""},
		{"initial without a token", initial("bad-no-token", func(s *clusterv1alpha1.EnrollmentSpec) { s.TokenID, s.TokenSecretHash = "", "" }),
			"an Initial request carries a join token"},
		{"initial without a csr", initial("bad-no-csr", func(s *clusterv1alpha1.EnrollmentSpec) { s.CSR = "" }),
			"Initial, Renewal and Recovery requests carry requestID, publicKey and csr"},
		{"renewal without a proof", initial("bad-renewal", func(s *clusterv1alpha1.EnrollmentSpec) { s.Type = clusterv1alpha1.EnrollmentRenewal }),
			"a Renewal request carries a proof of possession"},
		{"recovery without token or proof", initial("bad-recovery", func(s *clusterv1alpha1.EnrollmentSpec) {
			s.Type, s.TokenID, s.TokenSecretHash = clusterv1alpha1.EnrollmentRecovery, "", ""
		}), "a Recovery request carries a recovery token or a proof of possession"},
		{"recovery window without expiresAt", &clusterv1alpha1.Enrollment{
			ObjectMeta: metav1.ObjectMeta{Name: "bad-window", Namespace: ns},
			Spec: clusterv1alpha1.EnrollmentSpec{Type: clusterv1alpha1.EnrollmentRecoveryWindow,
				Subject: clusterv1alpha1.EnrollmentSubject{Kind: clusterv1alpha1.SubjectAgent, ClusterID: "3b8e2f6a-91c4-4d0b-8a7e-2c5f0d9b1e47"}},
		}, "a RecoveryWindow carries expiresAt"},
		{"agent subject with a host ID", initial("bad-subject", func(s *clusterv1alpha1.EnrollmentSpec) { s.Subject.HostID = "h-1" }),
			"an Agent subject names a clusterID and no hostID"},
		{"agent subject without a cluster ID", initial("bad-subject-no-id", func(s *clusterv1alpha1.EnrollmentSpec) { s.Subject.ClusterID = "" }),
			"an Agent subject names a clusterID and no hostID"},
		// RFC 0002 §11.2：主机首次入网时还没有主机 ID，批准时才分配（写在 status.hostID）。
		{"Host Initial without hostID is accepted", initial("host-initial-ok", func(s *clusterv1alpha1.EnrollmentSpec) {
			s.Subject, s.Reported = clusterv1alpha1.EnrollmentSubject{Kind: clusterv1alpha1.SubjectHost}, hostFacts.DeepCopy()
		}), ""},
		// §11.3：带原主机 ID 重新入网。
		{"Host re-enrollment with the original hostID", initial("host-reenroll-ok", func(s *clusterv1alpha1.EnrollmentSpec) {
			s.Subject = clusterv1alpha1.EnrollmentSubject{Kind: clusterv1alpha1.SubjectHost, HostID: "6a0e3d52-7c1b-4f2e-9b8d-1e4a5c6f7d80"}
			s.Reported = hostFacts.DeepCopy()
		}), ""},
		{"Host subject with a cluster ID", initial("bad-host-cluster", func(s *clusterv1alpha1.EnrollmentSpec) {
			s.Subject.Kind = clusterv1alpha1.SubjectHost
		}), "a Host subject names no clusterID"},
		{"malformed cluster ID", initial("bad-cluster-id", func(s *clusterv1alpha1.EnrollmentSpec) { s.Subject.ClusterID = "Evil:ID/../x y" }),
			"spec.subject.clusterID"},
		{"malformed host ID", initial("bad-host-id", func(s *clusterv1alpha1.EnrollmentSpec) {
			s.Subject = clusterv1alpha1.EnrollmentSubject{Kind: clusterv1alpha1.SubjectHost, HostID: "h/1"}
		}), "spec.subject.hostID"},
		{"request ID is not a UUID", initial("bad-request-id", func(s *clusterv1alpha1.EnrollmentSpec) { s.RequestID = "not-a-uuid" }),
			"spec.requestID"},
		{"token hash is not sha256", initial("bad-hash", func(s *clusterv1alpha1.EnrollmentSpec) { s.TokenSecretHash = "md5:00" }),
			"spec.tokenSecretHash"},
	}
	for _, tc := range cases {
		mcExpect(t, tc.name, c.Create(ctx, tc.obj), tc.want)
	}

	obj := initial("prod-2-initial-7k2q", nil)
	if err := c.Create(ctx, obj); err != nil {
		t.Fatal(err)
	}
	if obj.Spec.Decision != clusterv1alpha1.DecisionPending {
		t.Fatalf("decision 默认应为 Pending，得到 %q", obj.Spec.Decision)
	}
	updates := []struct {
		name string
		mut  func(*clusterv1alpha1.EnrollmentSpec)
		want string
	}{
		{"change csr", func(s *clusterv1alpha1.EnrollmentSpec) { s.CSR += "x" }, "publicKey, csr and proof are immutable"},
		{"add a proof", func(s *clusterv1alpha1.EnrollmentSpec) { s.Proof = "MEUCIQ==" }, "publicKey, csr and proof are immutable"},
		{"remove tokenID", func(s *clusterv1alpha1.EnrollmentSpec) { s.TokenID = "" }, "requestID, tokenID and tokenSecretHash are immutable"},
		{"change requestID", func(s *clusterv1alpha1.EnrollmentSpec) { s.RequestID = "2f0c9a7e-4b2d-4c8e-9a1b-2c3d4e5f6a7b" },
			"requestID, tokenID and tokenSecretHash are immutable"},
		{"change reported facts", func(s *clusterv1alpha1.EnrollmentSpec) { s.Reported.Nodes = 42 }, "reported and expiresAt are immutable"},
		{"change subject", func(s *clusterv1alpha1.EnrollmentSpec) { s.Subject.ClusterID = "c-0123456789ab" }, "type and subject are immutable"},
	}
	for _, u := range updates {
		changed := obj.DeepCopy()
		u.mut(&changed.Spec)
		mcExpect(t, u.name, c.Update(ctx, changed), u.want)
	}

	obj.Spec.Decision = clusterv1alpha1.DecisionApproved
	mcExpect(t, "approve", c.Update(ctx, obj), "")
	denied := obj.DeepCopy()
	denied.Spec.Decision = clusterv1alpha1.DecisionDenied
	mcExpect(t, "approved then denied", c.Update(ctx, denied), "decision is final once it leaves Pending")
	// 删掉 decision 会被默认值补回 Pending，同样被拒。
	cleared := obj.DeepCopy()
	cleared.Spec.Decision = ""
	mcExpect(t, "approved then cleared", c.Update(ctx, cleared), "decision is final once it leaves Pending")
	mcExpect(t, "delete the whole spec", c.Patch(ctx, obj.DeepCopy(), mcMergePatch(`{"spec":null}`)), "spec: Required value")

	obj.Status = clusterv1alpha1.EnrollmentStatus{
		Phase: clusterv1alpha1.EnrollmentPhaseIssued, SerialNumber: "5f3a9c", Certificate: "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n",
		NotAfter: &metav1.Time{Time: time.Date(2027, 1, 9, 0, 0, 0, 0, time.UTC)},
	}
	mcExpect(t, "write status", c.Status().Update(ctx, obj), "")

	// Host 首次入网：subject 不可变，批准时分配的主机 ID 写进 status.hostID。
	host := initial("host-initial-approve", func(s *clusterv1alpha1.EnrollmentSpec) {
		s.Subject, s.Reported = clusterv1alpha1.EnrollmentSubject{Kind: clusterv1alpha1.SubjectHost}, hostFacts.DeepCopy()
	})
	if err := c.Create(ctx, host); err != nil {
		t.Fatal(err)
	}
	addHostID := host.DeepCopy()
	addHostID.Spec.Subject.HostID = "6a0e3d52-7c1b-4f2e-9b8d-1e4a5c6f7d80"
	mcExpect(t, "add hostID to the subject later", c.Update(ctx, addHostID), "type and subject are immutable")
	host.Spec.Decision = clusterv1alpha1.DecisionApproved
	mcExpect(t, "approve the host", c.Update(ctx, host), "")
	host.Status = clusterv1alpha1.EnrollmentStatus{Phase: clusterv1alpha1.EnrollmentPhaseApproved, HostID: "6a0e3d52-7c1b-4f2e-9b8d-1e4a5c6f7d80"}
	mcExpect(t, "write the allocated hostID", c.Status().Update(ctx, host), "")
	host.Status.HostID = "Host/1"
	mcExpect(t, "malformed status hostID", c.Status().Update(ctx, host), "status.hostID")
}

func mcTestClusterReport(ctx context.Context, t *testing.T, c client.Client, ns string) {
	mcExpect(t, "wrong name", c.Create(ctx, &clusterv1alpha1.ClusterReport{ObjectMeta: metav1.ObjectMeta{Name: "other", Namespace: ns}}),
		"each cluster namespace has one ClusterReport named report")

	obj := &clusterv1alpha1.ClusterReport{ObjectMeta: metav1.ObjectMeta{Name: clusterv1alpha1.ReportName, Namespace: ns}}
	if err := c.Create(ctx, obj); err != nil {
		t.Fatal(err)
	}
	now := metav1.Now()
	obj.Status = clusterv1alpha1.ClusterReportStatus{
		Profile: &clusterv1alpha1.ReportProfile{KubernetesVersion: "v1.37.1", Nodes: 3, ReadyNodes: 3, Capacity: map[string]resource.Quantity{
			"cpu": resource.MustParse("24"), "nvidia.com/gpu": resource.MustParse("2"),
		}},
		Agent: &clusterv1alpha1.ReportAgent{Version: "v0.3.0", Contract: 1, Leader: true, PrivilegeProfile: clusterv1alpha1.PrivilegeProfileFull},
		Capabilities: &clusterv1alpha1.ReportCapabilities{
			ConstrainedImpersonation: &clusterv1alpha1.ConstrainedImpersonationProbe{Result: clusterv1alpha1.ProbeAvailable, ProbeTime: &now},
			SelfCheck: []clusterv1alpha1.SelfCheckResult{
				{Identity: "matr-system/matr-impersonator-mcp", Check: "legacy-impersonate", Outcome: clusterv1alpha1.SelfCheckPassed},
				{Identity: "matr-system/matr-impersonator-mcp", Check: "secrets-read", Outcome: clusterv1alpha1.SelfCheckFailed, Message: "get secrets allowed"},
			},
			SelfCheckTime: &now,
		},
		Delivery: &clusterv1alpha1.ReportDelivery{Epoch: &opsv1alpha1.EpochRef{Sequence: 1, ID: "6c1f4b2e9a7d"},
			Held: []clusterv1alpha1.DeliveryEntry{{UID: "e1", Name: "tenant.ws.shop.0", Reason: "GenerationRegressed"}}},
	}
	mcExpect(t, "write status", c.Status().Update(ctx, obj), "")
	var got clusterv1alpha1.ClusterReport
	if err := c.Get(ctx, client.ObjectKeyFromObject(obj), &got); err != nil {
		t.Fatal(err)
	}
	if q := got.Status.Profile.Capacity["nvidia.com/gpu"]; q.Value() != 2 || len(got.Status.Capabilities.SelfCheck) != 2 {
		t.Fatalf("状态没有原样保存：%+v", got.Status)
	}

	// selfCheck 以（identity, check）为键，重复的项被拒。
	dup := got.DeepCopy()
	dup.Status.Capabilities.SelfCheck = append(dup.Status.Capabilities.SelfCheck, dup.Status.Capabilities.SelfCheck[0])
	mcExpect(t, "duplicate self-check entry", c.Status().Update(ctx, dup), "Duplicate value")
	bad := got.DeepCopy()
	bad.Status.Capabilities.ConstrainedImpersonation.Result = "Maybe"
	mcExpect(t, "unknown probe result", c.Status().Update(ctx, bad), "result")
}

func mcTestBundleDeployment(ctx context.Context, t *testing.T, c client.Client, ns string) {
	digest := func(s string) string {
		sum := sha256.Sum256([]byte(s))
		return "sha256:" + hex.EncodeToString(sum[:])
	}
	part := func(s string, size int64) deliveryv1alpha1.GeneratedPart {
		d := digest(s)
		return deliveryv1alpha1.GeneratedPart{ConfigMapName: deliveryv1alpha1.ContentConfigMapPrefix + d[7:27], Digest: d, Size: size}
	}
	epoch := opsv1alpha1.EpochRef{Sequence: 1, ID: "6c1f4b2e9a7d"}
	bd := func(name string, class deliveryv1alpha1.BundleClass, mut func(*deliveryv1alpha1.BundleDeploymentSpec)) *deliveryv1alpha1.BundleDeployment {
		obj := &deliveryv1alpha1.BundleDeployment{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Finalizers: []string{deliveryv1alpha1.AgentCleanupFinalizer}},
			Spec: deliveryv1alpha1.BundleDeploymentSpec{
				Class: class, Epoch: epoch,
				Source: deliveryv1alpha1.BundleSource{Generated: &deliveryv1alpha1.GeneratedSource{
					Digest: digest("all"), Encoding: deliveryv1alpha1.EncodingGzipJSON,
					Parts: []deliveryv1alpha1.GeneratedPart{part("p0", 38211)},
				}},
			},
		}
		if mut != nil {
			mut(&obj.Spec)
		}
		return obj
	}
	shard := deliveryv1alpha1.TenantWorkspaceName("shop", 0)

	cases := []struct {
		name string
		obj  *deliveryv1alpha1.BundleDeployment
		want string
	}{
		{"tenant shard", bd(shard, deliveryv1alpha1.BundleClassTenant, nil), ""},
		{"system with the largest part", bd(deliveryv1alpha1.SystemImpersonation, deliveryv1alpha1.BundleClassSystem, func(s *deliveryv1alpha1.BundleDeploymentSpec) {
			s.Source.Generated.Parts = []deliveryv1alpha1.GeneratedPart{part("big", deliveryv1alpha1.MaxPartBytes)}
			s.Compatibility = &deliveryv1alpha1.Compatibility{AgentContract: 1}
		}), ""},
		{"name does not match class", bd(deliveryv1alpha1.TenantRoles, deliveryv1alpha1.BundleClassSystem, nil),
			"the name must start with the lower-case class"},
		{"tenant without generated content", bd(deliveryv1alpha1.TenantCluster, deliveryv1alpha1.BundleClassTenant, func(s *deliveryv1alpha1.BundleDeploymentSpec) {
			s.Source.Generated = nil
		}), "spec.source"},
		{"configMapName from another digest", bd("tenant.ws.mismatch.0", deliveryv1alpha1.BundleClassTenant, func(s *deliveryv1alpha1.BundleDeploymentSpec) {
			s.Source.Generated.Parts[0].ConfigMapName = part("other", 1).ConfigMapName
		}), "configMapName must be bdc- followed by the first 20 hex digits"},
		{"too many parts", bd("tenant.ws.many.0", deliveryv1alpha1.BundleClassTenant, func(s *deliveryv1alpha1.BundleDeploymentSpec) {
			s.Source.Generated.Parts = nil
			for _, p := range []string{"a", "b", "c", "d", "e", "f"} {
				s.Source.Generated.Parts = append(s.Source.Generated.Parts, part(p, 1))
			}
		}), "spec.source.generated.parts"},
		{"part too large", bd("tenant.ws.large.0", deliveryv1alpha1.BundleClassTenant, func(s *deliveryv1alpha1.BundleDeploymentSpec) {
			s.Source.Generated.Parts = []deliveryv1alpha1.GeneratedPart{part("big", deliveryv1alpha1.MaxPartBytes+1)}
		}), "spec.source.generated.parts[0].size"},
		{"unknown encoding", bd("tenant.ws.zstd.0", deliveryv1alpha1.BundleClassTenant, func(s *deliveryv1alpha1.BundleDeploymentSpec) {
			s.Source.Generated.Encoding = "zstd+json"
		}), "spec.source.generated.encoding"},
		{"bad epoch", bd("tenant.ws.epoch.0", deliveryv1alpha1.BundleClassTenant, func(s *deliveryv1alpha1.BundleDeploymentSpec) {
			s.Epoch = opsv1alpha1.EpochRef{Sequence: 0, ID: "XYZ"}
		}), "spec.epoch"},
	}
	for _, tc := range cases {
		mcExpect(t, tc.name, c.Create(ctx, tc.obj), tc.want)
	}

	var obj deliveryv1alpha1.BundleDeployment
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: shard}, &obj); err != nil {
		t.Fatal(err)
	}
	reclassed := obj.DeepCopy()
	reclassed.Spec.Class = deliveryv1alpha1.BundleClassSystem
	mcExpect(t, "change class", c.Update(ctx, reclassed), "class is immutable")
	mcExpect(t, "delete the whole spec", c.Patch(ctx, obj.DeepCopy(), mcMergePatch(`{"spec":null}`)), "spec: Required value")
	obj.Spec.Epoch = opsv1alpha1.EpochRef{Sequence: 1794655800, ID: "0a1b2c3d4e5f"}
	mcExpect(t, "move to a new epoch", c.Update(ctx, &obj), "")

	obj.Status = deliveryv1alpha1.BundleDeploymentStatus{
		ObservedGeneration: obj.Generation, AppliedGeneration: obj.Generation,
		AppliedEpoch: &obj.Spec.Epoch, AppliedDigest: obj.Spec.Source.Generated.Digest,
		Phase:      deliveryv1alpha1.BundleDeploymentApplied,
		Summary:    &deliveryv1alpha1.ApplySummary{Objects: 96, Ready: 96},
		Namespaces: &deliveryv1alpha1.NamespaceProgress{Deleted: []string{"shop-web-prod"}},
	}
	mcExpect(t, "write status", c.Status().Update(ctx, &obj), "")
	tooMany := obj.DeepCopy()
	for range 11 {
		tooMany.Status.Failures = append(tooMany.Status.Failures, deliveryv1alpha1.ApplyFailure{Object: "rbac.authorization.k8s.io/RoleBinding shop/x", Message: "forbidden"})
	}
	mcExpect(t, "more than 10 failures", c.Status().Update(ctx, tooMany), "status.failures")
}

func mcTestHubEpoch(ctx context.Context, t *testing.T, c client.Client) {
	epoch := func(name string, seq int64, id string) *opsv1alpha1.HubEpoch {
		return &opsv1alpha1.HubEpoch{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec:       opsv1alpha1.HubEpochSpec{EpochRef: opsv1alpha1.EpochRef{Sequence: seq, ID: id}},
		}
	}
	mcExpect(t, "not named current", c.Create(ctx, epoch("other", 1, "6c1f4b2e9a7d")), "the hub epoch is a singleton named current")
	mcExpect(t, "sequence 0", c.Create(ctx, epoch(opsv1alpha1.HubEpochName, 0, "6c1f4b2e9a7d")), "spec.sequence")
	mcExpect(t, "id not 12 hex", c.Create(ctx, epoch(opsv1alpha1.HubEpochName, 1, "6C1F4B2E9A7D")), "spec.id")

	obj := epoch(opsv1alpha1.HubEpochName, 1, "6c1f4b2e9a7d")
	if err := c.Create(ctx, obj); err != nil {
		t.Fatal(err)
	}
	steps := []struct {
		name string
		seq  int64
		id   string
		want string
	}{
		{"same epoch", 1, "6c1f4b2e9a7d", ""},
		{"new id without a larger sequence", 1, "0a1b2c3d4e5f", "the hub epoch only moves forward"},
		{"restore", 1794655800, "0a1b2c3d4e5f", ""},
		{"sequence goes back", 2, "111111111111", "the hub epoch only moves forward"},
	}
	for _, st := range steps {
		changed := obj.DeepCopy()
		changed.Spec.EpochRef = opsv1alpha1.EpochRef{Sequence: st.seq, ID: st.id}
		err := c.Update(ctx, changed)
		mcExpect(t, st.name, err, st.want)
		if err == nil {
			obj = changed
		}
	}
	mcExpect(t, "delete the whole spec", c.Patch(ctx, obj.DeepCopy(), mcMergePatch(`{"spec":null}`)), "spec: Required value")
}
