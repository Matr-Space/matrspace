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
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
	"matrspace.com/matrspace/internal/scheme"
)

type fakeProber struct{ p Probe }

func (f fakeProber) Probe(context.Context) (Probe, error) { return f.p, nil }

var testNow = time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)

func newClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	s := runtime.NewScheme()
	if err := scheme.AddAll(s); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).
		WithIndex(&clusterv1alpha1.Cluster{}, IndexClusterID, IndexClusterIDFunc).
		WithStatusSubresource(&clusterv1alpha1.Cluster{}, &clusterv1alpha1.ClusterReport{}, &clusterv1alpha1.Enrollment{}).
		Build()
}

func newReconciler(c client.Client, p Prober) (*ClusterReconciler, *events.FakeRecorder) {
	rec := events.NewFakeRecorder(32)
	return &ClusterReconciler{
		Client: c, APIReader: c, PlatformNamespace: names.PlatformNamespace, Prober: p, Recorder: rec,
		Now: func() time.Time { return testNow },
	}, rec
}

func reconcileName(t *testing.T, r *ClusterReconciler, name string) ctrl.Result {
	t.Helper()
	res, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: name}})
	if err != nil {
		t.Fatalf("reconcile %s: %v", name, err)
	}
	return res
}

func getCluster(t *testing.T, c client.Client, name string) *clusterv1alpha1.Cluster {
	t.Helper()
	var got clusterv1alpha1.Cluster
	if err := c.Get(context.Background(), types.NamespacedName{Name: name}, &got); err != nil {
		t.Fatal(err)
	}
	return &got
}

func wantCondition(t *testing.T, c *clusterv1alpha1.Cluster, typ string, status metav1.ConditionStatus, reason string) {
	t.Helper()
	cond := meta.FindStatusCondition(c.Status.Conditions, typ)
	if cond == nil || cond.Status != status || cond.Reason != reason {
		t.Fatalf("%s: want %s/%s, got %+v", typ, status, reason, cond)
	}
}

// scaffoldNames 列出命名空间里存在的脚手架对象，形如 "RoleBinding/matr:agent"。
func scaffoldNames(t *testing.T, r client.Reader, ns string) []string {
	t.Helper()
	ctx := context.Background()
	var out []string
	for _, o := range []client.Object{
		&rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: ControllerManagerBinding}},
		&rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: names.RoleAgent}},
		&rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: names.RoleGatewayTokenAgent}},
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: clusterv1alpha1.AgentServiceAccount}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: clusterv1alpha1.AgentIdentitySecret}},
		&coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Name: clusterv1alpha1.HeartbeatLeaseName}},
		&clusterv1alpha1.ClusterReport{ObjectMeta: metav1.ObjectMeta{Name: clusterv1alpha1.ReportName}},
		&corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: ResourceQuotaName}},
	} {
		err := r.Get(ctx, client.ObjectKey{Namespace: ns, Name: o.GetName()}, o)
		switch {
		case err == nil:
			out = append(out, fmt.Sprintf("%T/%s", o, o.GetName())[1:])
		case !apierrors.IsNotFound(err):
			t.Fatal(err)
		}
	}
	return out
}

func TestHubGetsUUIDNamespaceSubsetAndStatus(t *testing.T) {
	hub := &clusterv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "host", Generation: 1},
		Spec:       clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeHub},
	}
	c := newClient(t, hub)
	r, _ := newReconciler(c, fakeProber{Probe{Version: "v1.36.6", Nodes: 1, Ready: 1, Minor: 36, MinorOkay: true}})
	if res := reconcileName(t, r, "host"); res.RequeueAfter != ProbeInterval {
		t.Fatalf("hub should be re-probed, got %+v", res)
	}
	got := getCluster(t, c, "host")
	if !isUUIDv4(got.Spec.ClusterID) {
		t.Fatalf("cluster ID %q is not a lower-case UUIDv4", got.Spec.ClusterID)
	}
	if len(got.Finalizers) != 0 {
		t.Fatalf("the Hub cluster must not get a finalizer: %v", got.Finalizers)
	}
	if got.Status.KubernetesVersion != "v1.36.6" || got.Status.ReadyNodeCount != 1 || got.Status.Phase != clusterv1alpha1.ClusterPhaseConnected {
		t.Fatalf("unexpected status %+v", got.Status)
	}
	wantCondition(t, got, clusterv1alpha1.ClusterReady, metav1.ConditionTrue, "Probed")
	wantCondition(t, got, clusterv1alpha1.ClusterImpersonationReady, metav1.ConditionTrue, clusterv1alpha1.ImpersonationReasonConstrained)
	wantCondition(t, got, clusterv1alpha1.ClusterIDConflict, metav1.ConditionFalse, ReasonUniqueID)
	if meta.FindStatusCondition(got.Status.Conditions, clusterv1alpha1.ClusterAgentConnected) != nil {
		t.Fatal("the Hub cluster has no remote agent and no AgentConnected condition")
	}

	var ns corev1.Namespace
	if err := c.Get(context.Background(), types.NamespacedName{Name: "matr-cluster-host"}, &ns); err != nil {
		t.Fatalf("cluster namespace: %v", err)
	}
	if !hasAll(ns.Labels, map[string]string{
		clusterv1alpha1.LabelClusterName: "host", clusterv1alpha1.LabelClusterID: got.Spec.ClusterID, LabelClusterType: "Hub",
		LabelManagedBy: ManagedByMatrSpace, LabelPodSecurityEnforce: "restricted", names.LabelScope: "cluster",
	}) {
		t.Fatalf("cluster namespace labels %v", ns.Labels)
	}
	// 决定 K-15 的子集：没有身份 Secret 与 ResourceQuota。
	want := []string{
		"v1.RoleBinding/" + ControllerManagerBinding, "v1.RoleBinding/" + names.RoleAgent, "v1.RoleBinding/" + names.RoleGatewayTokenAgent,
		"v1.ServiceAccount/matr-agent", "v1.Lease/agent", "v1alpha1.ClusterReport/report",
	}
	if got := scaffoldNames(t, c, ns.Name); !slices.Equal(got, want) {
		t.Fatalf("hub scaffolding = %v, want %v", got, want)
	}
	if ok, why, err := ScaffoldingReady(context.Background(), c, got); err != nil || !ok {
		t.Fatalf("ScaffoldingReady = %v, %q, %v", ok, why, err)
	}

	// 再调谐一次：集群 ID 不变。
	id := got.Spec.ClusterID
	reconcileName(t, r, "host")
	if got := getCluster(t, c, "host"); got.Spec.ClusterID != id {
		t.Fatalf("cluster ID changed from %s to %s", id, got.Spec.ClusterID)
	}
}

func TestHubImpersonationFromVersionAndReport(t *testing.T) {
	hub := &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "host"}, Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeHub}}
	c := newClient(t, hub)
	r, _ := newReconciler(c, fakeProber{Probe{Version: "v1.35.2", Nodes: 1, Ready: 1, Minor: 35}})
	reconcileName(t, r, "host")
	wantCondition(t, getCluster(t, c, "host"), clusterv1alpha1.ClusterImpersonationReady, metav1.ConditionFalse,
		clusterv1alpha1.ImpersonationReasonConstrainedUnavailable)

	// 网关进程内的 agent 写了探测结果之后，以它为准（决定 K-15）。
	var report clusterv1alpha1.ClusterReport
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "matr-cluster-host", Name: "report"}, &report); err != nil {
		t.Fatal(err)
	}
	report.Status.Capabilities = &clusterv1alpha1.ReportCapabilities{ConstrainedImpersonation: &clusterv1alpha1.ConstrainedImpersonationProbe{
		Result: clusterv1alpha1.ProbeMisconfigured, Message: "step 1 denied"}}
	if err := c.Status().Update(context.Background(), &report); err != nil {
		t.Fatal(err)
	}
	reconcileName(t, r, "host")
	wantCondition(t, getCluster(t, c, "host"), clusterv1alpha1.ClusterImpersonationReady, metav1.ConditionFalse,
		clusterv1alpha1.ImpersonationReasonMisconfigured)
}

func TestManagedClusterScaffoldingAndStatus(t *testing.T) {
	ctx := context.Background()
	edge := &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "edge", Generation: 2},
		Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeManaged}}
	c := newClient(t, edge)
	r, _ := newReconciler(c, nil)
	if res := reconcileName(t, r, "edge"); res.RequeueAfter != StatusInterval {
		t.Fatalf("a member cluster is re-checked every %s, got %+v", StatusInterval, res)
	}
	got := getCluster(t, c, "edge")
	if !isUUIDv4(got.Spec.ClusterID) || !slices.Contains(got.Finalizers, clusterv1alpha1.ClusterFinalizer) {
		t.Fatalf("want a UUIDv4 ID and the cleanup finalizer, got %q %v", got.Spec.ClusterID, got.Finalizers)
	}
	if n := scaffoldNames(t, c, "matr-cluster-edge"); len(n) != 8 {
		t.Fatalf("managed scaffolding = %v, want all eight objects", n)
	}
	var rb rbacv1.RoleBinding
	if err := c.Get(ctx, types.NamespacedName{Namespace: "matr-cluster-edge", Name: names.RoleGatewayTokenAgent}, &rb); err != nil {
		t.Fatal(err)
	}
	if rb.RoleRef.Name != names.RoleGatewayTokenAgent || len(rb.Subjects) != 1 ||
		rb.Subjects[0] != (rbacv1.Subject{Kind: "ServiceAccount", Namespace: names.PlatformNamespace, Name: names.ServiceAccountAPIServer}) {
		t.Fatalf("gateway token binding %+v", rb)
	}
	var lease coordinationv1.Lease
	if err := c.Get(ctx, types.NamespacedName{Namespace: "matr-cluster-edge", Name: "agent"}, &lease); err != nil {
		t.Fatal(err)
	}
	if *lease.Spec.HolderIdentity != got.Spec.ClusterID || lease.Spec.RenewTime != nil {
		t.Fatalf("lease %+v", lease.Spec)
	}
	var sa corev1.ServiceAccount
	if err := c.Get(ctx, types.NamespacedName{Namespace: "matr-cluster-edge", Name: "matr-agent"}, &sa); err != nil {
		t.Fatal(err)
	}
	if sa.AutomountServiceAccountToken == nil || *sa.AutomountServiceAccountToken {
		t.Fatal("the agent ServiceAccount must not automount tokens")
	}
	if got.Status.Phase != clusterv1alpha1.ClusterPhasePending || got.Status.ObservedGeneration != 2 {
		t.Fatalf("phase %s, observedGeneration %d", got.Status.Phase, got.Status.ObservedGeneration)
	}
	wantCondition(t, got, clusterv1alpha1.ClusterRegistered, metav1.ConditionFalse, ReasonNotIssued)
	wantCondition(t, got, clusterv1alpha1.ClusterAgentConnected, metav1.ConditionFalse, ReasonNeverConnected)
	wantCondition(t, got, clusterv1alpha1.ClusterImpersonationReady, metav1.ConditionUnknown, ReasonNotReported)
	wantCondition(t, got, clusterv1alpha1.ClusterReady, metav1.ConditionFalse, ReasonNotRegistered)

	// 注册控制器签出证书、agent 续约 Lease 并上报：Connected。
	var sec corev1.Secret
	if err := c.Get(ctx, types.NamespacedName{Namespace: "matr-cluster-edge", Name: clusterv1alpha1.AgentIdentitySecret}, &sec); err != nil {
		t.Fatal(err)
	}
	if string(sec.Data[IdentityRecordsKey]) != "[]" || sec.Type != IdentitySecretType {
		t.Fatalf("identity secret %+v", sec)
	}
	sec.Data[IdentityRecordsKey] = []byte(`[{"serial":"0a1b","notBefore":"2026-12-01T00:00:00Z","notAfter":"2026-12-31T00:00:00Z","publicKeyPEM":"x"}]`)
	if err := c.Update(ctx, &sec); err != nil {
		t.Fatal(err)
	}
	renew := metav1.NewMicroTime(testNow.Add(-20 * time.Second))
	lease.Spec.RenewTime = &renew
	if err := c.Update(ctx, &lease); err != nil {
		t.Fatal(err)
	}
	var report clusterv1alpha1.ClusterReport
	if err := c.Get(ctx, types.NamespacedName{Namespace: "matr-cluster-edge", Name: "report"}, &report); err != nil {
		t.Fatal(err)
	}
	probe := metav1.NewTime(testNow.Add(-time.Minute))
	report.Status = clusterv1alpha1.ClusterReportStatus{
		Profile: &clusterv1alpha1.ReportProfile{KubernetesVersion: "v1.37.1", Nodes: 3, ReadyNodes: 2},
		Agent:   &clusterv1alpha1.ReportAgent{Version: "v0.3.0", Contract: 1, PrivilegeProfile: clusterv1alpha1.PrivilegeProfileFull, JWKSVersion: 7},
		Capabilities: &clusterv1alpha1.ReportCapabilities{ConstrainedImpersonation: &clusterv1alpha1.ConstrainedImpersonationProbe{
			Result: clusterv1alpha1.ProbeAvailable}},
		Tunnel: &clusterv1alpha1.ReportTunnel{Connected: true, LastInboundProbeTime: &probe},
	}
	if err := c.Status().Update(ctx, &report); err != nil {
		t.Fatal(err)
	}
	reconcileName(t, r, "edge")
	got = getCluster(t, c, "edge")
	if got.Status.Phase != clusterv1alpha1.ClusterPhaseConnected {
		t.Fatalf("phase %s, conditions %+v", got.Status.Phase, got.Status.Conditions)
	}
	wantCondition(t, got, clusterv1alpha1.ClusterReady, metav1.ConditionTrue, ReasonConnected)
	wantCondition(t, got, clusterv1alpha1.ClusterTunnelReachable, metav1.ConditionTrue, ReasonProbeReceived)
	wantCondition(t, got, clusterv1alpha1.ClusterImpersonationReady, metav1.ConditionTrue, clusterv1alpha1.ImpersonationReasonConstrained)
	wantCondition(t, got, clusterv1alpha1.ClusterCertificateExpiring, metav1.ConditionFalse, ReasonCertificateValid)
	if got.Status.KubernetesVersion != "v1.37.1" || got.Status.NodeCount != 3 || got.Status.ReadyNodeCount != 2 {
		t.Fatalf("profile not copied: %+v", got.Status)
	}
	if a := got.Status.Agent; a == nil || a.Version != "v0.3.0" || a.CertificateSerial != "0a1b" || a.JWKSVersion != 7 ||
		a.LastHeartbeatTime == nil || !a.CertificateNotAfter.Time.Equal(time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("agent status %+v", got.Status.Agent)
	}

	// 有待批准的 Enrollment：Enrolling 优先于 Connected。
	enr := &clusterv1alpha1.Enrollment{ObjectMeta: metav1.ObjectMeta{Namespace: "matr-cluster-edge", Name: "recovery-1"},
		Spec: clusterv1alpha1.EnrollmentSpec{Type: clusterv1alpha1.EnrollmentRecovery}}
	if err := c.Create(ctx, enr); err != nil {
		t.Fatal(err)
	}
	enr.Status.Phase = clusterv1alpha1.EnrollmentPhaseAwaitingApproval
	if err := c.Status().Update(ctx, enr); err != nil {
		t.Fatal(err)
	}
	reconcileName(t, r, "edge")
	if p := getCluster(t, c, "edge").Status.Phase; p != clusterv1alpha1.ClusterPhaseEnrolling {
		t.Fatalf("phase %s, want Enrolling", p)
	}
	if ok, why := AcceptsEnrollment(got); !ok {
		t.Fatalf("AcceptsEnrollment = false: %s", why)
	}
}

// 只有缓存时间变了时不写 status：每 30 秒重排一次不应每次都写 etcd。
func TestStatusNotRewrittenForCoarseTimes(t *testing.T) {
	edge := &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "edge"}, Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeManaged}}
	c := newClient(t, edge)
	r, _ := newReconciler(c, nil)
	reconcileName(t, r, "edge")
	rv := getCluster(t, c, "edge").ResourceVersion
	r.Now = func() time.Time { return testNow.Add(StatusInterval) }
	reconcileName(t, r, "edge")
	if got := getCluster(t, c, "edge").ResourceVersion; got != rv {
		t.Fatalf("status rewritten without a change: resourceVersion %s -> %s", rv, got)
	}
}

// v0.3.0-alpha.1 建的命名空间只有名字标签：认领并补齐标签，集群 ID 照旧（c-<12 位十六进制>）。
func TestAlphaNamespaceIsAdopted(t *testing.T) {
	hub := &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "host"},
		Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeHub, ClusterID: "c-0123456789ab"}}
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "matr-cluster-host",
		Labels: map[string]string{clusterv1alpha1.LabelClusterName: "host", LabelManagedBy: ManagedByMatrSpace}}}
	c := newClient(t, hub, ns)
	r, _ := newReconciler(c, nil)
	reconcileName(t, r, "host")
	if got := getCluster(t, c, "host"); got.Spec.ClusterID != "c-0123456789ab" {
		t.Fatalf("the alpha cluster ID must be kept, got %s", got.Spec.ClusterID)
	}
	if err := c.Get(context.Background(), types.NamespacedName{Name: ns.Name}, ns); err != nil {
		t.Fatal(err)
	}
	if ns.Labels[clusterv1alpha1.LabelClusterID] != "c-0123456789ab" || ns.Labels[names.LabelScope] != "cluster" {
		t.Fatalf("adopted namespace labels %v", ns.Labels)
	}
	if n := scaffoldNames(t, c, ns.Name); len(n) != 6 {
		t.Fatalf("hub scaffolding after adoption = %v", n)
	}
}

func TestResidualNamespaceBlocksRegistration(t *testing.T) {
	for _, tc := range []struct {
		name   string
		labels map[string]string
		reason string
	}{
		{"another cluster's", map[string]string{clusterv1alpha1.LabelClusterID: "4b6f0a39-0000-4000-8000-000000000000"}, "belongs to cluster ID 4b6f0a39"},
		{"not created by MatrSpace", map[string]string{"team": "x"}, "not created by MatrSpace"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edge := &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "edge"}, Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeManaged}}
			ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "matr-cluster-edge", Labels: tc.labels}}
			c := newClient(t, edge, ns)
			r, rec := newReconciler(c, nil)
			reconcileName(t, r, "edge")
			got := getCluster(t, c, "edge")
			wantCondition(t, got, clusterv1alpha1.ClusterRegistered, metav1.ConditionFalse, ReasonResidualNamespace)
			if msg := meta.FindStatusCondition(got.Status.Conditions, clusterv1alpha1.ClusterRegistered).Message; !strings.Contains(msg, tc.reason) {
				t.Fatalf("message %q does not say %q", msg, tc.reason)
			}
			if n := scaffoldNames(t, c, ns.Name); len(n) != 0 {
				t.Fatalf("scaffolding must not be written into a residual namespace: %v", n)
			}
			if ok, _, _ := ScaffoldingReady(context.Background(), c, got); ok {
				t.Fatal("ScaffoldingReady must be false for a residual namespace")
			}
			wantEvent(t, rec, ReasonResidualNamespace)
			// 第二次调谐不再写同一个事件。
			reconcileName(t, r, "edge")
			noEvent(t, rec)
		})
	}
}

func TestClusterIDConflict(t *testing.T) {
	const id = "0c3c9d7e-5b7d-4c55-9d2b-5f0c7a7a1d11"
	a := &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "a", Finalizers: []string{clusterv1alpha1.ClusterFinalizer}},
		Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeManaged, ClusterID: id}}
	b := a.DeepCopy()
	b.Name = "b"
	c := newClient(t, a, b)
	r, rec := newReconciler(c, nil)
	for _, n := range []string{"a", "b"} {
		reconcileName(t, r, n)
		got := getCluster(t, c, n)
		wantCondition(t, got, clusterv1alpha1.ClusterIDConflict, metav1.ConditionTrue, ReasonDuplicateID)
		if ok, _ := AcceptsEnrollment(got); ok {
			t.Fatalf("%s: AcceptsEnrollment must be false under an ID conflict", n)
		}
		wantEvent(t, rec, ReasonDuplicateID)
	}
	var nsList corev1.NamespaceList
	if err := c.List(context.Background(), &nsList); err != nil || len(nsList.Items) != 0 {
		t.Fatalf("no namespace is created under an ID conflict: %v %v", nsList.Items, err)
	}
	if peers := r.sameIDPeers(context.Background(), a); len(peers) != 1 || peers[0].Name != "b" {
		t.Fatalf("sameIDPeers(a) = %v", peers)
	}

	// 去掉 b 之后 a 正常建脚手架。
	if err := c.Delete(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	reconcileName(t, r, "b") // 删除路径：命名空间不在，去掉终结器
	reconcileName(t, r, "a")
	wantCondition(t, getCluster(t, c, "a"), clusterv1alpha1.ClusterIDConflict, metav1.ConditionFalse, ReasonUniqueID)
	if n := scaffoldNames(t, c, "matr-cluster-a"); len(n) != 8 {
		t.Fatalf("scaffolding after the conflict is gone = %v", n)
	}
}

func TestDeletionOrphansAndCleansUp(t *testing.T) {
	ctx := context.Background()
	edge := &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "edge"},
		Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeManaged, DeletionPolicy: clusterv1alpha1.DeletionPolicyCleanup}}
	token := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: TokenNamespace, Name: "jt-abcdefghij",
		Labels: map[string]string{clusterv1alpha1.LabelClusterName: "edge"}}}
	other := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: TokenNamespace, Name: "jt-other00000",
		Labels: map[string]string{clusterv1alpha1.LabelClusterName: "other"}}}
	c := newClient(t, edge, token, other)
	r, _ := newReconciler(c, nil)
	reconcileName(t, r, "edge")
	bd := &deliveryv1alpha1.BundleDeployment{ObjectMeta: metav1.ObjectMeta{Namespace: "matr-cluster-edge", Name: "system.registration",
		Finalizers: []string{deliveryv1alpha1.AgentCleanupFinalizer, "example.com/keep"}}}
	if err := c.Create(ctx, bd); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, getCluster(t, c, "edge")); err != nil {
		t.Fatal(err)
	}

	res := reconcileName(t, r, "edge")
	if res.RequeueAfter != deletionPoll {
		t.Fatalf("waits for the namespace to go away, got %+v", res)
	}
	got := getCluster(t, c, "edge")
	if got.Status.Phase != clusterv1alpha1.ClusterPhaseDeleting {
		t.Fatalf("phase %s", got.Status.Phase)
	}
	ready := meta.FindStatusCondition(got.Status.Conditions, clusterv1alpha1.ClusterReady)
	if ready == nil || ready.Reason != ReasonDeleting || !strings.Contains(ready.Message, "runs as Orphan") {
		t.Fatalf("Ready condition %+v", ready)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(bd), bd); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(bd.Finalizers, []string{"example.com/keep"}) {
		t.Fatalf("only the agent finalizer is removed, got %v", bd.Finalizers)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(token), token); !apierrors.IsNotFound(err) {
		t.Fatalf("the cluster's join token must be deleted: %v", err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(other), other); err != nil {
		t.Fatalf("another cluster's token must stay: %v", err)
	}
	// 假客户端没有命名空间控制器：命名空间（无终结器）随删除立即消失。
	if err := c.Get(ctx, types.NamespacedName{Name: "matr-cluster-edge"}, &corev1.Namespace{}); !apierrors.IsNotFound(err) {
		t.Fatalf("the cluster namespace must be deleted: %v", err)
	}
	reconcileName(t, r, "edge")
	if err := c.Get(ctx, types.NamespacedName{Name: "edge"}, &clusterv1alpha1.Cluster{}); !apierrors.IsNotFound(err) {
		t.Fatalf("the Cluster must be gone once its namespace is: %v", err)
	}
}

// 删除时，同名的命名空间若属于别的集群（残留），不碰它。
func TestDeletionLeavesForeignNamespace(t *testing.T) {
	ctx := context.Background()
	now := metav1.NewTime(testNow)
	edge := &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "edge", DeletionTimestamp: &now, Finalizers: []string{clusterv1alpha1.ClusterFinalizer}},
		Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeManaged, ClusterID: "9d0e3b6c-0000-4000-8000-000000000001"}}
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "matr-cluster-edge",
		Labels: map[string]string{clusterv1alpha1.LabelClusterID: "9d0e3b6c-0000-4000-8000-000000000002"}}}
	c := newClient(t, edge, ns)
	r, _ := newReconciler(c, nil)
	reconcileName(t, r, "edge")
	if err := c.Get(ctx, types.NamespacedName{Name: ns.Name}, ns); err != nil {
		t.Fatalf("a foreign namespace must not be deleted: %v", err)
	}
	if err := c.Get(ctx, types.NamespacedName{Name: "edge"}, &clusterv1alpha1.Cluster{}); !apierrors.IsNotFound(err) {
		t.Fatalf("the Cluster must be released: %v", err)
	}
}

func TestHubRegistration(t *testing.T) {
	ctx := context.Background()
	c := newClient(t)
	h := &HubRegistration{Client: c, Name: "host"}
	if err := h.Start(ctx); err != nil {
		t.Fatal(err)
	}
	got := getCluster(t, c, "host")
	if got.Spec.Type != clusterv1alpha1.ClusterTypeHub || got.Spec.Impersonation.Mode != clusterv1alpha1.ImpersonationConstrained {
		t.Fatalf("unexpected spec %+v", got.Spec)
	}
	// 已有时不改。
	got.Spec.DisplayName = "renamed"
	if err := c.Update(ctx, got); err != nil {
		t.Fatal(err)
	}
	if err := h.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if got := getCluster(t, c, "host"); got.Spec.DisplayName != "renamed" {
		t.Fatal("registration overwrote an existing cluster")
	}
}

func TestHubEpochInitializer(t *testing.T) {
	ctx := context.Background()
	c := newClient(t)
	e := &HubEpochInitializer{Client: c, Reader: c, Rand: bytes.NewReader([]byte{0xde, 0xad, 0xbe, 0xef, 0x00, 0x01})}
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	var ep opsv1alpha1.HubEpoch
	if err := c.Get(ctx, types.NamespacedName{Name: opsv1alpha1.HubEpochName}, &ep); err != nil {
		t.Fatal(err)
	}
	if ep.Spec.Sequence != 1 || ep.Spec.ID != "deadbeef0001" {
		t.Fatalf("epoch %+v", ep.Spec)
	}
	// 已有的纪元从不改：恢复围栏写过的值要留着。
	ep.Spec.Sequence, ep.Spec.ID = 1765000000, "0123456789ab"
	if err := c.Update(ctx, &ep); err != nil {
		t.Fatal(err)
	}
	e.Rand = nil
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Name: opsv1alpha1.HubEpochName}, &ep); err != nil {
		t.Fatal(err)
	}
	if ep.Spec.Sequence != 1765000000 || ep.Spec.ID != "0123456789ab" {
		t.Fatalf("an existing epoch was changed: %+v", ep.Spec)
	}
	if !e.NeedLeaderElection() {
		t.Fatal("the epoch initializer must run on the leader only")
	}
}

func TestNamespaceToCluster(t *testing.T) {
	for _, tc := range []struct {
		obj  client.Object
		want string
	}{
		{&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "matr-cluster-edge"}}, "edge"},
		{&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "matr-cluster-"}}, ""},
		{&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "matr-ws-edge"}}, ""},
		{&clusterv1alpha1.ClusterReport{ObjectMeta: metav1.ObjectMeta{Namespace: "matr-cluster-a-b", Name: "report"}}, "a-b"},
		{&clusterv1alpha1.Enrollment{ObjectMeta: metav1.ObjectMeta{Namespace: "matr-hosts", Name: "host-initial-x"}}, ""},
	} {
		got := namespaceToCluster(context.Background(), tc.obj)
		switch {
		case tc.want == "" && len(got) != 0:
			t.Errorf("%T %s/%s: want no request, got %v", tc.obj, tc.obj.GetNamespace(), tc.obj.GetName(), got)
		case tc.want != "" && (len(got) != 1 || got[0].Name != tc.want):
			t.Errorf("%T %s/%s: want %s, got %v", tc.obj, tc.obj.GetNamespace(), tc.obj.GetName(), tc.want, got)
		}
	}
}

func TestAcceptsEnrollment(t *testing.T) {
	now := metav1.NewTime(testNow)
	base := clusterv1alpha1.Cluster{Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeManaged, ClusterID: "x"}}
	conflict := base.DeepCopy()
	conflict.Status.Conditions = []metav1.Condition{{Type: clusterv1alpha1.ClusterIDConflict, Status: metav1.ConditionTrue}}
	deleting := base.DeepCopy()
	deleting.DeletionTimestamp = &now
	hub := base.DeepCopy()
	hub.Spec.Type = clusterv1alpha1.ClusterTypeHub
	noID := base.DeepCopy()
	noID.Spec.ClusterID = ""
	for name, tc := range map[string]struct {
		c    *clusterv1alpha1.Cluster
		want bool
	}{
		"managed": {&base, true}, "conflict": {conflict, false}, "deleting": {deleting, false}, "hub": {hub, false}, "no ID": {noID, false},
	} {
		if got, why := AcceptsEnrollment(tc.c); got != tc.want || (!got && why == "") {
			t.Errorf("%s: AcceptsEnrollment = %v, %q", name, got, why)
		}
	}
}

func wantEvent(t *testing.T, rec *events.FakeRecorder, reason string) {
	t.Helper()
	select {
	case e := <-rec.Events:
		if !strings.Contains(e, "Warning "+reason) {
			t.Fatalf("event %q, want reason %s", e, reason)
		}
	default:
		t.Fatalf("no event, want %s", reason)
	}
}

func noEvent(t *testing.T, rec *events.FakeRecorder) {
	t.Helper()
	select {
	case e := <-rec.Events:
		t.Fatalf("unexpected event %q", e)
	default:
	}
}
