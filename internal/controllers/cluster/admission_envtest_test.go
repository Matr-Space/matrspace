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

package cluster

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

// 对象构造。

func managed(name, id string) *clusterv1alpha1.Cluster {
	return &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeManaged, ClusterID: id}}
}

func enrollment(ns, name string, decision clusterv1alpha1.EnrollmentDecision) *clusterv1alpha1.Enrollment {
	return &clusterv1alpha1.Enrollment{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
		Spec: clusterv1alpha1.EnrollmentSpec{
			Type:            clusterv1alpha1.EnrollmentInitial,
			Subject:         clusterv1alpha1.EnrollmentSubject{Kind: clusterv1alpha1.SubjectAgent, ClusterID: "x"},
			RequestID:       "0f8b1c3e-5d6a-4b7c-8d9e-0a1b2c3d4e5f",
			TokenID:         "abcdefghij",
			TokenSecretHash: "sha256:" + fmt.Sprintf("%064x", 1),
			PublicKey:       "-----BEGIN PUBLIC KEY-----",
			CSR:             "-----BEGIN CERTIFICATE REQUEST-----",
			Decision:        decision,
		}}
}

// hostEnrollment 是 matr-hosts 里 Host 主体的 Renewal 请求（生命周期规格 §7.2）：Host 主体的请求才能带
// status.hostID 与 status.hostName（Enrollment 根上的 CEL 规则），matr-enrollment-status 对这两项的核对只能在它上面验证。
func hostEnrollment(name string) *clusterv1alpha1.Enrollment {
	return &clusterv1alpha1.Enrollment{ObjectMeta: metav1.ObjectMeta{Namespace: hostsNS, Name: name},
		Spec: clusterv1alpha1.EnrollmentSpec{
			Type:      clusterv1alpha1.EnrollmentRenewal,
			Subject:   clusterv1alpha1.EnrollmentSubject{Kind: clusterv1alpha1.SubjectHost, HostID: "h-0123456789"},
			RequestID: "0f8b1c3e-5d6a-4b7c-8d9e-0a1b2c3d4e60",
			PublicKey: "-----BEGIN PUBLIC KEY-----",
			CSR:       "-----BEGIN CERTIFICATE REQUEST-----",
			Proof:     "c2lnbmF0dXJl",
		}}
}

// issuedStatus 是注册控制器签发之后写的 status；seen 为真时网关已写过 firstSeenTime。
func issuedStatus(seen bool) clusterv1alpha1.EnrollmentStatus {
	now := metav1.NewTime(time.Now().Truncate(time.Second))
	st := clusterv1alpha1.EnrollmentStatus{
		ObservedGeneration: 1,
		Conditions: []metav1.Condition{{Type: "Issued", Status: metav1.ConditionTrue, Reason: "Issued",
			Message: "certificate issued", LastTransitionTime: now}},
		Phase:          clusterv1alpha1.EnrollmentPhaseIssued,
		Message:        "certificate issued",
		Certificate:    "-----BEGIN CERTIFICATE-----",
		SerialNumber:   "1a2b3c",
		NotAfter:       &metav1.Time{Time: now.Add(720 * time.Hour)},
		CompletionTime: &now,
	}
	if seen {
		st.FirstSeenTime = &now
	}
	return st
}

// statusMutations 给 EnrollmentStatus 除 firstSeenTime 之外的每个字段一种改法（键是 JSON 字段名），用在 Host 主体的
// 已签发请求上（hostEnrollment；它的 status 里没有 hostID 与 hostName，由无到有写上它们 CRD 放行）。网关连同
// firstSeenTime 一起改其中任何一项都要被 matr-enrollment-status 拒绝。TestEnrollmentStatusPolicyCoversAllFields 核对
// 键与 EnrollmentStatus 的字段一一对应：给 EnrollmentStatus 加了字段而这里与策略都没跟上，测试失败。
var statusMutations = map[string]func(s *clusterv1alpha1.EnrollmentStatus){
	"observedGeneration": func(s *clusterv1alpha1.EnrollmentStatus) { s.ObservedGeneration++ },
	"conditions": func(s *clusterv1alpha1.EnrollmentStatus) {
		s.Conditions = append(s.Conditions, metav1.Condition{Type: "Forged", Status: metav1.ConditionTrue, Reason: "Forged",
			LastTransitionTime: metav1.NewTime(time.Now().Truncate(time.Second))})
	},
	"phase":          func(s *clusterv1alpha1.EnrollmentStatus) { s.Phase = clusterv1alpha1.EnrollmentPhaseDenied },
	"reason":         func(s *clusterv1alpha1.EnrollmentStatus) { s.Reason = clusterv1alpha1.EnrollmentReasonRejected },
	"message":        func(s *clusterv1alpha1.EnrollmentStatus) { s.Message = "forged" },
	"hostID":         func(s *clusterv1alpha1.EnrollmentStatus) { s.HostID = "h-forged" },
	"hostName":       func(s *clusterv1alpha1.EnrollmentStatus) { s.HostName = "rack9-node01" },
	"certificate":    func(s *clusterv1alpha1.EnrollmentStatus) { s.Certificate = "-----BEGIN CERTIFICATE----- forged" },
	"serialNumber":   func(s *clusterv1alpha1.EnrollmentStatus) { s.SerialNumber = "ff" },
	"notAfter":       func(s *clusterv1alpha1.EnrollmentStatus) { s.NotAfter = &metav1.Time{Time: s.NotAfter.Add(time.Hour)} },
	"completionTime": func(s *clusterv1alpha1.EnrollmentStatus) { s.CompletionTime = nil },
}

func roleBinding(ns, name, clusterRole string, labels map[string]string) *rbacv1.RoleBinding {
	return &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, Labels: labels},
		RoleRef:  rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: clusterRole},
		Subjects: []rbacv1.Subject{{Kind: "Group", APIGroup: rbacv1.GroupName, Name: "matr:cluster:vap:viewer"}}}
}

func bundleDeployment(ns, name string, finalizers ...string) *deliveryv1alpha1.BundleDeployment {
	class := deliveryv1alpha1.BundleClassSystem
	if name[0] == 't' {
		class = deliveryv1alpha1.BundleClassTenant
	}
	digest := "sha256:" + fmt.Sprintf("%064x", 7)
	return &deliveryv1alpha1.BundleDeployment{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, Finalizers: finalizers},
		Spec: deliveryv1alpha1.BundleDeploymentSpec{
			Class: class,
			Epoch: opsv1alpha1.EpochRef{Sequence: 1, ID: "0123456789ab"},
			Source: deliveryv1alpha1.BundleSource{Generated: &deliveryv1alpha1.GeneratedSource{
				Digest: digest, Encoding: deliveryv1alpha1.EncodingGzipJSON,
				Parts: []deliveryv1alpha1.GeneratedPart{{ConfigMapName: "bdc-" + digest[7:27], Digest: digest, Size: 10}},
			}},
		}}
}

func compiledRole(name string) *rbacv1.ClusterRole {
	return &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{names.LabelCompiled: names.CompiledHub}},
		Rules: []rbacv1.PolicyRule{{APIGroups: []string{"cluster.matrspace.com"}, Resources: []string{"clusters"}, Verbs: []string{"get"}}}}
}

func joinToken(name string) *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: names.RegistrationNamespace, Name: name,
		Labels: map[string]string{clusterv1alpha1.LabelClusterName: "vap", "registration.matrspace.com/kind": "join"}},
		Type: "matrspace.com/join-token", Data: map[string][]byte{"secretHash": []byte("sha256:00")}}
}

// hostToken 是生命周期规格 L-7 的主机令牌哈希 Secret；mode 是 script（网关建）或 ssh（matr-host-ssh-bootstrap 建）。
func hostToken(name, mode string) *corev1.Secret {
	labels := map[string]string{"registration.matrspace.com/kind": "host", "hosts.matrspace.com/mode": mode,
		"hosts.matrspace.com/pool": "general"}
	if mode == "ssh" {
		labels["hosts.matrspace.com/host"] = "rack3-node07"
	}
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: names.RegistrationNamespace, Name: name, Labels: labels},
		Type: "matrspace.com/host-enrollment-token", Data: map[string][]byte{"secretHash": []byte("sha256:00")}}
}

const (
	vapID   = "6f1c2c1a-2b7e-4d1e-9f3a-0d6a1c2b3e4f"
	vapID2  = "6f1c2c1a-2b7e-4d1e-9f3a-0d6a1c2b3e50"
	vapNS   = "matr-cluster-vap"
	vapNS2  = "matr-cluster-vap2"
	plainNS = "plain"
	hostsNS = "matr-hosts"
	// mislabelledNS 不是集群命名空间，却带着集群 ID 标签（只有 system:masters 加得上）：脚手架角色仍不能在这里授予。
	mislabelledNS = "mislabelled"
)

type admissionCase struct {
	name string
	as   identity
	op   func(ctx context.Context, c client.Client) error
	// denied 是期望拒绝的策略，空表示放行。几条策略都拒绝同一个请求时用 | 分隔：kube-apiserver 只报其中一条，
	// 报哪条不固定。写成“策略: 消息片段”时，拒绝的消息还要含这个片段，用来指明是策略里的哪一条校验。
	denied string
}

// TestAdmissionPolicies 是多集群准入策略的放行与拒绝表（多集群规格 MC-03 的测试；决定 K-35 的两行拒绝；XK38）。
// 每个请求都是试运行（dryRun=All）：准入照常执行，不落库，各行互不影响。控制器不跑，对象由管理员事先建好。
func TestAdmissionPolicies(t *testing.T) {
	h := startEnvtest(t)
	ctx := h.ctx
	for _, ns := range []*corev1.Namespace{
		{ObjectMeta: metav1.ObjectMeta{Name: vapNS, Labels: map[string]string{clusterv1alpha1.LabelClusterID: vapID, clusterv1alpha1.LabelClusterName: "vap"}}},
		{ObjectMeta: metav1.ObjectMeta{Name: vapNS2, Labels: map[string]string{clusterv1alpha1.LabelClusterID: vapID2}}},
		{ObjectMeta: metav1.ObjectMeta{Name: plainNS}},
		{ObjectMeta: metav1.ObjectMeta{Name: hostsNS}},
		{ObjectMeta: metav1.ObjectMeta{Name: mislabelledNS, Labels: map[string]string{clusterv1alpha1.LabelClusterID: "mislabelled"}}},
	} {
		h.create(ns)
	}
	vap := managed("vap", vapID)
	vap.Labels = map[string]string{clusterv1alpha1.LabelClusterName: "vap"}
	hub := managed("hub", "9a0b1c2d-0000-4000-8000-00000000000a")
	hub.Spec.Type = clusterv1alpha1.ClusterTypeHub
	built := managed("built", "9a0b1c2d-0000-4000-8000-00000000000b")
	built.Spec.Type = clusterv1alpha1.ClusterTypeSelfBuilt
	revoke := managed("revoke", "9a0b1c2d-0000-4000-8000-00000000000c")
	revoke.Spec.Agent = &clusterv1alpha1.AgentSpec{PrivilegeProfile: clusterv1alpha1.PrivilegeProfileFull}
	// 批准方式：manual 显式写 Manual，auto 是 Automatic；bare 没有 registration 段，生效值同样是 Manual。
	manual := managed("manual", "9a0b1c2d-0000-4000-8000-00000000000e")
	manual.Spec.Registration = &clusterv1alpha1.RegistrationSpec{Approval: clusterv1alpha1.ApprovalManual}
	auto := managed("auto", "9a0b1c2d-0000-4000-8000-00000000000f")
	auto.Spec.Registration = &clusterv1alpha1.RegistrationSpec{Approval: clusterv1alpha1.ApprovalAutomatic}
	for _, o := range []client.Object{
		vap, managed("noid", ""), hub, built, revoke, managed("bare", "9a0b1c2d-0000-4000-8000-00000000000d"), manual, auto,
		roleBinding(vapNS, names.RoleAgent, names.RoleAgent, nil),
		roleBinding(vapNS, "viewers", "view", nil),
		roleBinding(vapNS, "matr:hub:cluster:viewer", "matr:hub:role:cluster:viewer", map[string]string{names.LabelCompiled: names.CompiledHub}),
		bundleDeployment(vapNS, "system.registration", deliveryv1alpha1.AgentCleanupFinalizer),
		bundleDeployment(vapNS, "tenant.roles", deliveryv1alpha1.AgentCleanupFinalizer, "example.com/keep"),
		&coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "agent"},
			Spec: coordinationv1.LeaseSpec{HolderIdentity: ptr.To(vapID)}},
		enrollment(vapNS, "initial-1", ""),
		enrollment(vapNS, "issued-1", clusterv1alpha1.DecisionApproved),
		enrollment(vapNS, "seen-1", clusterv1alpha1.DecisionApproved),
		hostEnrollment("host-renewal-1"),
		joinToken("jt-tokenaaaaa"),
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "cm1"}},
		// 编译器写的 RoleBinding 指向的 ClusterRole：RBAC 的防提权检查要读到它。
		compiledRole("matr:hub:role:cluster:viewer"), compiledRole("matr:hub:role:cluster:admin"),
	} {
		h.create(o)
	}
	// tenant.roles 进入删除中：终结器留着它。
	if err := h.admin.Delete(ctx, &deliveryv1alpha1.BundleDeployment{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "tenant.roles"}}); err != nil {
		t.Fatal(err)
	}
	// 已签发的请求：issued-1 与 host-renewal-1 的 firstSeenTime 还空着，seen-1 的网关已写过。
	for key, seen := range map[client.ObjectKey]bool{{Namespace: vapNS, Name: "issued-1"}: false,
		{Namespace: vapNS, Name: "seen-1"}: true, {Namespace: hostsNS, Name: "host-renewal-1"}: false} {
		e := &clusterv1alpha1.Enrollment{}
		if err := h.admin.Get(ctx, key, e); err != nil {
			t.Fatal(err)
		}
		e.Status = issuedStatus(seen)
		if err := h.admin.Status().Update(ctx, e); err != nil {
			t.Fatalf("issue %s: %v", key, err)
		}
	}

	dry := client.DryRunAll
	// update 以管理员读出当前对象，改过之后以 c 试运行更新。
	update := func(obj client.Object, mutate func()) func(context.Context, client.Client) error {
		return func(ctx context.Context, c client.Client) error {
			if err := h.admin.Get(ctx, client.ObjectKeyFromObject(obj), obj); err != nil {
				return fmt.Errorf("read %s: %w", obj.GetName(), err)
			}
			mutate()
			return c.Update(ctx, obj, dry)
		}
	}
	create := func(obj client.Object) func(context.Context, client.Client) error {
		return func(ctx context.Context, c client.Client) error { return c.Create(ctx, obj, dry) }
	}
	del := func(obj client.Object) func(context.Context, client.Client) error {
		return func(ctx context.Context, c client.Client) error { return c.Delete(ctx, obj, dry) }
	}
	cluster := func(name string) *clusterv1alpha1.Cluster {
		return &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: name}}
	}
	setNBF := func(name string) func(context.Context, client.Client) error {
		c := cluster(name)
		return update(c, func() {
			if c.Spec.Agent == nil {
				c.Spec.Agent = &clusterv1alpha1.AgentSpec{}
			}
			now := metav1.NewTime(time.Now().Truncate(time.Second))
			c.Spec.Agent.CertificatesNotBefore = &now
		})
	}
	setDecision := func(d clusterv1alpha1.EnrollmentDecision) func(context.Context, client.Client) error {
		e := &clusterv1alpha1.Enrollment{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "initial-1"}}
		return update(e, func() { e.Spec.Decision = d })
	}
	// setApproval 把 Cluster name 的 spec.registration 换成 r（nil 即去掉整段）。
	setApproval := func(name string, r *clusterv1alpha1.RegistrationSpec) func(context.Context, client.Client) error {
		c := cluster(name)
		return update(c, func() { c.Spec.Registration = r })
	}
	automatic := &clusterv1alpha1.RegistrationSpec{Approval: clusterv1alpha1.ApprovalAutomatic}
	manualApproval := &clusterv1alpha1.RegistrationSpec{Approval: clusterv1alpha1.ApprovalManual}
	// setStatus 以管理员读出 Enrollment ns/name，改过 status 之后以 c 经状态子资源试运行更新。
	setStatus := func(ns, name string, mutate func(*clusterv1alpha1.EnrollmentStatus)) func(context.Context, client.Client) error {
		return func(ctx context.Context, c client.Client) error {
			e := &clusterv1alpha1.Enrollment{}
			if err := h.admin.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, e); err != nil {
				return fmt.Errorf("read %s: %w", name, err)
			}
			mutate(&e.Status)
			return c.Status().Update(ctx, e, dry)
		}
	}
	seen := func(s *clusterv1alpha1.EnrollmentStatus) {
		now := metav1.NewTime(time.Now().Truncate(time.Second))
		s.FirstSeenTime = &now
	}
	and := func(fs ...func(*clusterv1alpha1.EnrollmentStatus)) func(*clusterv1alpha1.EnrollmentStatus) {
		return func(s *clusterv1alpha1.EnrollmentStatus) {
			for _, f := range fs {
				f(s)
			}
		}
	}
	// nsSub 以管理员读出命名空间 name，改过之后以 c 经子资源 sub（status 或 finalize）试运行更新。
	nsSub := func(name, sub string, mutate func(*corev1.Namespace)) func(context.Context, client.Client) error {
		return func(ctx context.Context, c client.Client) error {
			o := &corev1.Namespace{}
			if err := h.admin.Get(ctx, client.ObjectKey{Name: name}, o); err != nil {
				return fmt.Errorf("read %s: %w", name, err)
			}
			mutate(o)
			return c.SubResource(sub).Update(ctx, o, dry)
		}
	}
	// matr-enrollment-status 的四条校验各自的拒绝。
	const (
		statusWriters       = "matr-enrollment-status: written by the registration controllers"
		statusOnlyIssued    = "matr-enrollment-status: only on an issued enrollment"
		statusOnce          = "matr-enrollment-status: writes status.firstSeenTime once"
		statusOnlyFirstSeen = "matr-enrollment-status: may only write status.firstSeenTime"
	)
	dropClusterID := func(o *corev1.Namespace) { delete(o.Labels, clusterv1alpha1.LabelClusterID) }
	addClusterID := func(o *corev1.Namespace) { o.Labels[clusterv1alpha1.LabelClusterID] = vapID2 }
	bd := func(name string) *deliveryv1alpha1.BundleDeployment {
		return &deliveryv1alpha1.BundleDeployment{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: name}}
	}
	rb := func(name string) *rbacv1.RoleBinding {
		return &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: name}}
	}
	lease := &coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "agent"}}
	token := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: names.RegistrationNamespace, Name: "jt-tokenaaaaa"}}
	ns := func(name string) *corev1.Namespace {
		return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
	}
	withReserved := func(name, key string) *clusterv1alpha1.Cluster {
		c := managed(name, "")
		c.Labels = map[string]string{key: "x"}
		return c
	}
	cmW, gwW, compilerW, adminW := idCM.writer(), idGateway.writer(), idCompiler.writer(), consoleAdmin.writer()
	agentW, otherAgentW := agentOf(vapNS).writer(), agentOf(vapNS2).writer()
	kcm := func(sa string) identity { return serviceAccount("kube-system", sa) }

	cases := []admissionCase{
		// matr-cluster-id（RFC 0002 §4.1）
		{"create a Cluster with a clusterID", adminW, create(managed("c1", vapID2)), "matr-cluster-id"},
		{"create a Cluster without a clusterID", adminW, create(managed("c1", "")), ""},
		{"console updates a Cluster without an ID", adminW, update(cluster("noid"), func() {}), ""},
		{"console sets a clusterID", adminW, func(ctx context.Context, c client.Client) error {
			o := cluster("noid")
			return update(o, func() { o.Spec.ClusterID = vapID2 })(ctx, c)
		}, "matr-cluster-id"},
		{"controller sets a clusterID", cmW, func(ctx context.Context, c client.Client) error {
			o := cluster("noid")
			return update(o, func() { o.Spec.ClusterID = vapID2 })(ctx, c)
		}, ""},
		{"system:masters creates with a clusterID", identity{user: "kube-admin", groups: []string{"system:masters"}},
			create(managed("c1", vapID2)), ""},

		// matr-cluster-type（§8.1、§8.3、§13.3）
		{"console creates a Hub", adminW, func(ctx context.Context, c client.Client) error {
			o := managed("c1", "")
			o.Spec.Type = clusterv1alpha1.ClusterTypeHub
			return c.Create(ctx, o, dry)
		}, "matr-cluster-type"},
		{"console creates a SelfBuilt", adminW, func(ctx context.Context, c client.Client) error {
			o := managed("c1", "")
			o.Spec.Type = clusterv1alpha1.ClusterTypeSelfBuilt
			return c.Create(ctx, o, dry)
		}, "matr-cluster-type"},
		{"controller creates a SelfBuilt", cmW, func(ctx context.Context, c client.Client) error {
			o := managed("c1", "")
			o.Spec.Type = clusterv1alpha1.ClusterTypeSelfBuilt
			return c.Create(ctx, o, dry)
		}, ""},
		{"console deletes the Hub", adminW, del(cluster("hub")), "matr-cluster-type"},
		{"controller deletes the Hub", cmW, del(cluster("hub")), "matr-cluster-type"},
		{"system:masters deletes the Hub", identity{user: "kube-admin", groups: []string{"system:masters"}}, del(cluster("hub")), ""},
		{"console deletes a SelfBuilt", adminW, del(cluster("built")), "matr-cluster-type"},
		{"controller deletes a SelfBuilt", cmW, del(cluster("built")), ""},
		{"console deletes a Managed", adminW, del(cluster("vap")), ""},

		// matr-cluster-reserved-labels（§6.6）
		{"console adds a cluster.matrspace.com/ label", adminW, func(ctx context.Context, c client.Client) error {
			o := cluster("vap")
			return update(o, func() { o.Labels["cluster.matrspace.com/zone"] = "a" })(ctx, c)
		}, "matr-cluster-reserved-labels"},
		{"console adds a matrspace.com/ label", adminW, func(ctx context.Context, c client.Client) error {
			o := cluster("vap")
			return update(o, func() { o.Labels["matrspace.com/owner"] = "a" })(ctx, c)
		}, "matr-cluster-reserved-labels"},
		{"console changes a reserved label", adminW, func(ctx context.Context, c client.Client) error {
			o := cluster("vap")
			return update(o, func() { o.Labels[clusterv1alpha1.LabelClusterName] = "other" })(ctx, c)
		}, "matr-cluster-reserved-labels"},
		{"console removes a reserved label", adminW, func(ctx context.Context, c client.Client) error {
			o := cluster("vap")
			return update(o, func() { delete(o.Labels, clusterv1alpha1.LabelClusterName) })(ctx, c)
		}, "matr-cluster-reserved-labels"},
		{"console adds an inventory label", adminW, func(ctx context.Context, c client.Client) error {
			o := cluster("vap")
			return update(o, func() { o.Labels["inventory.matrspace.com/region"] = "east" })(ctx, c)
		}, ""},
		{"console creates with a reserved label", adminW, create(withReserved("c1", "cluster.matrspace.com/zone")), "matr-cluster-reserved-labels"},
		{"controller adds a reserved label", cmW, func(ctx context.Context, c client.Client) error {
			o := cluster("vap")
			return update(o, func() { o.Labels["cluster.matrspace.com/zone"] = "a" })(ctx, c)
		}, ""},

		// matr-cluster-agent-revocation（§4.5、§8.1；RFC 0001 §6.10），requireReauth 关闭
		{"console session revokes", adminW, setNBF("revoke"), ""},
		{"PAT revokes", patAdmin.writer(), setNBF("revoke"), "matr-cluster-agent-revocation"},
		{"controller revokes", cmW, setNBF("revoke"), "matr-cluster-agent-revocation"},
		{"another identity revokes", alice.writer(), setNBF("revoke"), "matr-cluster-agent-revocation"},
		{"controller changes the profile", cmW, func(ctx context.Context, c client.Client) error {
			o := cluster("revoke")
			return update(o, func() {
				o.Spec.Agent.PrivilegeProfile, o.Spec.Agent.UpgradePolicy = clusterv1alpha1.PrivilegeProfileRestricted, clusterv1alpha1.UpgradePolicyManual
			})(ctx, c)
		}, ""},
		{"PAT changes the profile", patAdmin.writer(), func(ctx context.Context, c client.Client) error {
			o := cluster("revoke")
			return update(o, func() {
				o.Spec.Agent.PrivilegeProfile, o.Spec.Agent.UpgradePolicy = clusterv1alpha1.PrivilegeProfileRestricted, clusterv1alpha1.UpgradePolicyManual
			})(ctx, c)
		}, "matr-cluster-agent-revocation"},
		{"PAT changes the display name", patAdmin.writer(), func(ctx context.Context, c client.Client) error {
			o := cluster("revoke")
			return update(o, func() { o.Spec.DisplayName = "renamed" })(ctx, c)
		}, ""},
		// 补上 agent 段时 CRD 填的默认档位（Full）不算改档位。
		{"PAT adds an agent section", patAdmin.writer(), func(ctx context.Context, c client.Client) error {
			o := cluster("bare")
			return update(o, func() {
				o.Spec.Agent = &clusterv1alpha1.AgentSpec{CertificateValidity: &metav1.Duration{Duration: 240 * time.Hour}}
			})(ctx, c)
		}, ""},

		// matr-cluster-registration-approval（§4.2 第 8 步；RFC 0001 §6.10；Checkpoint-1 审计 S5）：批准方式改离 Manual
		// 之后，凭令牌的入网请求不经人工核对就批准（泄露而还没用过的令牌也够），身份要求与批准 Enrollment 相同。审计的
		// 复现：PAT 与普通写入者把一个 Managed 集群改成 Automatic 都被放行。
		{"console admin switches approval to Automatic", adminW, setApproval("manual", automatic), ""},
		{"console admin sets Automatic on a cluster without a registration section", adminW, setApproval("bare", automatic), ""},
		{"PAT admin switches approval to Automatic", patAdmin.writer(), setApproval("manual", automatic), "matr-cluster-registration-approval"},
		{"PAT admin sets Automatic on a cluster without a registration section", patAdmin.writer(), setApproval("bare", automatic), "matr-cluster-registration-approval"},
		{"oidc admin switches approval to Automatic", oidcAdmin.writer(), setApproval("manual", automatic), "matr-cluster-registration-approval"},
		{"MCP admin switches approval to Automatic", mcpAdmin.writer(), setApproval("manual", automatic), "matr-cluster-registration-approval"},
		{"console viewer switches approval to Automatic", consoleView.writer(), setApproval("manual", automatic), "matr-cluster-registration-approval"},
		{"another identity switches approval to Automatic", alice.writer(), setApproval("manual", automatic), "matr-cluster-registration-approval"},
		{"gateway switches approval to Automatic", gwW, setApproval("manual", automatic), "matr-cluster-registration-approval"},
		{"controller switches approval to Automatic", cmW, setApproval("manual", automatic), ""},
		// 收紧与不改生效值的写入不限。
		{"PAT admin writes Manual explicitly", patAdmin.writer(), setApproval("bare", manualApproval), ""},
		{"PAT admin switches approval back to Manual", patAdmin.writer(), setApproval("auto", manualApproval), ""},
		{"PAT admin removes the registration section of an Automatic cluster", patAdmin.writer(), setApproval("auto", nil), ""},
		{"PAT admin renames an Automatic cluster", patAdmin.writer(), func(ctx context.Context, c client.Client) error {
			o := cluster("auto")
			return update(o, func() { o.Spec.DisplayName = "renamed" })(ctx, c)
		}, ""},
		{"PAT admin creates a cluster with approval Automatic", patAdmin.writer(), func(ctx context.Context, c client.Client) error {
			o := managed("c1", "")
			o.Spec.Registration = automatic
			return c.Create(ctx, o, dry)
		}, ""},

		// matr-enrollment-placement、matr-enrollment-writes（§4.2 第 8 步；XK38）
		{"gateway creates outside cluster namespaces", gwW, create(enrollment(plainNS, "e1", "")), "matr-enrollment-placement"},
		{"gateway creates in a cluster namespace", gwW, create(enrollment(vapNS, "e1", "")), ""},
		{"gateway creates in matr-hosts", gwW, create(enrollment(hostsNS, "e1", "")), ""},
		{"console creates an enrollment", adminW, create(enrollment(vapNS, "e1", "")), "matr-enrollment-writes"},
		{"gateway creates a pre-approved enrollment", gwW, create(enrollment(vapNS, "e1", clusterv1alpha1.DecisionApproved)), "matr-enrollment-writes"},
		{"controller creates a pre-approved enrollment", cmW, create(enrollment(vapNS, "e1", clusterv1alpha1.DecisionApproved)), ""},
		{"console admin approves", adminW, setDecision(clusterv1alpha1.DecisionApproved), ""},
		{"console admin denies", adminW, setDecision(clusterv1alpha1.DecisionDenied), ""},
		{"console viewer approves", consoleView.writer(), setDecision(clusterv1alpha1.DecisionApproved), "matr-enrollment-writes"},
		{"MCP admin approves", mcpAdmin.writer(), setDecision(clusterv1alpha1.DecisionApproved), "matr-enrollment-writes"},
		{"PAT admin approves", patAdmin.writer(), setDecision(clusterv1alpha1.DecisionApproved), "matr-enrollment-writes"},
		{"gateway approves", gwW, setDecision(clusterv1alpha1.DecisionApproved), "matr-enrollment-writes"},
		{"controller approves", cmW, setDecision(clusterv1alpha1.DecisionApproved), ""},
		{"console viewer labels an enrollment", consoleView.writer(), func(ctx context.Context, c client.Client) error {
			e := &clusterv1alpha1.Enrollment{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "initial-1"}}
			return update(e, func() { e.Labels = map[string]string{"note": "x"} })(ctx, c)
		}, ""},

		// matr-enrollment-status（§4.4 第 6 步；P1.1b 的后续项）：状态只由注册控制器写，网关只在已签发而
		// firstSeenTime 还空着时写上它，别的字段一项不动。
		{"gateway records firstSeenTime", gwW, setStatus(vapNS, "issued-1", seen), ""},
		{"gateway records firstSeenTime with a merge patch", gwW, func(ctx context.Context, c client.Client) error {
			e := &clusterv1alpha1.Enrollment{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "issued-1"}}
			body := fmt.Sprintf(`{"status":{"firstSeenTime":%q}}`, time.Now().UTC().Format(time.RFC3339))
			return c.Status().Patch(ctx, e, client.RawPatch(types.MergePatchType, []byte(body)), dry)
		}, ""},
		{"gateway records firstSeenTime on a host enrollment", gwW, setStatus(hostsNS, "host-renewal-1", seen), ""},
		{"gateway records firstSeenTime on a pending enrollment", gwW, setStatus(vapNS, "initial-1", seen), statusOnlyIssued},
		{"gateway rewrites firstSeenTime", gwW, setStatus(vapNS, "seen-1", func(s *clusterv1alpha1.EnrollmentStatus) {
			s.FirstSeenTime = &metav1.Time{Time: s.FirstSeenTime.Add(-time.Hour)}
		}), statusOnce},
		{"gateway removes firstSeenTime", gwW, setStatus(vapNS, "seen-1", func(s *clusterv1alpha1.EnrollmentStatus) {
			s.FirstSeenTime = nil
		}), statusOnce},
		{"gateway changes the message without firstSeenTime", gwW, setStatus(vapNS, "issued-1", statusMutations["message"]), statusOnce},
		// 原样重发已记下的值（丢了响应后重试，或按缓存补写）放行：什么都不改，不该收到与违规分不清的拒绝。
		{"gateway resends the recorded firstSeenTime", gwW, setStatus(vapNS, "seen-1", func(*clusterv1alpha1.EnrollmentStatus) {}), ""},
		{"gateway resends the recorded firstSeenTime with a merge patch", gwW, func(ctx context.Context, c client.Client) error {
			e := &clusterv1alpha1.Enrollment{}
			if err := h.admin.Get(ctx, client.ObjectKey{Namespace: vapNS, Name: "seen-1"}, e); err != nil {
				return err
			}
			body := fmt.Sprintf(`{"status":{"firstSeenTime":%q}}`, e.Status.FirstSeenTime.UTC().Format(time.RFC3339))
			return c.Status().Patch(ctx, e, client.RawPatch(types.MergePatchType, []byte(body)), dry)
		}, ""},
		{"gateway rewrites firstSeenTime with a merge patch", gwW, func(ctx context.Context, c client.Client) error {
			e := &clusterv1alpha1.Enrollment{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "seen-1"}}
			body := fmt.Sprintf(`{"status":{"firstSeenTime":%q}}`, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
			return c.Status().Patch(ctx, e, client.RawPatch(types.MergePatchType, []byte(body)), dry)
		}, statusOnce},
		{"gateway resends firstSeenTime and changes the message", gwW, setStatus(vapNS, "seen-1", statusMutations["message"]), statusOnlyFirstSeen},
		{"controller writes the status", cmW, setStatus(vapNS, "initial-1", statusMutations["phase"]), ""},
		{"controller records firstSeenTime", cmW, setStatus(vapNS, "issued-1", seen), ""},
		{"console admin writes the status", adminW, setStatus(vapNS, "issued-1", statusMutations["message"]), statusWriters},
		{"PAT admin records firstSeenTime", patAdmin.writer(), setStatus(vapNS, "issued-1", seen), statusWriters},
		{"agent writes an enrollment status", agentW, setStatus(vapNS, "issued-1", seen), statusWriters},
		{"system:masters writes the status", identity{user: "kube-admin", groups: []string{"system:masters"}},
			setStatus(vapNS, "issued-1", statusMutations["message"]), ""},

		// matr-cluster-namespace-guard（§5.4、§6.10；K-35）
		{"console creates a secret in a cluster namespace", adminW,
			create(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "s1"}}), "matr-cluster-namespace-guard"},
		{"controller creates a secret in a cluster namespace", cmW,
			create(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "s1"}}), ""},
		{"console creates a cluster report", adminW,
			create(&clusterv1alpha1.ClusterReport{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "report"}}), "matr-cluster-namespace-guard"},
		{"console deletes a config map", adminW, del(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "cm1"}}), "matr-cluster-namespace-guard"},
		{"compiler creates a compiled binding", compilerW,
			create(roleBinding(vapNS, "matr:hub:cluster:admin", "matr:hub:role:cluster:admin", map[string]string{names.LabelCompiled: names.CompiledHub})), ""},
		{"compiler creates an unlabelled binding", compilerW,
			create(roleBinding(vapNS, "matr:hub:cluster:admin", "matr:hub:role:cluster:admin", nil)), "matr-cluster-namespace-guard"},
		{"compiler updates a compiled binding", compilerW, func(ctx context.Context, c client.Client) error {
			o := rb("matr:hub:cluster:viewer")
			return update(o, func() { o.Annotations = map[string]string{"note": "x"} })(ctx, c)
		}, ""},
		{"compiler deletes a compiled binding", compilerW, del(rb("matr:hub:cluster:viewer")), ""},
		{"compiler strips the label from a compiled binding", compilerW, func(ctx context.Context, c client.Client) error {
			o := rb("matr:hub:cluster:viewer")
			return update(o, func() { delete(o.Labels, names.LabelCompiled) })(ctx, c)
		}, "matr-cluster-namespace-guard"},
		// K-35 的两行拒绝：给不带标签的脚手架 RoleBinding 加标签；删不带标签的脚手架 RoleBinding。脚手架 RoleBinding
		// 的更新另由 matr-cluster-scaffold-bindings 只许控制器做，所以护栏自己的按操作核对另用一个不带标签的普通
		// RoleBinding 验证。
		{"compiler labels the matr:agent binding", compilerW, func(ctx context.Context, c client.Client) error {
			o := rb(names.RoleAgent)
			return update(o, func() { o.Labels = map[string]string{names.LabelCompiled: names.CompiledHub} })(ctx, c)
		}, "matr-cluster-namespace-guard|matr-cluster-scaffold-bindings"},
		{"compiler labels an unlabelled binding", compilerW, func(ctx context.Context, c client.Client) error {
			o := rb("viewers")
			return update(o, func() { o.Labels = map[string]string{names.LabelCompiled: names.CompiledHub} })(ctx, c)
		}, "matr-cluster-namespace-guard"},
		{"compiler deletes the matr:agent binding", compilerW, del(rb(names.RoleAgent)), "matr-cluster-namespace-guard"},
		{"agent removes its finalizer", agentW, func(ctx context.Context, c client.Client) error {
			o := bd("tenant.roles")
			return update(o, func() { o.Finalizers = []string{"example.com/keep"} })(ctx, c)
		}, ""},
		{"another cluster's agent removes the finalizer", otherAgentW, func(ctx context.Context, c client.Client) error {
			o := bd("tenant.roles")
			return update(o, func() { o.Finalizers = []string{"example.com/keep"} })(ctx, c)
		}, "matr-cluster-namespace-guard"},
		{"agent creates a bundle deployment", agentW, create(bundleDeployment(vapNS, "system.about")), "matr-cluster-namespace-guard"},
		{"garbage collector deletes a config map", kcm("generic-garbage-collector"),
			del(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "cm1"}}), ""},
		{"kube-controller-manager deletes a config map", identity{user: "system:kube-controller-manager"}.writer(),
			del(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "cm1"}}), ""},
		{"root CA publisher writes kube-root-ca.crt", kcm("root-ca-cert-publisher"),
			create(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "kube-root-ca.crt"}}), ""},
		{"root CA publisher writes another config map", kcm("root-ca-cert-publisher"),
			create(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "other"}}), "matr-cluster-namespace-guard"},
		{"service account controller creates default", kcm("service-account-controller"),
			create(&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "default"}}), ""},
		{"service account controller creates matr-agent", kcm("service-account-controller"),
			create(&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "matr-agent"}}), "matr-cluster-namespace-guard"},

		// matr-hub-agent-finalizer（附录 B.5）
		{"agent removes the finalizer of a live bundle deployment", agentW, func(ctx context.Context, c client.Client) error {
			o := bd("system.registration")
			return update(o, func() { o.Finalizers = nil })(ctx, c)
		}, "matr-hub-agent-finalizer"},
		{"agent changes labels while removing its finalizer", agentW, func(ctx context.Context, c client.Client) error {
			o := bd("tenant.roles")
			return update(o, func() { o.Finalizers, o.Labels = []string{"example.com/keep"}, map[string]string{"x": "y"} })(ctx, c)
		}, "matr-hub-agent-finalizer"},
		{"agent changes the spec", agentW, func(ctx context.Context, c client.Client) error {
			o := bd("tenant.roles")
			return update(o, func() { o.Finalizers, o.Spec.Priority = []string{"example.com/keep"}, 5 })(ctx, c)
		}, "matr-hub-agent-finalizer"},
		{"agent removes another finalizer", agentW, func(ctx context.Context, c client.Client) error {
			o := bd("tenant.roles")
			return update(o, func() { o.Finalizers = []string{deliveryv1alpha1.AgentCleanupFinalizer} })(ctx, c)
		}, "matr-hub-agent-finalizer"},

		// matr-hub-agent-lease（附录 B.5）
		{"agent renews its lease", agentW, update(lease, func() {
			now := metav1.NewMicroTime(time.Now())
			lease.Spec.RenewTime = &now
		}), ""},
		{"agent takes the lease for another ID", agentW, update(lease, func() { lease.Spec.HolderIdentity = ptr.To(vapID2) }), "matr-hub-agent-lease"},

		// matr-registration-secrets（§4.2 第 2 步；MC-05）
		{"gateway creates a join token", gwW, create(joinToken("jt-tokenbbbbb")), ""},
		{"gateway creates an opaque secret", gwW, func(ctx context.Context, c client.Client) error {
			s := joinToken("jt-tokenbbbbb")
			s.Type = corev1.SecretTypeOpaque
			return c.Create(ctx, s, dry)
		}, "matr-registration-secrets"},
		{"gateway creates a token with another name", gwW, create(joinToken("tokenbbbbb")), "matr-registration-secrets"},
		{"gateway pre-consumes a token", gwW, func(ctx context.Context, c client.Client) error {
			s := joinToken("jt-tokenbbbbb")
			s.Annotations = map[string]string{"registration.matrspace.com/consumed-by": "x"}
			return c.Create(ctx, s, dry)
		}, "matr-registration-secrets"},
		{"gateway updates a token", gwW, update(token, func() { token.Labels["x"] = "y" }), "matr-registration-secrets"},
		{"gateway deletes a token", gwW, del(token), "matr-registration-secrets"},
		{"controller updates a token", cmW, update(token, func() {
			token.Annotations = map[string]string{"registration.matrspace.com/failures": "1"}
		}), ""},
		{"controller deletes a token", cmW, del(token), ""},
		{"console creates a token", adminW, create(joinToken("jt-tokenbbbbb")), "matr-registration-secrets"},
		// 脚本方式的主机令牌（生命周期规格 L-7、§10.2）：网关只建 mode script 的。
		{"gateway creates a script host token", gwW, create(hostToken("ht-tokenccccc", "script")), ""},
		{"gateway creates an SSH host token", gwW, create(hostToken("ht-tokenccccc", "ssh")), "matr-registration-secrets"},
		{"gateway creates a host token without the kind label", gwW, func(ctx context.Context, c client.Client) error {
			s := hostToken("ht-tokenccccc", "script")
			delete(s.Labels, "registration.matrspace.com/kind")
			return c.Create(ctx, s, dry)
		}, "matr-registration-secrets"},
		{"gateway creates a host token named like a join token", gwW, create(hostToken("jt-tokenccccc", "script")), "matr-registration-secrets"},
		{"gateway pre-consumes a host token", gwW, func(ctx context.Context, c client.Client) error {
			s := hostToken("ht-tokenccccc", "script")
			s.Annotations = map[string]string{"registration.matrspace.com/consumed-by": "x"}
			return c.Create(ctx, s, dry)
		}, "matr-registration-secrets"},
		{"console creates a host token", adminW, create(hostToken("ht-tokenccccc", "script")), "matr-registration-secrets"},

		// matr-cluster-scaffold-bindings
		{"scaffold role bound outside a cluster namespace", cmW, create(roleBinding(plainNS, "x", names.RoleAgent, nil)), "matr-cluster-scaffold-bindings"},
		{"scaffold role bound cluster-wide", cmW, create(&rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "x"},
			RoleRef:  rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: names.RoleControllerManagerClusterNS},
			Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Namespace: envPlatformNS, Name: names.ServiceAccountControllerManager}}}),
			"matr-cluster-scaffold-bindings"},
		{"scaffold role bound in a cluster namespace", cmW, create(roleBinding(vapNS, "x", names.RoleGatewayTokenAgent, nil)), ""},
		{"other role bound outside a cluster namespace", cmW, create(roleBinding(plainNS, "x", "view", nil)), ""},
		// 集群 ID 标签不足以当作集群命名空间：名字也要是 matr-cluster-<名>。
		{"controller binds cluster-ns in a mislabelled namespace", cmW,
			create(roleBinding(mislabelledNS, "x", names.RoleControllerManagerClusterNS, nil)), "matr-cluster-scaffold-bindings"},
		// 授予者只有集群控制器：编译器的 hub RoleBinding 能过命名空间护栏（K-35），过不了这一条。
		{"compiler binds a scaffold role in a cluster namespace", compilerW,
			create(roleBinding(vapNS, "x", names.RoleAgent, map[string]string{names.LabelCompiled: names.CompiledHub})), "matr-cluster-scaffold-bindings"},

		// matr-cluster-namespace-labels（§6.6）
		{"console labels a namespace as a cluster", adminW, func(ctx context.Context, c client.Client) error {
			o := ns(plainNS)
			return update(o, func() { o.Labels[clusterv1alpha1.LabelClusterID] = vapID2 })(ctx, c)
		}, "matr-cluster-namespace-labels"},
		{"console unlabels a cluster namespace", adminW, func(ctx context.Context, c client.Client) error {
			o := ns(vapNS)
			return update(o, func() { delete(o.Labels, clusterv1alpha1.LabelClusterID) })(ctx, c)
		}, "matr-cluster-namespace-labels"},
		{"console adds an unrelated label", adminW, func(ctx context.Context, c client.Client) error {
			o := ns(vapNS)
			return update(o, func() { o.Labels["team"] = "x" })(ctx, c)
		}, ""},
		{"console creates a cluster-labeled namespace", adminW, create(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
			Name: "matr-cluster-x", Labels: map[string]string{clusterv1alpha1.LabelClusterID: "x"}}}), "matr-cluster-namespace-labels"},
		{"console deletes a cluster namespace", adminW, del(ns(vapNS)), "matr-cluster-namespace-labels"},
		// 集群 ID 标签只加在 matr-cluster-<名> 上，控制器也一样：否则它给别的命名空间打上标签，就能在那里绑
		// matr:controller-manager:cluster-ns。
		{"controller labels a namespace as a cluster", cmW, func(ctx context.Context, c client.Client) error {
			o := ns(plainNS)
			return update(o, func() { o.Labels[clusterv1alpha1.LabelClusterID] = vapID2 })(ctx, c)
		}, "matr-cluster-namespace-labels"},
		{"controller creates a cluster-labeled namespace with another name", cmW, create(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
			Name: "cluster-x", Labels: map[string]string{clusterv1alpha1.LabelClusterID: "x"}}}), "matr-cluster-namespace-labels"},
		{"controller creates a cluster namespace", cmW, create(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
			Name: "matr-cluster-x", Labels: map[string]string{clusterv1alpha1.LabelClusterID: "x"}}}), ""},
		{"controller changes the ID on a mislabelled namespace", cmW, func(ctx context.Context, c client.Client) error {
			o := ns(mislabelledNS)
			return update(o, func() { o.Labels[clusterv1alpha1.LabelClusterID] = vapID2 })(ctx, c)
		}, "matr-cluster-namespace-labels"},
		{"controller removes the ID from a mislabelled namespace", cmW, func(ctx context.Context, c client.Client) error {
			o := ns(mislabelledNS)
			return update(o, func() { delete(o.Labels, clusterv1alpha1.LabelClusterID) })(ctx, c)
		}, ""},
		// 已经误标的命名空间上无关的改动照常放行。
		{"console adds an unrelated label to a mislabelled namespace", adminW, func(ctx context.Context, c client.Client) error {
			o := ns(mislabelledNS)
			return update(o, func() { o.Labels["team"] = "x" })(ctx, c)
		}, ""},
		{"controller deletes a cluster namespace", cmW, del(ns(vapNS)), ""},
		{"console deletes another namespace", adminW, del(ns(plainNS)), ""},
		// namespaces/status 与 namespaces/finalize 同样保留标签的改动（Checkpoint-1 审计 S6）。
		{"console removes the cluster ID through namespaces/finalize", adminW, nsSub(vapNS, "finalize", dropClusterID), "matr-cluster-namespace-labels"},
		{"console removes the cluster ID through namespaces/status", adminW, nsSub(vapNS, "status", dropClusterID), "matr-cluster-namespace-labels"},
		{"console changes the cluster name label through namespaces/finalize", adminW, nsSub(vapNS, "finalize", func(o *corev1.Namespace) {
			o.Labels[clusterv1alpha1.LabelClusterName] = "other"
		}), "matr-cluster-namespace-labels"},
		{"console labels a namespace as a cluster through namespaces/finalize", adminW, nsSub(plainNS, "finalize", addClusterID), "matr-cluster-namespace-labels"},
		{"console labels a namespace as a cluster through namespaces/status", adminW, nsSub(plainNS, "status", addClusterID), "matr-cluster-namespace-labels"},
		{"controller labels a namespace as a cluster through namespaces/status", cmW, nsSub(plainNS, "status", addClusterID), "matr-cluster-namespace-labels"},
		{"console adds an unrelated label through namespaces/status", adminW, nsSub(vapNS, "status", func(o *corev1.Namespace) {
			o.Labels["team"] = "x"
		}), ""},
		// kube-controller-manager 的命名空间控制器经子资源只改 status 与 spec.finalizers，不动标签。
		{"namespace controller finalizes a cluster namespace", kcm("namespace-controller"), nsSub(vapNS, "finalize", func(o *corev1.Namespace) {
			o.Spec.Finalizers = nil
		}), ""},
		{"namespace controller updates a cluster namespace's status", kcm("namespace-controller"), nsSub(vapNS, "status", func(o *corev1.Namespace) {
			o.Status.Conditions = append(o.Status.Conditions, corev1.NamespaceCondition{Type: corev1.NamespaceDeletionContentFailure,
				Status: corev1.ConditionFalse, Reason: "ContentDeleted", LastTransitionTime: metav1.Now()})
		}), ""},

		// 本地管理员（决定 XK-48）：kubeadm 的 admin.conf 所在的组 kubeadm:cluster-admins 与 system:masters 一样放行；
		// 同样绑了 cluster-admin 而组名不同的身份照样受约束。逐条覆盖放行本地管理员的每一条策略。
		{"local admin creates a Cluster with a clusterID", localAdmin, create(managed("c1", vapID2)), ""},
		{"another cluster-admin creates a Cluster with a clusterID", otherClusterAdmin, create(managed("c1", vapID2)), "matr-cluster-id"},
		{"local admin deletes the Hub", localAdmin, del(cluster("hub")), ""},
		{"another cluster-admin deletes the Hub", otherClusterAdmin, del(cluster("hub")), "matr-cluster-type"},
		{"local admin adds a reserved label", localAdmin, func(ctx context.Context, c client.Client) error {
			o := cluster("vap")
			return update(o, func() { o.Labels["cluster.matrspace.com/zone"] = "a" })(ctx, c)
		}, ""},
		{"another cluster-admin adds a reserved label", otherClusterAdmin, func(ctx context.Context, c client.Client) error {
			o := cluster("vap")
			return update(o, func() { o.Labels["cluster.matrspace.com/zone"] = "a" })(ctx, c)
		}, "matr-cluster-reserved-labels"},
		{"local admin revokes", localAdmin, setNBF("revoke"), ""},
		{"another cluster-admin revokes", otherClusterAdmin, setNBF("revoke"), "matr-cluster-agent-revocation"},
		{"local admin switches approval to Automatic", localAdmin, setApproval("manual", automatic), ""},
		{"another cluster-admin switches approval to Automatic", otherClusterAdmin, setApproval("manual", automatic), "matr-cluster-registration-approval"},
		{"local admin creates an enrollment outside cluster namespaces", localAdmin, create(enrollment(plainNS, "e1", "")), ""},
		{"another cluster-admin creates an enrollment outside cluster namespaces", otherClusterAdmin, create(enrollment(plainNS, "e1", "")), "matr-enrollment-placement"},
		{"local admin approves", localAdmin, setDecision(clusterv1alpha1.DecisionApproved), ""},
		{"another cluster-admin approves", otherClusterAdmin, setDecision(clusterv1alpha1.DecisionApproved), "matr-enrollment-writes"},
		{"local admin writes an enrollment status", localAdmin, setStatus(vapNS, "issued-1", statusMutations["message"]), ""},
		{"another cluster-admin writes an enrollment status", otherClusterAdmin, setStatus(vapNS, "issued-1", statusMutations["message"]), statusWriters},
		{"local admin creates a secret in a cluster namespace", localAdmin,
			create(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "s1"}}), ""},
		{"another cluster-admin creates a secret in a cluster namespace", otherClusterAdmin,
			create(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: "s1"}}), "matr-cluster-namespace-guard"},
		// XK-47：v0.3.0 的脚本入网由本地 matrctl host enroll-command 以 admin.conf 建主机令牌的哈希 Secret。
		{"local admin creates a host token", localAdmin, create(hostToken("ht-tokenddddd", "script")), ""},
		{"another cluster-admin creates a host token", otherClusterAdmin, create(hostToken("ht-tokenddddd", "script")), "matr-registration-secrets"},
		{"local admin binds a scaffold role outside a cluster namespace", localAdmin, create(roleBinding(plainNS, "x", names.RoleAgent, nil)), ""},
		{"another cluster-admin binds a scaffold role outside a cluster namespace", otherClusterAdmin,
			create(roleBinding(plainNS, "x", names.RoleAgent, nil)), "matr-cluster-scaffold-bindings"},
		{"local admin deletes a cluster namespace", localAdmin, del(ns(vapNS)), ""},
		{"another cluster-admin deletes a cluster namespace", otherClusterAdmin, del(ns(vapNS)), "matr-cluster-namespace-labels"},
		{"local admin removes the cluster ID through namespaces/finalize", localAdmin, nsSub(vapNS, "finalize", dropClusterID), ""},
		{"another cluster-admin removes the cluster ID through namespaces/finalize", otherClusterAdmin,
			nsSub(vapNS, "finalize", dropClusterID), "matr-cluster-namespace-labels"},
	}
	// 网关连同 firstSeenTime 改 status 的任何别的字段都被拒绝；字段逐个来自 statusMutations（与 EnrollmentStatus 的字段
	// 一一对应，TestEnrollmentStatusPolicyCoversAllFields 核对）。
	for _, field := range slices.Sorted(maps.Keys(statusMutations)) {
		cases = append(cases, admissionCase{"gateway records firstSeenTime and changes " + field, gwW,
			setStatus(hostsNS, "host-renewal-1", and(seen, statusMutations[field])), statusOnlyFirstSeen})
	}
	runAdmissionCases(t, h, cases)

	// 网关补写 firstSeenTime 的真实重试（不试运行，复核的复现）：同一个合并补丁发两次，第二次是什么都不改的重试，照样
	// 放行；换一个时刻再写被拒，记下的值不变。修复之前第二次就被拒。
	t.Run("gateway retries the firstSeenTime write", func(t *testing.T) {
		e := enrollment(vapNS, "retry-1", clusterv1alpha1.DecisionApproved)
		if err := h.admin.Create(ctx, e); err != nil {
			t.Fatal(err)
		}
		e.Status = issuedStatus(false)
		if err := h.admin.Status().Update(ctx, e); err != nil {
			t.Fatalf("issue: %v", err)
		}
		at := time.Now().UTC().Truncate(time.Second)
		patch := func(at time.Time) error {
			body := fmt.Sprintf(`{"status":{"firstSeenTime":%q}}`, at.Format(time.RFC3339))
			o := &clusterv1alpha1.Enrollment{ObjectMeta: metav1.ObjectMeta{Namespace: vapNS, Name: e.Name}}
			return h.as(gwW).Status().Patch(ctx, o, client.RawPatch(types.MergePatchType, []byte(body)))
		}
		if err := patch(at); err != nil {
			t.Fatalf("first write: %v", err)
		}
		if err := patch(at); err != nil {
			t.Fatalf("identical retry: %v", err)
		}
		policy, message, _ := strings.Cut(statusOnce, ": ")
		if err := patch(at.Add(time.Minute)); !deniedBy(err, policy) || !strings.Contains(err.Error(), message) {
			t.Fatalf("rewrite: want denied by %s, got %v", statusOnce, err)
		}
		got := &clusterv1alpha1.Enrollment{}
		if err := h.admin.Get(ctx, client.ObjectKeyFromObject(e), got); err != nil {
			t.Fatal(err)
		}
		if got.Status.FirstSeenTime == nil || !got.Status.FirstSeenTime.Equal(&metav1.Time{Time: at}) {
			t.Fatalf("firstSeenTime is %v, want %v", got.Status.FirstSeenTime, at)
		}
	})

	// admission.requireReauth 打开：会话之外还要带本次操作的重新认证（RFC 0001 §6.10，决定 K-39）。
	for _, p := range []string{"matr-cluster-agent-revocation", "matr-enrollment-writes", "matr-cluster-registration-approval"} {
		setRequireReauth(t, h, p)
	}
	h.eventually("requireReauth takes effect", time.Minute, func() error {
		if err := setNBF("revoke")(ctx, h.as(adminW)); !deniedBy(err, "matr-cluster-agent-revocation") {
			return errors.Join(errors.New("not denied yet"), err)
		}
		return nil
	})
	runAdmissionCases(t, h, []admissionCase{
		{"session without re-authentication revokes", adminW, setNBF("revoke"), "matr-cluster-agent-revocation"},
		{"re-authenticated session revokes", reauthAdmin.writer(), setNBF("revoke"), ""},
		{"re-authenticated PAT revokes", patAdmin.with("matrspace.com/reauth", "true").writer(), setNBF("revoke"), "matr-cluster-agent-revocation"},
		{"session without re-authentication approves", adminW, setDecision(clusterv1alpha1.DecisionApproved), "matr-enrollment-writes"},
		{"re-authenticated session approves", reauthAdmin.writer(), setDecision(clusterv1alpha1.DecisionApproved), ""},
		{"controller approves without re-authentication", cmW, setDecision(clusterv1alpha1.DecisionApproved), ""},
		{"session without re-authentication switches approval to Automatic", adminW, setApproval("manual", automatic), "matr-cluster-registration-approval"},
		{"re-authenticated session switches approval to Automatic", reauthAdmin.writer(), setApproval("manual", automatic), ""},
		{"re-authenticated PAT switches approval to Automatic", patAdmin.with("matrspace.com/reauth", "true").writer(),
			setApproval("manual", automatic), "matr-cluster-registration-approval"},
		{"controller switches approval to Automatic without re-authentication", cmW, setApproval("manual", automatic), ""},
		{"local admin switches approval to Automatic without re-authentication", localAdmin, setApproval("manual", automatic), ""},
	})
}

// TestAdmissionClusterNamespaceSubresources 是 Checkpoint-1 审计 S6 的复现改成的回归测试，不试运行，看真实的结果：
// 一个只有命名空间的 get、delete 与 namespaces/finalize、namespaces/status 写权限的身份（不是本地管理员）先经子资源
// 去掉集群命名空间的 cluster.matrspace.com/ 标签，再删这个命名空间——修复之前前一步放行，后一步随之放行，集群的身份
// 记录、脚手架与 BundleDeployment 随命名空间一起没了。反过来经子资源给别的命名空间加集群 ID 标签，修复之前也放行，
// 之后那里的写入被 matr-cluster-namespace-guard 挡住。kube-controller-manager 的命名空间控制器经同样两个子资源收尾
// 删除中的集群命名空间，照常通过。
func TestAdmissionClusterNamespaceSubresources(t *testing.T) {
	h := startEnvtest(t)
	ctx := h.ctx
	const victim, bystander = "matr-cluster-u", "bystander"
	h.create(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: victim, Labels: map[string]string{
		clusterv1alpha1.LabelClusterID: vapID, clusterv1alpha1.LabelClusterName: "u", LabelClusterType: "Managed"}}})
	h.create(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: bystander}})
	h.create(&rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "test:ns-janitor"}, Rules: []rbacv1.PolicyRule{{
		APIGroups: []string{""}, Resources: []string{"namespaces", "namespaces/finalize", "namespaces/status"},
		Verbs: []string{"get", "list", "update", "delete"},
	}}})
	h.create(&rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "test:ns-janitor"},
		RoleRef:  rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "test:ns-janitor"},
		Subjects: []rbacv1.Subject{{Kind: "User", APIGroup: rbacv1.GroupName, Name: "janitor"}}})
	janitor := h.as(identity{user: "janitor"})
	get := func(name string) *corev1.Namespace {
		t.Helper()
		o := &corev1.Namespace{}
		if err := h.admin.Get(ctx, client.ObjectKey{Name: name}, o); err != nil {
			t.Fatal(err)
		}
		return o
	}
	wantDenied := func(what string, err error) {
		t.Helper()
		if !deniedBy(err, "matr-cluster-namespace-labels") {
			t.Fatalf("%s: want denied by matr-cluster-namespace-labels, got %v", what, err)
		}
	}
	clusterLabels := func(o *corev1.Namespace) map[string]string {
		got := map[string]string{}
		for k, v := range o.Labels {
			if strings.HasPrefix(k, "cluster.matrspace.com/") {
				got[k] = v
			}
		}
		return got
	}
	want := clusterLabels(get(victim))

	wantDenied("delete the cluster namespace", janitor.Delete(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: victim}}))
	for _, sub := range []string{"finalize", "status"} {
		o := get(victim)
		for k := range clusterLabels(o) {
			delete(o.Labels, k)
		}
		wantDenied("strip the cluster labels through namespaces/"+sub, janitor.SubResource(sub).Update(ctx, o))
	}
	if got := clusterLabels(get(victim)); !maps.Equal(got, want) {
		t.Fatalf("cluster labels changed: %v, want %v", got, want)
	}
	wantDenied("delete the cluster namespace after the attempts", janitor.Delete(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: victim}}))
	if o := get(victim); o.DeletionTimestamp != nil {
		t.Fatalf("the cluster namespace is being deleted: %v", o.DeletionTimestamp)
	}

	for _, sub := range []string{"finalize", "status"} {
		o := get(bystander)
		o.Labels[clusterv1alpha1.LabelClusterID] = "x"
		wantDenied("label another namespace as a cluster through namespaces/"+sub, janitor.SubResource(sub).Update(ctx, o))
	}
	if got := clusterLabels(get(bystander)); len(got) != 0 {
		t.Fatalf("%s gained cluster labels: %v", bystander, got)
	}
	// 没被标成集群命名空间，护栏不管那里：普通写入照常放行。
	if err := h.as(alice.writer()).Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: bystander, Name: "c"}},
		client.DryRunAll); err != nil {
		t.Fatalf("write into %s: %v", bystander, err)
	}

	// 集群控制器删除集群命名空间；envtest 没有 kube-controller-manager，由测试以命名空间控制器的身份收尾：写 status，
	// 再经 finalize 去掉 spec.finalizers，命名空间随之消失。
	if err := h.as(idCM).Delete(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: victim}}); err != nil {
		t.Fatalf("controller deletes the cluster namespace: %v", err)
	}
	nsController := h.as(serviceAccount("kube-system", "namespace-controller"))
	o := get(victim)
	o.Status.Conditions = append(o.Status.Conditions, corev1.NamespaceCondition{Type: corev1.NamespaceDeletionContentFailure,
		Status: corev1.ConditionFalse, Reason: "ContentDeleted", LastTransitionTime: metav1.Now()})
	if err := nsController.Status().Update(ctx, o); err != nil {
		t.Fatalf("namespace controller updates the status: %v", err)
	}
	o = get(victim)
	o.Spec.Finalizers = nil
	if err := nsController.SubResource("finalize").Update(ctx, o); err != nil {
		t.Fatalf("namespace controller finalizes: %v", err)
	}
	h.eventually("cluster namespace gone", 30*time.Second, func() error {
		switch err := h.admin.Get(ctx, client.ObjectKey{Name: victim}, &corev1.Namespace{}); {
		case apierrors.IsNotFound(err):
			return nil
		case err != nil:
			return err
		default:
			return errors.New("still there")
		}
	})
}

func runAdmissionCases(t *testing.T, h *harness, cases []admissionCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.op(h.ctx, h.as(tc.as))
			switch {
			case tc.denied == "" && err != nil:
				t.Fatalf("want allowed, got %v", err)
			case tc.denied != "" && !slices.ContainsFunc(strings.Split(tc.denied, "|"), func(p string) bool {
				policy, message, _ := strings.Cut(p, ": ")
				return deniedBy(err, policy) && strings.Contains(err.Error(), message)
			}):
				t.Fatalf("want denied by %s, got %v", tc.denied, err)
			}
		})
	}
}

// setRequireReauth 把策略 policy 的变量 requireReauth 改成 true，相当于 chart 取值 admission.requireReauth=true。
func setRequireReauth(t *testing.T, h *harness, policy string) {
	t.Helper()
	var p admissionregistrationv1.ValidatingAdmissionPolicy
	if err := h.admin.Get(h.ctx, client.ObjectKey{Name: policy}, &p); err != nil {
		t.Fatal(err)
	}
	found := false
	for i := range p.Spec.Variables {
		if p.Spec.Variables[i].Name == "requireReauth" {
			if p.Spec.Variables[i].Expression != "false" {
				t.Fatalf("%s: requireReauth renders as %q by default, want false", policy, p.Spec.Variables[i].Expression)
			}
			p.Spec.Variables[i].Expression = "true"
			found = true
		}
	}
	if !found {
		t.Fatalf("%s has no requireReauth variable", policy)
	}
	if err := h.admin.Update(h.ctx, &p); err != nil {
		t.Fatal(err)
	}
}
