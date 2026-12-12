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
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/config"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
	"matrspace.com/matrspace/internal/controllers"
	"matrspace.com/matrspace/internal/rbac/names"
)

// TestClusterControllerOnEnvtest 在真实的 kube-apiserver 上跑集群控制器（多集群规格 MC-04 的 envtest）。Manager 以
// matr-controller-manager 的身份运行，只有它自己的 RBAC（+kubebuilder:rbac 生成的 ClusterRole 与 chart 的
// multicluster-rbac.yaml），准入策略全开：这同时证明“先建 RoleBinding matr:controller-manager、再建其余对象”的
// 顺序在最小权限下走得通（K-36），且控制器的每一次写都过得了准入。agent 与网关同样只用脚手架给的权限。
func TestClusterControllerOnEnvtest(t *testing.T) {
	h := startEnvtest(t)
	ctx := h.ctx

	mgr, err := ctrl.NewManager(impersonating(h.cfg, idCM), ctrl.Options{
		Scheme:                 h.scheme,
		Metrics:                metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress: "0",
		Controller:             config.Controller{SkipNameValidation: ptr.To(true)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := setupClusterReconciler(mgr, controllers.Options{}); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Add(&HubRegistration{Client: mgr.GetClient(), Name: "host"}); err != nil {
		t.Fatal(err)
	}
	mctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- mgr.Start(mctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("manager: %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Error("manager did not stop within 30s")
		}
	})

	t.Run("hub", func(t *testing.T) { envtestHub(t, h) })
	t.Run("managed", func(t *testing.T) { envtestManaged(t, h) })
	t.Run("residual namespace", func(t *testing.T) { envtestResidual(t, h) })
	t.Run("ID conflict", func(t *testing.T) { envtestConflict(t, h) })
	t.Run("deletion", func(t *testing.T) { envtestDeletion(t, h) })
}

// statusTimeout 盖过一次 StatusInterval：不经 watch 的输入（Lease、身份 Secret）靠定时重排才看得到。
const statusTimeout = StatusInterval + 20*time.Second

func (h *harness) cluster(name string) (*clusterv1alpha1.Cluster, error) {
	var c clusterv1alpha1.Cluster
	err := h.admin.Get(h.ctx, client.ObjectKey{Name: name}, &c)
	return &c, err
}

// waitCondition 等 Cluster name 的条件 typ 变成 status/reason。
func (h *harness) waitCondition(name, typ string, status metav1.ConditionStatus, reason string) *clusterv1alpha1.Cluster {
	h.t.Helper()
	var c *clusterv1alpha1.Cluster
	h.eventually(fmt.Sprintf("%s: %s=%s/%s", name, typ, status, reason), statusTimeout, func() error {
		var err error
		if c, err = h.cluster(name); err != nil {
			return err
		}
		cond := meta.FindStatusCondition(c.Status.Conditions, typ)
		if cond == nil || cond.Status != status || cond.Reason != reason {
			return fmt.Errorf("condition is %+v", cond)
		}
		return nil
	})
	return c
}

func (h *harness) waitPhase(name string, phase clusterv1alpha1.ClusterPhase) {
	h.t.Helper()
	h.eventually(fmt.Sprintf("%s: phase %s", name, phase), statusTimeout, func() error {
		c, err := h.cluster(name)
		if err != nil {
			return err
		}
		if c.Status.Phase != phase {
			return fmt.Errorf("phase is %q, conditions %+v", c.Status.Phase, c.Status.Conditions)
		}
		return nil
	})
}

// waitScaffolding 以 matr-controller-manager 自己的权限（不经缓存）等 ScaffoldingReady。
func (h *harness) waitScaffolding(name string) *clusterv1alpha1.Cluster {
	h.t.Helper()
	var c *clusterv1alpha1.Cluster
	h.eventually(name+": scaffolding", statusTimeout, func() error {
		var err error
		if c, err = h.cluster(name); err != nil {
			return err
		}
		ok, why, err := ScaffoldingReady(h.ctx, h.as(idCM), c)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New(why)
		}
		return nil
	})
	return c
}

func envtestHub(t *testing.T, h *harness) {
	c := h.waitScaffolding("host")
	if !isUUIDv4(c.Spec.ClusterID) {
		t.Fatalf("hub cluster ID %q", c.Spec.ClusterID)
	}
	// envtest 的 kube-apiserver 是 1.37：受限 impersonation 默认开启；没有节点，所以 Ready 为假。
	h.waitCondition("host", clusterv1alpha1.ClusterImpersonationReady, metav1.ConditionTrue, clusterv1alpha1.ImpersonationReasonConstrained)
	h.waitCondition("host", clusterv1alpha1.ClusterReady, metav1.ConditionFalse, "NoReadyNodes")
	want := []string{
		"v1.RoleBinding/" + ControllerManagerBinding, "v1.RoleBinding/" + names.RoleAgent, "v1.RoleBinding/" + names.RoleGatewayTokenAgent,
		"v1.ServiceAccount/matr-agent", "v1.Lease/agent", "v1alpha1.ClusterReport/report",
	}
	if got := scaffoldNames(t, h.admin, "matr-cluster-host"); !slices.Equal(got, want) {
		t.Fatalf("hub scaffolding = %v, want the K-15 subset %v", got, want)
	}

	var ep opsv1alpha1.HubEpoch
	h.eventually("hub epoch", 30*time.Second, func() error {
		return h.admin.Get(h.ctx, client.ObjectKey{Name: opsv1alpha1.HubEpochName}, &ep)
	})
	if ep.Spec.Sequence != 1 || !regexp.MustCompile(`^[0-9a-f]{12}$`).MatchString(ep.Spec.ID) {
		t.Fatalf("hub epoch %+v", ep.Spec)
	}
}

func envtestManaged(t *testing.T, h *harness) {
	ctx := h.ctx
	const ns = "matr-cluster-edge"
	if err := h.as(consoleAdmin.writer()).Create(ctx, managed("edge", "")); err != nil {
		t.Fatal(err)
	}
	c := h.waitScaffolding("edge")
	if !isUUIDv4(c.Spec.ClusterID) || !slices.Contains(c.Finalizers, clusterv1alpha1.ClusterFinalizer) {
		t.Fatalf("edge: ID %q, finalizers %v", c.Spec.ClusterID, c.Finalizers)
	}
	if got := scaffoldNames(t, h.admin, ns); len(got) != 8 {
		t.Fatalf("managed scaffolding = %v", got)
	}
	h.waitPhase("edge", clusterv1alpha1.ClusterPhasePending)
	h.waitCondition("edge", clusterv1alpha1.ClusterRegistered, metav1.ConditionFalse, ReasonNotIssued)

	// 网关只能为本集群的 matr-agent 取令牌（RoleBinding matr:gateway-token:agent，M1）。
	gw := kubernetes.NewForConfigOrDie(impersonating(h.cfg, idGateway))
	tr := &authenticationv1.TokenRequest{Spec: authenticationv1.TokenRequestSpec{ExpirationSeconds: ptr.To[int64](600)}}
	if _, err := gw.CoreV1().ServiceAccounts(ns).CreateToken(ctx, "matr-agent", tr, metav1.CreateOptions{}); err != nil {
		t.Fatalf("gateway token for matr-agent: %v", err)
	}
	if _, err := gw.CoreV1().ServiceAccounts(ns).CreateToken(ctx, "default", tr, metav1.CreateOptions{}); !apierrors.IsForbidden(err) {
		t.Fatalf("gateway token for another service account must be forbidden, got %v", err)
	}

	// 注册控制器签出证书（这里由管理员代写身份记录），agent 以自己的权限续约 Lease、写上报。
	var sec corev1.Secret
	if err := h.admin.Get(ctx, client.ObjectKey{Namespace: ns, Name: clusterv1alpha1.AgentIdentitySecret}, &sec); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	sec.Data[IdentityRecordsKey] = fmt.Appendf(nil, `[{"serial":"7f01","notBefore":%q,"notAfter":%q}]`,
		now.Add(-time.Hour).Format(time.RFC3339), now.Add(30*24*time.Hour).Format(time.RFC3339))
	if err := h.admin.Update(ctx, &sec); err != nil {
		t.Fatal(err)
	}
	agent := h.as(agentOf(ns))
	var lease coordinationv1.Lease
	if err := agent.Get(ctx, client.ObjectKey{Namespace: ns, Name: "agent"}, &lease); err != nil {
		t.Fatalf("agent reads its lease: %v", err)
	}
	renew := metav1.NewMicroTime(time.Now())
	lease.Spec.RenewTime = &renew
	if err := agent.Update(ctx, &lease); err != nil {
		t.Fatalf("agent renews its lease: %v", err)
	}
	lease.Spec.HolderIdentity = ptr.To("someone-else")
	if err := agent.Update(ctx, &lease, client.DryRunAll); !deniedBy(err, "matr-hub-agent-lease") {
		t.Fatalf("agent taking the lease for another ID must be denied, got %v", err)
	}
	if err := agent.Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "x"}}); !apierrors.IsForbidden(err) || deniedBy(err, "matr-cluster-namespace-guard") {
		t.Fatalf("the agent has no RBAC to create config maps, got %v", err)
	}
	var report clusterv1alpha1.ClusterReport
	if err := agent.Get(ctx, client.ObjectKey{Namespace: ns, Name: "report"}, &report); err != nil {
		t.Fatalf("agent reads its report: %v", err)
	}
	probe := metav1.NewTime(time.Now())
	report.Status = clusterv1alpha1.ClusterReportStatus{
		Profile: &clusterv1alpha1.ReportProfile{KubernetesVersion: "v1.37.1", Nodes: 3, ReadyNodes: 3},
		Agent:   &clusterv1alpha1.ReportAgent{Version: "v0.3.0", Contract: 1, PrivilegeProfile: clusterv1alpha1.PrivilegeProfileFull},
		Capabilities: &clusterv1alpha1.ReportCapabilities{ConstrainedImpersonation: &clusterv1alpha1.ConstrainedImpersonationProbe{
			Result: clusterv1alpha1.ProbeAvailable}},
		Tunnel: &clusterv1alpha1.ReportTunnel{Connected: true, LastInboundProbeTime: &probe},
	}
	if err := agent.Status().Update(ctx, &report); err != nil {
		t.Fatalf("agent writes its report: %v", err)
	}
	h.waitPhase("edge", clusterv1alpha1.ClusterPhaseConnected)
	c = h.waitCondition("edge", clusterv1alpha1.ClusterReady, metav1.ConditionTrue, ReasonConnected)
	for typ, reason := range map[string]string{
		clusterv1alpha1.ClusterImpersonationReady:       clusterv1alpha1.ImpersonationReasonConstrained,
		clusterv1alpha1.ClusterTunnelReachable:          ReasonProbeReceived,
		clusterv1alpha1.ClusterAgentConnected:           ReasonLeaseRenewed,
		clusterv1alpha1.ClusterPrivilegeProfileMismatch: ReasonMatch,
	} {
		if cond := meta.FindStatusCondition(c.Status.Conditions, typ); cond == nil || cond.Reason != reason {
			t.Fatalf("%s = %+v, want reason %s", typ, cond, reason)
		}
	}
	if c.Status.Agent == nil || c.Status.Agent.CertificateSerial != "7f01" || c.Status.KubernetesVersion != "v1.37.1" {
		t.Fatalf("status %+v", c.Status)
	}

	// 网关建 Enrollment（先补上配额的用量：envtest 没有 kube-controller-manager 的配额控制器）。
	fakeQuotaController(t, h, ns)
	if err := h.as(idGateway).Create(ctx, enrollment(ns, "recovery-1", "")); err != nil {
		t.Fatalf("gateway creates an enrollment: %v", err)
	}
	var enr clusterv1alpha1.Enrollment
	if err := h.admin.Get(ctx, client.ObjectKey{Namespace: ns, Name: "recovery-1"}, &enr); err != nil {
		t.Fatal(err)
	}
	enr.Status.Phase = clusterv1alpha1.EnrollmentPhaseAwaitingApproval
	if err := h.as(idCM).Status().Update(ctx, &enr); err != nil {
		t.Fatalf("controller writes enrollment status: %v", err)
	}
	h.waitPhase("edge", clusterv1alpha1.ClusterPhaseEnrolling)
	if err := h.admin.Get(ctx, client.ObjectKey{Namespace: ns, Name: "recovery-1"}, &enr); err != nil {
		t.Fatal(err)
	}
	enr.Spec.Decision = clusterv1alpha1.DecisionApproved
	if err := h.as(consoleAdmin.writer()).Update(ctx, &enr); err != nil {
		t.Fatalf("platform admin approves through the console: %v", err)
	}
	enr.Status.Phase = clusterv1alpha1.EnrollmentPhaseIssued
	if err := h.as(idCM).Status().Update(ctx, &enr); err != nil {
		t.Fatal(err)
	}
	h.waitPhase("edge", clusterv1alpha1.ClusterPhaseConnected)
}

// fakeQuotaController 代替 kube-controller-manager 的配额控制器写 ResourceQuota 的用量；没有用量时，配额管着的
// 几类对象一律建不出来。
func fakeQuotaController(t *testing.T, h *harness, ns string) {
	t.Helper()
	var q corev1.ResourceQuota
	if err := h.admin.Get(h.ctx, client.ObjectKey{Namespace: ns, Name: ResourceQuotaName}, &q); err != nil {
		t.Fatal(err)
	}
	q.Status.Hard = q.Spec.Hard.DeepCopy()
	q.Status.Used = corev1.ResourceList{}
	for k := range q.Spec.Hard {
		q.Status.Used[k] = resource.MustParse("0")
	}
	if err := h.admin.Status().Update(h.ctx, &q); err != nil {
		t.Fatal(err)
	}
}

func envtestResidual(t *testing.T, h *harness) {
	h.create(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "matr-cluster-resid",
		Labels: map[string]string{clusterv1alpha1.LabelClusterID: "1e5d0c8a-0000-4000-8000-000000000000"}}})
	if err := h.as(consoleAdmin.writer()).Create(h.ctx, managed("resid", "")); err != nil {
		t.Fatal(err)
	}
	c := h.waitCondition("resid", clusterv1alpha1.ClusterRegistered, metav1.ConditionFalse, ReasonResidualNamespace)
	if ok, _, err := ScaffoldingReady(h.ctx, h.as(idCM), c); ok || err != nil {
		t.Fatalf("ScaffoldingReady = %v, %v for a residual namespace", ok, err)
	}
	if got := scaffoldNames(t, h.admin, "matr-cluster-resid"); len(got) != 0 {
		t.Fatalf("nothing may be written into a residual namespace: %v", got)
	}
	h.eventually("warning event", 30*time.Second, func() error {
		var list eventsv1.EventList
		if err := h.admin.List(h.ctx, &list); err != nil {
			return err
		}
		for _, e := range list.Items {
			if e.Regarding.Name == "resid" && e.Reason == ReasonResidualNamespace && e.Type == corev1.EventTypeWarning {
				return nil
			}
		}
		return fmt.Errorf("no %s event among %d", ReasonResidualNamespace, len(list.Items))
	})
}

func envtestConflict(t *testing.T, h *harness) {
	const id = "2b9e6d4f-1a3c-4e5b-8d7f-9a0b1c2d3e4f"
	// 只有 system:masters 能建带 ID 的 Cluster（接管在 v0.6）：冲突只可能来自恢复或手工操作。
	h.create(managed("dup-a", id))
	h.create(managed("dup-b", id))
	// dup-a 可能在 dup-b 出现之前已经建好了命名空间；冲突之后两个都不再建或改脚手架，后来的 dup-b 一定没有命名空间。
	for _, n := range []string{"dup-a", "dup-b"} {
		h.waitCondition(n, clusterv1alpha1.ClusterIDConflict, metav1.ConditionTrue, ReasonDuplicateID)
		h.waitCondition(n, clusterv1alpha1.ClusterReady, metav1.ConditionFalse, ReasonDuplicateID)
	}
	if err := h.admin.Get(h.ctx, client.ObjectKey{Name: "matr-cluster-dup-b"}, &corev1.Namespace{}); !apierrors.IsNotFound(err) {
		t.Fatalf("dup-b: no namespace under an ID conflict, got %v", err)
	}
	if c, _ := h.cluster("dup-b"); !slices.Contains(c.Finalizers, clusterv1alpha1.ClusterFinalizer) {
		t.Fatal("dup-b still gets its finalizer, so its deletion is handled")
	}
	if err := h.admin.Delete(h.ctx, &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "dup-b"}}); err != nil {
		t.Fatal(err)
	}
	h.eventually("dup-b released", statusTimeout, func() error {
		if _, err := h.cluster("dup-b"); !apierrors.IsNotFound(err) {
			return errors.Join(errors.New("dup-b still exists"), err)
		}
		return nil
	})
	h.waitCondition("dup-a", clusterv1alpha1.ClusterIDConflict, metav1.ConditionFalse, ReasonUniqueID)
	h.waitScaffolding("dup-a")
}

func envtestDeletion(t *testing.T, h *harness) {
	ctx := h.ctx
	const ns = "matr-cluster-edge"
	tok := joinToken("jt-edgetoken01")
	tok.Labels[clusterv1alpha1.LabelClusterName] = "edge"
	if err := h.as(idGateway).Create(ctx, tok); err != nil {
		t.Fatalf("gateway creates a join token: %v", err)
	}
	h.create(bundleDeployment(ns, "system.registration", deliveryv1alpha1.AgentCleanupFinalizer))

	if err := h.as(consoleAdmin.writer()).Delete(ctx, &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "edge"}}); err != nil {
		t.Fatal(err)
	}
	c := h.waitCondition("edge", clusterv1alpha1.ClusterReady, metav1.ConditionFalse, ReasonDeleting)
	if c.Status.Phase != clusterv1alpha1.ClusterPhaseDeleting {
		t.Fatalf("phase %s", c.Status.Phase)
	}
	if msg := meta.FindStatusCondition(c.Status.Conditions, clusterv1alpha1.ClusterReady).Message; !strings.Contains(msg, "helm uninstall") {
		t.Fatalf("the Deleting message must tell how to remove the agent: %q", msg)
	}
	h.eventually("namespace being deleted, token gone, finalizer released", 30*time.Second, func() error {
		var nsObj corev1.Namespace
		if err := h.admin.Get(ctx, client.ObjectKey{Name: ns}, &nsObj); err != nil {
			return err
		}
		if nsObj.DeletionTimestamp == nil {
			return errors.New("namespace not being deleted yet")
		}
		if err := h.admin.Get(ctx, client.ObjectKeyFromObject(tok), &corev1.Secret{}); !apierrors.IsNotFound(err) {
			return errors.Join(errors.New("the join token is still there"), err)
		}
		var bd deliveryv1alpha1.BundleDeployment
		if err := h.admin.Get(ctx, client.ObjectKey{Namespace: ns, Name: "system.registration"}, &bd); err != nil {
			return err
		}
		if len(bd.Finalizers) != 0 {
			return fmt.Errorf("bundle deployment finalizers %v", bd.Finalizers)
		}
		return nil
	})
	if _, err := h.cluster("edge"); err != nil {
		t.Fatalf("the Cluster stays until its namespace is gone: %v", err)
	}

	// envtest 没有命名空间控制器：替它收尾，命名空间消失后控制器放行 Cluster。
	cs := kubernetes.NewForConfigOrDie(h.cfg)
	nsObj, err := cs.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	nsObj.Spec.Finalizers = nil
	if _, err := cs.CoreV1().Namespaces().Finalize(ctx, nsObj, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	h.eventually("Cluster released", statusTimeout, func() error {
		if _, err := h.cluster("edge"); !apierrors.IsNotFound(err) {
			return errors.Join(errors.New("edge still exists"), err)
		}
		return nil
	})
	if !strings.Contains(h.logs.String(), `"event": "ClusterDeleted"`) {
		t.Fatal("no ClusterDeleted log line")
	}
}
