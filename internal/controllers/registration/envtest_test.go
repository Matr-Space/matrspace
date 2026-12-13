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

package registration

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/envtestutil"
	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/rbac/names"
	"matrspace.com/matrspace/internal/registration/token"
	"matrspace.com/matrspace/internal/scheme"
)

// envtest：真实的 kube-apiserver（RBAC 开着）与内核 CRD。注册控制器的 Manager 以 matr-controller-manager 的身份运行，
// 只有它在生产里的权限：
//
//   - 集群级：config/rbac/controller-manager/role.yaml（由 +kubebuilder:rbac 标记生成）；
//   - 固定命名空间与集群命名空间里的 Role、ClusterRole matr:controller-manager:cluster-ns：照 chart 的
//     templates/multicluster-rbac.yaml（计划 P1.1 前半所有）逐行写在 controllerManagerRBAC 里。集群命名空间里的
//     RoleBinding matr:controller-manager 在生产里由集群控制器建，这里由测试建。
//
// 这样测试同时证明控制器在最小权限下能跑：令牌、中间 CA、身份 Secret 一律不经缓存按名字读；令牌 Secret 的 informer 只在
// matr-registration 里 list/watch。准入策略在 chart 的 admission-multicluster.yaml 里（P1.1 前半），由那边的 envtest 覆盖。

type envHarness struct {
	t      *testing.T
	ctx    context.Context
	cfg    *rest.Config
	scheme *runtime.Scheme
	admin  client.Client
	pki    *testPKI
}

var (
	envLogsOnce sync.Once
	envLogs     = &lockedBuffer{}
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func startEnv(t *testing.T) *envHarness {
	t.Helper()
	if testing.Short() {
		t.Skip("-short：跳过 envtest")
	}
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{envtestutil.KernelCRDDir(t)},
		ErrorIfCRDPathMissing: true,
		BinaryAssetsDirectory: envtestutil.Assets(t),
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
	envLogsOnce.Do(func() { logf.SetLogger(zap.New(zap.UseDevMode(true), zap.WriteTo(envLogs))) })
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("日志：\n%s", envLogs.String())
		}
	})
	s, err := scheme.New()
	if err != nil {
		t.Fatal(err)
	}
	admin, err := client.New(cfg, client.Options{Scheme: s})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	h := &envHarness{t: t, ctx: ctx, cfg: cfg, scheme: s, admin: admin, pki: newTestPKI(t, time.Now())}

	for _, ns := range []string{testPlatformNS, names.RegistrationNamespace, names.PKINamespace, names.PKIServerNamespace,
		names.GatewayCertsNamespace} {
		h.create(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}})
	}
	h.applyFile(filepath.Join(envtestutil.RootDir(t), "config", "rbac", "controller-manager", "role.yaml"))
	for _, o := range controllerManagerRBAC() {
		h.create(o)
	}
	// matrctl pki publish 写进 hub 的公开与私密材料。
	h.create(h.pki.rootConfigMap())
	for _, ca := range []*pki.CA{h.pki.agent, h.pki.host, h.pki.gateway} {
		h.create(caSecret(t, ca))
	}
	return h
}

// controllerManagerRBAC 是 chart 给 matr-controller-manager 的多集群权限（templates/multicluster-rbac.yaml）与集群级
// ClusterRole 的绑定。
func controllerManagerRBAC() []client.Object {
	cm := rbacv1.Subject{Kind: "ServiceAccount", Namespace: testPlatformNS, Name: names.ServiceAccountControllerManager}
	all := []string{"get", "list", "watch", "create", "update", "patch", "delete", "deletecollection"}
	objs := []client.Object{
		&rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "matr:controller-manager"},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "matr:controller-manager"},
			Subjects:   []rbacv1.Subject{cm},
		},
		&rbacv1.ClusterRole{
			ObjectMeta: metav1.ObjectMeta{Name: names.RoleControllerManagerClusterNS},
			Rules: []rbacv1.PolicyRule{
				{APIGroups: []string{""}, Resources: []string{"secrets", "configmaps", "serviceaccounts", "resourcequotas"}, Verbs: all},
				{APIGroups: []string{"rbac.authorization.k8s.io"}, Resources: []string{"rolebindings"}, Verbs: all},
				{APIGroups: []string{"coordination.k8s.io"}, Resources: []string{"leases"}, Verbs: all},
				{APIGroups: []string{"delivery.matrspace.com"}, Resources: []string{"bundledeployments"}, Verbs: all},
				{APIGroups: []string{"delivery.matrspace.com"}, Resources: []string{"bundledeployments/finalizers"}, Verbs: []string{"update"}},
				{APIGroups: []string{"cluster.matrspace.com"}, Resources: []string{"clusterreports", "enrollments"}, Verbs: all},
			},
		},
	}
	role := func(ns, name string, rules ...rbacv1.PolicyRule) {
		objs = append(objs,
			&rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}, Rules: rules},
			&rbacv1.RoleBinding{
				ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
				RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: name},
				Subjects:   []rbacv1.Subject{cm},
			})
	}
	read := []string{"get", "list", "watch"}
	role(names.PKINamespace, "matr:controller-manager:pki",
		rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: read, ResourceNames: []string{"matr-ca-agent", "matr-ca-gateway", "matr-ca-host"}},
		rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"configmaps"}, Verbs: read, ResourceNames: []string{pki.ConfigMapRootCA}})
	role(names.RegistrationNamespace, "matr:controller-manager:registration",
		rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: all})
	role(names.GatewayCertsNamespace, "matr:controller-manager:gateway-certs",
		rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"create"}},
		rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"get", "list", "watch", "update", "patch"}, ResourceNames: []string{pki.SecretGatewayTunnelTLS}})
	role(testPlatformNS, "matr:controller-manager:pki-public",
		rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"configmaps"}, Verbs: []string{"create"}},
		rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"configmaps"}, Verbs: []string{"get", "list", "watch", "update", "patch"}, ResourceNames: []string{pki.ConfigMapPKIPublic}})
	return objs
}

func (h *envHarness) create(obj client.Object) {
	h.t.Helper()
	if err := h.admin.Create(h.ctx, obj); err != nil {
		h.t.Fatalf("create %T %s: %v", obj, obj.GetName(), err)
	}
}

func (h *envHarness) applyFile(path string) {
	h.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		h.t.Fatal(err)
	}
	dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)
	for {
		u := &unstructured.Unstructured{}
		if err := dec.Decode(&u.Object); err != nil {
			if errors.Is(err, io.EOF) {
				return
			}
			h.t.Fatalf("%s: %v", path, err)
		}
		if len(u.Object) > 0 {
			if err := h.admin.Create(h.ctx, u); err != nil {
				h.t.Fatalf("%s: create %s: %v", path, u.GetName(), err)
			}
		}
	}
}

// addCluster 建一个纳管集群与它的命名空间、身份 Secret、RoleBinding matr:controller-manager（生产里这些由集群控制器建）。
func (h *envHarness) addCluster(name string, mut func(*clusterv1alpha1.Cluster)) *clusterv1alpha1.Cluster {
	h.t.Helper()
	c := testCluster(clusterv1alpha1.ApprovalAutomatic)
	c.Name, c.UID = name, ""
	c.Spec.ClusterID = fmt.Sprintf("4d1a3c2b-6f5e-4a7b-8c9d-%012x", time.Now().UnixNano()&0xffffffffffff)
	if mut != nil {
		mut(c)
	}
	h.create(c)
	ns := clusterv1alpha1.NamespaceName(name)
	h.create(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns,
		Labels: map[string]string{clusterv1alpha1.LabelClusterName: name, clusterv1alpha1.LabelClusterID: c.Spec.ClusterID}}})
	h.create(&rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "matr:controller-manager"},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: names.RoleControllerManagerClusterNS},
		Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Namespace: testPlatformNS, Name: names.ServiceAccountControllerManager}},
	})
	h.create(identitySecret(ns))
	return c
}

// startManager 以 matr-controller-manager 的身份起一个 Manager，注册注册控制器的四个部分。second 为真时只注册
// Enrollment 控制器（模拟选主切换间隙里的第二个副本）。
func (h *envHarness) startManager(second bool) {
	h.t.Helper()
	cfg := rest.CopyConfig(h.cfg)
	// 以 impersonation 扮成 matr-controller-manager：RBAC 看到的就是它的用户名与组。测试里构造 impersonation 不受
	// 产品代码的门禁（.golangci.yml 的 forbidigo，RFC 0001 §5.1 第 3 点）约束。
	cfg.Impersonate = rest.ImpersonationConfig{ //nolint:forbidigo // 测试以 impersonation 模拟 matr-controller-manager，见上
		UserName: "system:serviceaccount:" + testPlatformNS + ":" + names.ServiceAccountControllerManager,
		Groups:   []string{"system:serviceaccounts", "system:serviceaccounts:" + testPlatformNS, "system:authenticated"},
	}
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme:                 h.scheme,
		Metrics:                metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress: "0",
		Controller:             config.Controller{SkipNameValidation: ptr.To(true)},
	})
	if err != nil {
		h.t.Fatal(err)
	}
	o := DefaultOptions()
	o.PlatformNamespace = testPlatformNS
	o.MaxConcurrentReconciles = 8
	o.PublishInterval = 200 * time.Millisecond
	o.GatewayCertCheckInterval = 500 * time.Millisecond
	setup := Setup
	if second {
		setup = SetupEnrollmentReconciler
	}
	if err := setup(mgr, o); err != nil {
		h.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(h.ctx)
	done := make(chan error, 1)
	go func() { done <- mgr.Start(ctx) }()
	h.t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				h.t.Errorf("Manager 退出时返回错误：%v", err)
			}
		case <-time.After(30 * time.Second):
			h.t.Error("Manager 在 30 秒内没有退出")
		}
	})
}

func (h *envHarness) eventually(what string, timeout time.Duration, f func() error) {
	h.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		err := f()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("%s: %v", what, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (h *envHarness) enrollment(e *clusterv1alpha1.Enrollment) *clusterv1alpha1.Enrollment {
	h.t.Helper()
	var got clusterv1alpha1.Enrollment
	if err := h.admin.Get(h.ctx, client.ObjectKeyFromObject(e), &got); err != nil {
		h.t.Fatal(err)
	}
	return &got
}

func (h *envHarness) waitPhase(e *clusterv1alpha1.Enrollment, phase clusterv1alpha1.EnrollmentPhase) *clusterv1alpha1.Enrollment {
	h.t.Helper()
	var got *clusterv1alpha1.Enrollment
	h.eventually("enrollment "+e.Name+" reaches "+string(phase), time.Minute, func() error {
		got = h.enrollment(e)
		if got.Status.Phase != phase {
			return fmt.Errorf("phase %s/%s (%s)", got.Status.Phase, got.Status.Reason, got.Status.Message)
		}
		return nil
	})
	return got
}

// deleteAndWait 删除 e 并等它从 hub 上消失（Enrollment 没有 finalizer）。
func (h *envHarness) deleteAndWait(e *clusterv1alpha1.Enrollment) {
	h.t.Helper()
	if err := h.admin.Delete(h.ctx, e.DeepCopy()); err != nil {
		h.t.Fatal(err)
	}
	h.eventually("enrollment "+e.Name+" deleted", 30*time.Second, func() error {
		var got clusterv1alpha1.Enrollment
		if err := h.admin.Get(h.ctx, client.ObjectKeyFromObject(e), &got); !apierrors.IsNotFound(err) {
			return fmt.Errorf("still exists (%w)", err)
		}
		return nil
	})
}

func (h *envHarness) tokenSecret(tok token.Token) (*corev1.Secret, error) {
	var s corev1.Secret
	err := h.admin.Get(h.ctx, client.ObjectKey{Namespace: names.RegistrationNamespace, Name: tok.SecretName()}, &s)
	return &s, err
}

func TestRegistrationEnvtest(t *testing.T) {
	h := startEnv(t)
	h.startManager(false)

	// 计划检查点 1：同一枚令牌上并发 100 个不同请求 ID 的 Enrollment，恰好一个 Issued（RFC 0002 §16）。再起第二个
	// 副本同时处理（选主切换的间隙），消费的原子性只靠令牌 Secret 的 resourceVersion，与副本数、工作协程数无关。
	t.Run("100 concurrent enrollments on one token", func(t *testing.T) {
		h.t = t
		h.startManager(true)
		c := h.addCluster("burst", nil)
		var cur clusterv1alpha1.Cluster
		if err := h.admin.Get(h.ctx, client.ObjectKeyFromObject(c), &cur); err != nil {
			t.Fatal(err)
		}
		tok, ts := issueToken(t, token.KindJoin, &cur, time.Now(), token.DefaultTTL)
		h.create(ts)
		const n = 100
		enrollments := make([]*clusterv1alpha1.Enrollment, n)
		for i := range n {
			e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(i+1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
			e.Spec.Subject.ClusterID = cur.Spec.ClusterID
			enrollments[i] = e
		}
		var wg sync.WaitGroup
		errs := make(chan error, n)
		for _, e := range enrollments {
			wg.Go(func() { errs <- h.admin.Create(h.ctx, e) })
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		var issued []*clusterv1alpha1.Enrollment
		h.eventually("all 100 enrollments complete", 2*time.Minute, func() error {
			issued = issued[:0]
			pending := 0
			for _, e := range enrollments {
				got := h.enrollment(e)
				switch got.Status.Phase {
				case clusterv1alpha1.EnrollmentPhaseIssued:
					issued = append(issued, got)
				case clusterv1alpha1.EnrollmentPhaseDenied:
					if got.Status.Reason != clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed {
						return fmt.Errorf("enrollment %s denied with %s: %s", got.Name, got.Status.Reason, got.Status.Message)
					}
				default:
					pending++
				}
			}
			if pending > 0 {
				return fmt.Errorf("%d enrollments still pending", pending)
			}
			return nil
		})
		if len(issued) != 1 {
			t.Fatalf("%d enrollments were issued, want exactly 1", len(issued))
		}
		winner := issued[0]
		s, err := h.tokenSecret(tok)
		if err != nil {
			t.Fatal(err)
		}
		if token.ConsumedBy(s) != winner.Spec.RequestID || token.ConsumedByKey(s) != requestKeyFingerprint(winner) {
			t.Fatalf("token consumed by %q (key %s), the issued enrollment has request ID %q (key %s)",
				token.ConsumedBy(s), token.ConsumedByKey(s), winner.Spec.RequestID, requestKeyFingerprint(winner))
		}
		// 两个副本可能都签过一张，身份记录最终与 agent 拿到的（status 里的）那张一致，且只有一条。
		h.eventually("identity record matches the issued certificate", 30*time.Second, func() error {
			id, err := loadIdentity(h.ctx, h.admin, clusterv1alpha1.NamespaceName(c.Name))
			if err != nil {
				return err
			}
			if len(id.records) != 1 || id.records[0].Serial != winner.Status.SerialNumber {
				return fmt.Errorf("records %+v, issued serial %s", id.records, winner.Status.SerialNumber)
			}
			return nil
		})
	})

	// 计划检查点 1：Manual 停在 AwaitingApproval，管理员批准后才签发。
	t.Run("manual approval stays awaiting", func(t *testing.T) {
		h.t = t
		c := h.addCluster("manual", func(c *clusterv1alpha1.Cluster) {
			c.Spec.Registration.Approval = clusterv1alpha1.ApprovalManual
		})
		var cur clusterv1alpha1.Cluster
		_ = h.admin.Get(h.ctx, client.ObjectKeyFromObject(c), &cur)
		tok, ts := issueToken(t, token.KindJoin, &cur, time.Now(), token.DefaultTTL)
		h.create(ts)
		key := newKey(t)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
		e.Spec.Subject.ClusterID = cur.Spec.ClusterID
		h.create(e)
		got := h.waitPhase(e, clusterv1alpha1.EnrollmentPhaseAwaitingApproval)
		if got.Status.Reason != ReasonManualApproval {
			t.Fatalf("reason %s", got.Status.Reason)
		}
		time.Sleep(2 * time.Second)
		got = h.enrollment(e)
		if got.Status.Phase != clusterv1alpha1.EnrollmentPhaseAwaitingApproval || got.Spec.Decision != clusterv1alpha1.DecisionPending || got.Status.Certificate != "" {
			t.Fatalf("a Manual enrollment moved on without approval: %+v, decision %s", got.Status, got.Spec.Decision)
		}
		got.Spec.Decision = clusterv1alpha1.DecisionApproved
		if err := h.admin.Update(h.ctx, got); err != nil {
			t.Fatal(err)
		}
		if issued := h.waitPhase(e, clusterv1alpha1.EnrollmentPhaseIssued); issued.Status.Certificate == "" {
			t.Fatal("issued without a certificate")
		}
	})

	// 计划检查点 1：受限档被拒，令牌不被消费。
	t.Run("restricted profile denied", func(t *testing.T) {
		h.t = t
		c := h.addCluster("restricted", func(c *clusterv1alpha1.Cluster) {
			c.Spec.Agent.PrivilegeProfile = clusterv1alpha1.PrivilegeProfileRestricted
			c.Spec.Agent.UpgradePolicy = clusterv1alpha1.UpgradePolicyManual
		})
		var cur clusterv1alpha1.Cluster
		_ = h.admin.Get(h.ctx, client.ObjectKeyFromObject(c), &cur)
		tok, ts := issueToken(t, token.KindJoin, &cur, time.Now(), token.DefaultTTL)
		h.create(ts)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileRestricted)
		e.Spec.Subject.ClusterID = cur.Spec.ClusterID
		h.create(e)
		got := h.waitPhase(e, clusterv1alpha1.EnrollmentPhaseDenied)
		if got.Status.Reason != clusterv1alpha1.EnrollmentReasonRestrictedProfileNotAvailable {
			t.Fatalf("reason %s", got.Status.Reason)
		}
		if s, err := h.tokenSecret(tok); err != nil || token.ConsumedBy(s) != "" {
			t.Fatalf("token after a Restricted denial: consumed %q, %v", token.ConsumedBy(s), err)
		}
	})

	// 令牌的消费绑定到（请求 ID, 公钥）：消费它的 Enrollment 被回收之后（这里由测试删除，生产里完结 1 小时后由控制器
	// 删除），网关按同一个确定的名字为同一请求 ID、另一把钥匙重建的 Enrollment 被拒；同一把钥匙的重试照常签发。
	t.Run("consumed token replayed with another key", func(t *testing.T) {
		h.t = t
		c := h.addCluster("replayed", nil)
		var cur clusterv1alpha1.Cluster
		_ = h.admin.Get(h.ctx, client.ObjectKeyFromObject(c), &cur)
		tok, ts := issueToken(t, token.KindJoin, &cur, time.Now(), token.DefaultTTL)
		h.create(ts)
		key := newKey(t)
		submit := func(k *ecdsa.PrivateKey) *clusterv1alpha1.Enrollment {
			e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), k, clusterv1alpha1.PrivilegeProfileFull)
			e.Spec.Subject.ClusterID = cur.Spec.ClusterID
			h.create(e)
			return e
		}
		first := submit(key)
		h.waitPhase(first, clusterv1alpha1.EnrollmentPhaseIssued)
		h.deleteAndWait(first)

		replay := submit(newKey(t))
		if got := h.waitPhase(replay, clusterv1alpha1.EnrollmentPhaseDenied); got.Status.Reason != clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed {
			t.Fatalf("replay denied with %s: %s", got.Status.Reason, got.Status.Message)
		}
		h.deleteAndWait(replay)

		retry := submit(key)
		if got := h.waitPhase(retry, clusterv1alpha1.EnrollmentPhaseIssued); got.Status.Certificate == "" {
			t.Fatal("issued without a certificate")
		}
	})

	// “吊销并要求重新入网”：令牌控制器经 Cluster 的 watch（spec 变化）及时删掉吊销之前签出的未用令牌，不等它到期；
	// 之后签出的令牌留着。
	t.Run("revocation deletes earlier tokens", func(t *testing.T) {
		h.t = t
		c := h.addCluster("revoked", nil)
		var cur clusterv1alpha1.Cluster
		_ = h.admin.Get(h.ctx, client.ObjectKeyFromObject(c), &cur)
		early, ts := issueToken(t, token.KindRecovery, &cur, time.Now().Add(-time.Minute), token.DefaultTTL)
		h.create(ts)
		time.Sleep(500 * time.Millisecond) // 令牌控制器先处理一遍（未到期，留着）
		if _, err := h.tokenSecret(early); err != nil {
			t.Fatalf("token before the revocation: %v", err)
		}
		cur.Spec.Agent.CertificatesNotBefore = &metav1.Time{Time: time.Now()}
		if err := h.admin.Update(h.ctx, &cur); err != nil {
			t.Fatal(err)
		}
		h.eventually("token issued before the revocation deleted", 30*time.Second, func() error {
			if _, err := h.tokenSecret(early); !apierrors.IsNotFound(err) {
				return fmt.Errorf("token still exists (%w)", err)
			}
			return nil
		})
		later, ts2 := issueToken(t, token.KindRecovery, &cur, time.Now().Add(time.Second), token.DefaultTTL)
		h.create(ts2)
		time.Sleep(500 * time.Millisecond)
		if _, err := h.tokenSecret(later); err != nil {
			t.Fatalf("token issued after the revocation: %v", err)
		}
	})

	// 失败满 5 次令牌被删（RFC 0002 §4.2 第 7 步）。
	t.Run("five mismatches invalidate the token", func(t *testing.T) {
		h.t = t
		c := h.addCluster("guessed", nil)
		var cur clusterv1alpha1.Cluster
		_ = h.admin.Get(h.ctx, client.ObjectKeyFromObject(c), &cur)
		tok, ts := issueToken(t, token.KindJoin, &cur, time.Now(), token.DefaultTTL)
		h.create(ts)
		for i := range token.MaxFailures {
			e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(i+1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
			e.Spec.Subject.ClusterID = cur.Spec.ClusterID
			e.Spec.TokenSecretHash = token.HashSecret(fmt.Sprintf("guess-%d", i))
			h.create(e)
			if got := h.waitPhase(e, clusterv1alpha1.EnrollmentPhaseDenied); got.Status.Reason != clusterv1alpha1.EnrollmentReasonTokenMismatch {
				t.Fatalf("reason %s", got.Status.Reason)
			}
		}
		h.eventually("token deleted", 30*time.Second, func() error {
			if _, err := h.tokenSecret(tok); !apierrors.IsNotFound(err) {
				return fmt.Errorf("token still exists (%w)", err)
			}
			return nil
		})
	})

	// 令牌控制器经只看 matr-registration 的 informer 工作：新令牌签出后旧的未消费令牌被删。
	t.Run("newer token supersedes the older", func(t *testing.T) {
		h.t = t
		c := h.addCluster("reissued", nil)
		var cur clusterv1alpha1.Cluster
		_ = h.admin.Get(h.ctx, client.ObjectKeyFromObject(c), &cur)
		old, s1 := issueToken(t, token.KindJoin, &cur, time.Now().Add(-time.Minute), token.DefaultTTL)
		h.create(s1)
		fresh, s2 := issueToken(t, token.KindJoin, &cur, time.Now(), token.DefaultTTL)
		h.create(s2)
		h.eventually("older token deleted", 30*time.Second, func() error {
			if _, err := h.tokenSecret(old); !apierrors.IsNotFound(err) {
				return fmt.Errorf("older token still exists (%w)", err)
			}
			return nil
		})
		if _, err := h.tokenSecret(fresh); err != nil {
			t.Fatalf("newer token: %v", err)
		}
	})

	// 计划检查点 1：matr-pki-public 的版本单调——内容不变不升，中间 CA 变了升，被删后重新发布的版本仍更高。
	t.Run("matr-pki-public version is monotonic", func(t *testing.T) {
		h.t = t
		read := func() (int64, error) {
			var cm corev1.ConfigMap
			if err := h.admin.Get(h.ctx, client.ObjectKey{Namespace: testPlatformNS, Name: pki.ConfigMapPKIPublic}, &cm); err != nil {
				return 0, err
			}
			b, err := pki.ParseTrustBundle([]byte(cm.Data[pki.KeyTrustBundle]))
			if err != nil {
				return 0, err
			}
			if cm.Data[pki.KeyAgentIntermediates] == "" || cm.Data[pki.KeyRootPEM] == "" {
				return 0, errors.New("matr-pki-public lacks the agent intermediates or the root")
			}
			return b.Version, nil
		}
		var v1 int64
		h.eventually("matr-pki-public published", 30*time.Second, func() (err error) { v1, err = read(); return err })
		time.Sleep(time.Second) // 五个轮询周期
		if v, err := read(); err != nil || v != v1 {
			t.Fatalf("version changed without a content change: %d → %d (%v)", v1, v, err)
		}

		newGW, err := pki.IssueIntermediate(h.pki.root, pki.KindGateway, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		gw := caSecret(t, h.pki.gateway)
		if err := h.admin.Get(h.ctx, client.ObjectKeyFromObject(gw), gw); err != nil {
			t.Fatal(err)
		}
		gw.Data = caSecret(t, newGW).Data
		if err := h.admin.Update(h.ctx, gw); err != nil {
			t.Fatal(err)
		}
		var v2 int64
		h.eventually("version raised after the gateway CA changed", 30*time.Second, func() (err error) {
			if v2, err = read(); err == nil && v2 <= v1 {
				err = fmt.Errorf("version %d, want > %d", v2, v1)
			}
			return err
		})

		cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: testPlatformNS, Name: pki.ConfigMapPKIPublic}}
		if err := h.admin.Delete(h.ctx, cm); err != nil {
			t.Fatal(err)
		}
		h.eventually("republished with a higher version", 30*time.Second, func() error {
			v3, err := read()
			if err == nil && v3 <= v2 {
				err = fmt.Errorf("version %d, want > %d", v3, v2)
			}
			return err
		})
		h.pki.gateway = newGW
	})

	// 网关的隧道客户端证书：签发，过半之后换新（剩一半时换，RFC 0002 §4.3）。
	t.Run("gateway tunnel certificate", func(t *testing.T) {
		h.t = t
		key := client.ObjectKey{Namespace: pki.NamespaceGatewayCerts, Name: pki.SecretGatewayTunnelTLS}
		var first *corev1.Secret
		h.eventually("tunnel certificate issued", 30*time.Second, func() error {
			var s corev1.Secret
			if err := h.admin.Get(h.ctx, key, &s); err != nil {
				return err
			}
			if st := assessTunnelCert(&s, h.pki.gateway, time.Now()); !st.usable {
				return errors.New(st.problem)
			}
			first = &s
			return nil
		})
		// 换成一张已过半的证书（20 天前签的），等它被换掉。
		old, err := pki.IssueLeaf(h.pki.gateway, pki.GatewayTunnelTemplate(), time.Now().Add(-20*24*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		data, _ := pki.LeafSecretData(old, h.pki.root.Cert)
		first.Data = data
		if err := h.admin.Update(h.ctx, first); err != nil {
			t.Fatal(err)
		}
		h.eventually("tunnel certificate renewed past half its lifetime", 30*time.Second, func() error {
			var s corev1.Secret
			if err := h.admin.Get(h.ctx, key, &s); err != nil {
				return err
			}
			st := assessTunnelCert(&s, h.pki.gateway, time.Now())
			if !st.usable || !time.Now().Before(st.renewAt) {
				return fmt.Errorf("not renewed yet (%s)", st.problem)
			}
			return nil
		})
	})
}
