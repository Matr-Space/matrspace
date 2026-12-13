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
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/apimachinery/pkg/watch"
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
	clustercontroller "matrspace.com/matrspace/internal/controllers/cluster"
	"matrspace.com/matrspace/internal/envtestutil"
	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/rbac/names"
	"matrspace.com/matrspace/internal/registration/token"
	"matrspace.com/matrspace/internal/scheme"
)

// envtest：真实的 kube-apiserver（RBAC 与 ValidatingAdmissionPolicy 都开着）与内核 CRD。权限与准入策略取自 chart 的
// 渲染结果，不在测试里另抄一份：
//
//   - 集群级：config/rbac/controller-manager/role.yaml（由 +kubebuilder:rbac 标记生成）与它的绑定；
//   - 固定命名空间与集群命名空间里的 Role、ClusterRole matr:controller-manager:cluster-ns、网关的权限，以及多集群的
//     准入策略（matr-enrollment-writes、matr-registration-secrets、matr-cluster-namespace-guard 等）：chart 的
//     templates/multicluster-rbac.yaml 与 admission-multicluster.yaml 的渲染结果
//     internal/controllers/cluster/testdata/multicluster.yaml（那边的 TestChartTestdataUpToDate 核对它与 chart 一致）。
//     集群命名空间里的 RoleBinding matr:controller-manager 与身份 Secret 在生产里由集群控制器建，这里由测试建。
//
// 注册控制器的 Manager 以 matr-controller-manager 的身份运行，网关的写（令牌 Secret、Enrollment）以 matr-apiserver
// 的身份发，平台管理员的批准与拒绝经控制台的会话身份发：测试因此同时证明控制器在最小权限下能跑（令牌、中间 CA、
// 身份 Secret 一律不经缓存按名字读；令牌 Secret 的 informer 只在 matr-registration 里 list/watch），它与网关的每一次
// 写都过得了准入策略。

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
	root := envtestutil.RootDir(t)
	h.applyFile(filepath.Join(root, "config", "rbac", "controller-manager", "role.yaml"))
	h.create(&rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "matr:controller-manager"},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "matr:controller-manager"},
		Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Namespace: testPlatformNS, Name: names.ServiceAccountControllerManager}},
	})
	h.applyFile(filepath.Join(root, chartRender))
	// 平台管理员与探测用的身份在生产里经 hub 的 RBAC 编译器拿到写权限；这里给一个测试组，准入策略之前先过 RBAC。
	h.create(&rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: testWriters}, Rules: []rbacv1.PolicyRule{{
		APIGroups: []string{"*"}, Resources: []string{"*"},
		Verbs: []string{"get", "list", "watch", "create", "update", "patch", "delete", "deletecollection"},
	}}})
	h.create(&rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: testWriters},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: testWriters},
		Subjects:   []rbacv1.Subject{{Kind: "Group", APIGroup: rbacv1.GroupName, Name: testWriters}},
	})
	// matrctl pki publish 写进 hub 的公开与私密材料。
	h.create(h.pki.rootConfigMap())
	for _, ca := range []*pki.CA{h.pki.agent, h.pki.host, h.pki.gateway} {
		h.create(caSecret(t, ca))
	}
	h.waitForPolicies()
	return h
}

// chartRender 是 chart 里多集群两个模板的渲染结果（相对仓库根目录），由集群控制器的测试维护：改了模板之后照那边
// chart_test.go 的说明重新渲染，这里跟着用新的。
const chartRender = "internal/controllers/cluster/testdata/multicluster.yaml"

// testWriters 是测试里给平台管理员与探测身份加的组（见 startEnv）。
const testWriters = "test:writers"

// requester 是一个请求身份（经 impersonation 发请求，RBAC 与准入策略看到的就是它的用户名、组与附加信息）。
type requester struct {
	user   string
	groups []string
	extra  map[string][]string
}

func serviceAccountRequester(ns, name string) requester {
	return requester{user: "system:serviceaccount:" + ns + ":" + name,
		groups: []string{"system:serviceaccounts", "system:serviceaccounts:" + ns, "system:authenticated"}}
}

var (
	// asControllerManager 是 matr-controller-manager（注册控制器的 Manager 用它）。
	asControllerManager = serviceAccountRequester(testPlatformNS, names.ServiceAccountControllerManager)
	// asGateway 是网关 matr-apiserver：建令牌 Secret 与 Enrollment（多集群规格 MC-06）。
	asGateway = serviceAccountRequester(testPlatformNS, names.ServiceAccountAPIServer)
	// asConsoleAdmin 是经控制台、带会话凭据的平台管理员：只有它（与控制器）能写 Enrollment 的 spec.decision。
	asConsoleAdmin = requester{user: "matr:proxy",
		groups: []string{names.Authenticated, names.GlobalGroup("platform-admin"), testWriters, "system:authenticated"},
		extra: map[string][]string{"matrspace.com/channel": {"console"}, "matrspace.com/credential": {"session"},
			"matrspace.com/path": {"hub"}}}
	// asWriter 是有 RBAC 写权限、却不是平台组件的用户：准入策略应当拒绝它。
	asWriter = requester{user: "alice", groups: []string{testWriters, "system:authenticated"}}
)

// impersonating 返回以 id 身份发请求的 rest 配置。测试里构造 impersonation 不受产品代码的门禁（.golangci.yml 的
// forbidigo，RFC 0001 §5.1 第 3 点）约束。
func impersonating(cfg *rest.Config, id requester) *rest.Config {
	c := rest.CopyConfig(cfg)
	c.Impersonate = rest.ImpersonationConfig{UserName: id.user, Groups: id.groups, Extra: id.extra} //nolint:forbidigo // 测试以 impersonation 模拟各身份，见上
	return c
}

// as 返回以 id 身份发请求的客户端。
func (h *envHarness) as(id requester) client.Client {
	h.t.Helper()
	c, err := client.New(impersonating(h.cfg, id), client.Options{Scheme: h.scheme})
	if err != nil {
		h.t.Fatal(err)
	}
	return c
}

// createAs 以 id 身份建对象。
func (h *envHarness) createAs(id requester, obj client.Object) {
	h.t.Helper()
	if err := h.as(id).Create(h.ctx, obj); err != nil {
		h.t.Fatalf("create %T %s as %s: %v", obj, obj.GetName(), id.user, err)
	}
}

// deniedBy 报告 err 是不是准入策略 policy 的拒绝。
func deniedBy(err error, policy string) bool {
	return err != nil && strings.Contains(err.Error(), "ValidatingAdmissionPolicy '"+policy+"'")
}

// waitForPolicies 等注册控制器与网关的写会碰到的几条准入策略生效（apiserver 经 informer 装载策略，创建之后要过一会儿
// 才拦得住）：每条用一个预期被它拒绝的试运行请求探测，没有副作用。不等的话，控制器早期的写可能在策略生效之前溜过去，
// 测试就证明不了它们过得了准入。
func (h *envHarness) waitForPolicies() {
	h.t.Helper()
	probeNS := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: clusterv1alpha1.NamespaceName("probe"),
		Labels: map[string]string{clusterv1alpha1.LabelClusterName: "probe", clusterv1alpha1.LabelClusterID: "probe"}}}
	plainNS := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "probe-plain"}}
	h.create(probeNS)
	h.create(plainNS)
	probe := func(ns string) *clusterv1alpha1.Enrollment {
		return &clusterv1alpha1.Enrollment{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "probe"},
			Spec: clusterv1alpha1.EnrollmentSpec{Type: clusterv1alpha1.EnrollmentRecoveryWindow,
				Subject:   clusterv1alpha1.EnrollmentSubject{Kind: clusterv1alpha1.SubjectAgent, ClusterID: "probe"},
				ExpiresAt: &metav1.Time{Time: time.Now().Add(time.Hour)}}}
	}
	w := h.as(asWriter)
	dry := client.DryRunAll
	for policy, try := range map[string]func() error{
		"matr-enrollment-writes":    func() error { return w.Create(h.ctx, probe(probeNS.Name), dry) },
		"matr-enrollment-placement": func() error { return w.Create(h.ctx, probe(plainNS.Name), dry) },
		"matr-registration-secrets": func() error {
			return w.Create(h.ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: names.RegistrationNamespace, Name: "probe"}}, dry)
		},
		"matr-cluster-namespace-guard": func() error {
			return w.Create(h.ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: probeNS.Name, Name: "probe"}}, dry)
		},
	} {
		h.eventually("wait for policy "+policy, time.Minute, func() error {
			if err := try(); !deniedBy(err, policy) {
				return fmt.Errorf("probe not denied by %s yet: %w", policy, err)
			}
			return nil
		})
	}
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
	h.startManagerWith(second, nil)
}

// startManagerWith 同 startManager，起之前先用 mut 改配置。Manager 在当前（子）测试结束时停下。
func (h *envHarness) startManagerWith(second bool, mut func(*Options)) {
	h.t.Helper()
	t := h.t
	// 以 impersonation 扮成 matr-controller-manager：RBAC 与准入策略看到的就是它的用户名与组。
	mgr, err := ctrl.NewManager(impersonating(h.cfg, asControllerManager), ctrl.Options{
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
	if mut != nil {
		mut(&o)
	}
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
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Manager 退出时返回错误：%v", err)
			}
		case <-time.After(30 * time.Second):
			t.Error("Manager 在 30 秒内没有退出")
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

// runQuotaController 代替 kube-controller-manager 的配额控制器写 ns 里配额的用量：envtest 没有它，配额准入在
// status.hard 为空时把配额管着的对象一律拒掉，删除对象也不会自己扣回用量。先同步写一次，之后每 200 毫秒按命名空间里
// 实有的 Enrollment 数改写，直到当前（子）测试结束。
func (h *envHarness) runQuotaController(ns string) {
	h.t.Helper()
	write := func() error {
		var q corev1.ResourceQuota
		if err := h.admin.Get(h.ctx, client.ObjectKey{Namespace: ns, Name: clustercontroller.ResourceQuotaName}, &q); err != nil {
			return err
		}
		var list clusterv1alpha1.EnrollmentList
		if err := h.admin.List(h.ctx, &list, client.InNamespace(ns)); err != nil {
			return err
		}
		q.Status.Hard = q.Spec.Hard.DeepCopy()
		q.Status.Used = corev1.ResourceList{
			clustercontroller.EnrollmentQuotaResource: *resource.NewQuantity(int64(len(list.Items)), resource.DecimalSI),
		}
		return h.admin.Status().Update(h.ctx, &q)
	}
	if err := write(); err != nil {
		h.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(h.ctx)
	done := make(chan struct{})
	h.t.Cleanup(func() { cancel(); <-done })
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(200 * time.Millisecond):
				_ = write() // 与配额准入的写冲突时下一轮再写
			}
		}
	}()
}

func (h *envHarness) tokenSecret(tok token.Token) (*corev1.Secret, error) {
	var s corev1.Secret
	err := h.admin.Get(h.ctx, client.ObjectKey{Namespace: names.RegistrationNamespace, Name: tok.SecretName()}, &s)
	return &s, err
}

// enrollmentLog 记下命名空间里每个 Enrollment 最后一次被看到的样子（含被删除时的最终状态）。拥挤的集群命名空间里
// 没证明过凭据的拒绝会被当场删除（keepFor），轮询 Get 赶不上看它的终态，watch 看得到：控制器先写 Denied 的
// status、再删除，删除事件带着最后的对象。
type enrollmentLog struct {
	mu   sync.Mutex
	last map[string]*clusterv1alpha1.Enrollment
	gone map[string]bool
}

// watchEnrollments 从现在起 watch 命名空间 ns 里的 Enrollment，直到当前（子）测试结束。
func (h *envHarness) watchEnrollments(ns string) *enrollmentLog {
	h.t.Helper()
	wc, err := client.NewWithWatch(h.cfg, client.Options{Scheme: h.scheme})
	if err != nil {
		h.t.Fatal(err)
	}
	w, err := wc.Watch(h.ctx, &clusterv1alpha1.EnrollmentList{}, client.InNamespace(ns))
	if err != nil {
		h.t.Fatal(err)
	}
	l := &enrollmentLog{last: map[string]*clusterv1alpha1.Enrollment{}, gone: map[string]bool{}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ev := range w.ResultChan() {
			e, ok := ev.Object.(*clusterv1alpha1.Enrollment)
			if !ok {
				continue
			}
			l.mu.Lock()
			l.last[e.Name] = e
			if ev.Type == watch.Deleted {
				l.gone[e.Name] = true
			}
			l.mu.Unlock()
		}
	}()
	h.t.Cleanup(func() { w.Stop(); <-done })
	return l
}

// final 返回 name 最后一次被看到的样子与它是否已被删除；没看到过时返回 nil。
func (l *enrollmentLog) final(name string) (*clusterv1alpha1.Enrollment, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.last[name], l.gone[name]
}

// processed 等 e 被控制器处理完：Denied（原因须是 reason），或者已被删除。
func (h *envHarness) processed(e *clusterv1alpha1.Enrollment, reason string) {
	h.t.Helper()
	h.eventually("enrollment "+e.Name+" processed", 30*time.Second, func() error {
		var got clusterv1alpha1.Enrollment
		switch err := h.admin.Get(h.ctx, client.ObjectKeyFromObject(e), &got); {
		case apierrors.IsNotFound(err):
			return nil
		case err != nil:
			return err
		case got.Status.Phase != clusterv1alpha1.EnrollmentPhaseDenied:
			return fmt.Errorf("phase %s/%s (%s)", got.Status.Phase, got.Status.Reason, got.Status.Message)
		case got.Status.Reason != reason:
			h.t.Fatalf("enrollment %s denied with %s: %s", got.Name, got.Status.Reason, got.Status.Message)
		}
		return nil
	})
}

// enrollmentNames 返回命名空间 ns 里现有 Enrollment 的名字（按名字排序）。
func (h *envHarness) enrollmentNames(ns string) []string {
	h.t.Helper()
	var list clusterv1alpha1.EnrollmentList
	if err := h.admin.List(h.ctx, &list, client.InNamespace(ns)); err != nil {
		h.t.Fatal(err)
	}
	out := make([]string, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, list.Items[i].Name)
	}
	slices.Sort(out)
	return out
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
		h.createAs(asGateway, ts)
		seen := h.watchEnrollments(clusterv1alpha1.NamespaceName(c.Name))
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
			gw := h.as(asGateway)
			wg.Go(func() { errs <- gw.Create(h.ctx, e) })
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		// 被拒的（TokenAlreadyUsed）没证明过凭据：命名空间里对象多（这里有 100 个），控制器写完 Denied 就当场删除
		// （keepFor），不拥挤时也只留 UnauthenticatedDenialRetention。所以终态从 watch 里取（删除事件带着最后的
		// 对象），每个只在第一次看到终态时记下。
		var issued []*clusterv1alpha1.Enrollment
		final := map[string]bool{}
		h.eventually("all 100 enrollments complete", 2*time.Minute, func() error {
			pending := 0
			for _, e := range enrollments {
				if final[e.Name] {
					continue
				}
				got, gone := seen.final(e.Name)
				if got == nil {
					pending++
					continue
				}
				if gone && got.Status.Phase == clusterv1alpha1.EnrollmentPhaseIssued {
					return fmt.Errorf("issued enrollment %s was deleted", got.Name)
				}
				switch got.Status.Phase {
				case clusterv1alpha1.EnrollmentPhaseIssued:
					issued = append(issued, got)
					final[e.Name] = true
				case clusterv1alpha1.EnrollmentPhaseDenied:
					if got.Status.Reason != clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed {
						return fmt.Errorf("enrollment %s denied with %s: %s", got.Name, got.Status.Reason, got.Status.Message)
					}
					final[e.Name] = true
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
		h.createAs(asGateway, ts)
		key := newKey(t)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), key, clusterv1alpha1.PrivilegeProfileFull)
		e.Spec.Subject.ClusterID = cur.Spec.ClusterID
		h.createAs(asGateway, e)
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
		if err := h.as(asConsoleAdmin).Update(h.ctx, got); err != nil {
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
		h.createAs(asGateway, ts)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileRestricted)
		e.Spec.Subject.ClusterID = cur.Spec.ClusterID
		h.createAs(asGateway, e)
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
		h.createAs(asGateway, ts)
		key := newKey(t)
		submit := func(k *ecdsa.PrivateKey) *clusterv1alpha1.Enrollment {
			e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), k, clusterv1alpha1.PrivilegeProfileFull)
			e.Spec.Subject.ClusterID = cur.Spec.ClusterID
			h.createAs(asGateway, e)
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
		h.createAs(asGateway, ts)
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
		h.createAs(asGateway, ts2)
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
		h.createAs(asGateway, ts)
		for i := range token.MaxFailures {
			e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(i+1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
			e.Spec.Subject.ClusterID = cur.Spec.ClusterID
			e.Spec.TokenSecretHash = token.HashSecret(fmt.Sprintf("guess-%d", i))
			h.createAs(asGateway, e)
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
		h.createAs(asGateway, s1)
		fresh, s2 := issueToken(t, token.KindJoin, &cur, time.Now(), token.DefaultTTL)
		h.createAs(asGateway, s2)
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

	// 检查点 1 的复核 S4/S7 及其后续复核：不知道令牌的人塞进来的 Enrollment 占不住续期的位置。集群命名空间的
	// Enrollment 配额（clusterv1alpha1.MaxEnrollmentsPerCluster）由入网与续期共用；网关为任何写得出令牌格式的请求建
	// Enrollment，它给续期留余量的门槛读的是 informer，几个副本同时收到一批请求时一起放过，配额照样被填满。控制器
	// 这一道：没证明过凭据的拒绝只留 UnauthenticatedDenialRetention，命名空间里已有门槛
	// （MaxEnrollmentsPerCluster − RenewalReservedEnrollments）个及以上的对象时当场删除，留下来的至多“门槛 − 1”个。
	t.Run("junk enrollments do not block a renewal", func(t *testing.T) {
		h.t = t
		c := h.addCluster("quota", nil)
		var cur clusterv1alpha1.Cluster
		if err := h.admin.Get(h.ctx, client.ObjectKeyFromObject(c), &cur); err != nil {
			t.Fatal(err)
		}
		ns := clusterv1alpha1.NamespaceName(c.Name)
		h.create(&corev1.ResourceQuota{
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: clustercontroller.ResourceQuotaName},
			Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{
				clustercontroller.EnrollmentQuotaResource: *resource.NewQuantity(clusterv1alpha1.MaxEnrollmentsPerCluster, resource.DecimalSI),
			}},
		})
		h.runQuotaController(ns)
		gw := h.as(asGateway)
		const threshold = clusterv1alpha1.MaxEnrollmentsPerCluster - clusterv1alpha1.RenewalReservedEnrollments

		// agent 先正常入网，拿到证书（私钥 k0）；完结 1 小时后控制器回收它，这里由测试删掉。
		tok, ts := issueToken(t, token.KindJoin, &cur, time.Now(), token.DefaultTTL)
		h.createAs(asGateway, ts)
		k0 := newKey(t)
		initial := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), k0, clusterv1alpha1.PrivilegeProfileFull)
		initial.Spec.Subject.ClusterID = cur.Spec.ClusterID
		h.createAs(asGateway, initial)
		h.waitPhase(initial, clusterv1alpha1.EnrollmentPhaseIssued)
		h.deleteAndWait(initial)

		next := 0
		junkEnrollment := func() *clusterv1alpha1.Enrollment {
			fake := token.Token{Kind: token.KindJoin, Cluster: c.Name, ID: fmt.Sprintf("junk%06d", next)}
			e := tokenEnrollment(t, fake, clusterv1alpha1.EnrollmentInitial, requestID(100+next), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
			e.Spec.Subject.ClusterID = cur.Spec.ClusterID
			next++
			return e
		}

		// 一、复核者的情形：网关的门槛没拦住，一批凭不存在的令牌的请求同时到达，把配额填满（网关照建，它读不到令牌
		// Secret）。控制器拒为 TokenInvalid，判定时对象已到门槛的当场删除：远在一分钟的保留期之前，命名空间里只剩
		// 不到门槛的几个。
		burstStart := time.Now()
		burst := make([]*clusterv1alpha1.Enrollment, clusterv1alpha1.MaxEnrollmentsPerCluster)
		for i := range burst {
			burst[i] = junkEnrollment()
		}
		created := make([]bool, len(burst))
		var wg sync.WaitGroup
		for i, e := range burst {
			wg.Go(func() { created[i] = gw.Create(h.ctx, e.DeepCopy()) == nil })
		}
		wg.Wait()
		admitted := 0
		for i, e := range burst {
			if created[i] {
				admitted++
				h.processed(e, clusterv1alpha1.EnrollmentReasonTokenInvalid)
			}
		}
		if admitted < threshold {
			t.Fatalf("only %d of %d concurrent junk enrollments were admitted; the burst did not get past the threshold %d", admitted, len(burst), threshold)
		}
		if left := h.enrollmentNames(ns); len(left) >= threshold {
			t.Fatalf("%d junk enrollments are kept after a burst, want fewer than %d: %v", len(left), threshold, left)
		}
		if time.Since(burstStart) >= UnauthenticatedDenialRetention {
			t.Fatalf("the burst took %s to clear; the short retention, not the threshold, may have cleared it", time.Since(burstStart))
		}

		// 二、再一个接一个地建两倍配额那么多个：每个都建得出来（垃圾占不满配额），留下来的恰好补到“门槛 − 1”个，
		// 之后到达的都被当场删除。
		for range 2 * clusterv1alpha1.MaxEnrollmentsPerCluster {
			e := junkEnrollment()
			h.eventually("create junk enrollment "+e.Name, 30*time.Second, func() error { return gw.Create(h.ctx, e.DeepCopy()) })
			h.processed(e, clusterv1alpha1.EnrollmentReasonTokenInvalid)
		}
		kept := h.enrollmentNames(ns)
		if len(kept) != threshold-1 {
			t.Fatalf("%d junk enrollments are kept, want exactly %d: %v", len(kept), threshold-1, kept)
		}
		for _, name := range kept {
			got := h.enrollment(&clusterv1alpha1.Enrollment{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}})
			if got.Status.Reason != clusterv1alpha1.EnrollmentReasonTokenInvalid || meta.IsStatusConditionTrue(got.Status.Conditions, ConditionCredentialVerified) {
				t.Fatalf("kept enrollment %s: %s, conditions %+v", name, got.Status.Reason, got.Status.Conditions)
			}
		}

		// 三、垃圾还在保留期里，agent 的续期照样建得出来、签得出来。
		k1 := newKey(t)
		renewal := renewalEnrollmentFor(t, c.Name, cur.Spec.ClusterID, requestID(2), k0, k1)
		h.eventually("renewal admitted", 30*time.Second, func() error { return gw.Create(h.ctx, renewal.DeepCopy()) })
		if got := h.enrollmentNames(ns); !slices.Equal(got, slices.Sorted(slices.Values(append(slices.Clone(kept), renewal.Name)))) {
			t.Fatalf("enrollments after the renewal was admitted: %v; want the kept junk %v and the renewal", got, kept)
		}
		if got := h.waitPhase(renewal, clusterv1alpha1.EnrollmentPhaseIssued); got.Status.Certificate == "" {
			t.Fatal("renewal issued without a certificate")
		}

		// 四、再起一个只跑 Enrollment 控制器的副本，没通过核对的拒绝只留两秒（生产里一分钟），测试不必等满一分钟：
		// 留下来的垃圾被回收，签发的续期留着（1 小时）。
		h.startManagerWith(true, func(o *Options) { o.UnauthenticatedDenialRetention = 2 * time.Second })
		h.eventually("junk enrollments collected", time.Minute, func() error {
			if got := h.enrollmentNames(ns); !slices.Equal(got, []string{renewal.Name}) {
				return fmt.Errorf("enrollments left: %v", got)
			}
			return nil
		})
	})

	// 检查点 1 的复核 S5（控制器一侧）：Manual 时到达、停在待批准的请求，Cluster 改成 Automatic 之后仍要平台管理员
	// 经控制台明确批准。改批准方式由准入策略另管（chart 一侧）；这里以 hub 管理员改，只看控制器不追溯。
	t.Run("switching approval to Automatic is not retroactive", func(t *testing.T) {
		h.t = t
		c := h.addCluster("flip", func(c *clusterv1alpha1.Cluster) {
			c.Spec.Registration.Approval = clusterv1alpha1.ApprovalManual
		})
		var cur clusterv1alpha1.Cluster
		if err := h.admin.Get(h.ctx, client.ObjectKeyFromObject(c), &cur); err != nil {
			t.Fatal(err)
		}
		tok, ts := issueToken(t, token.KindJoin, &cur, time.Now(), token.DefaultTTL)
		h.createAs(asGateway, ts)
		e := tokenEnrollment(t, tok, clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
		e.Spec.Subject.ClusterID = cur.Spec.ClusterID
		h.createAs(asGateway, e)
		if got := h.waitPhase(e, clusterv1alpha1.EnrollmentPhaseAwaitingApproval); got.Status.Reason != ReasonManualApproval {
			t.Fatalf("reason %s", got.Status.Reason)
		}

		cur.Spec.Registration.Approval = clusterv1alpha1.ApprovalAutomatic
		if err := h.admin.Update(h.ctx, &cur); err != nil {
			t.Fatal(err)
		}
		// 控制器经 Cluster 的 watch 重新判断，说明里写明为什么仍在等。
		var got *clusterv1alpha1.Enrollment
		h.eventually("re-evaluated after the approval change", 30*time.Second, func() error {
			got = h.enrollment(e)
			if !strings.Contains(got.Status.Message, "does not approve requests that were already waiting") {
				return fmt.Errorf("%s/%s: %s, decision %s", got.Status.Phase, got.Status.Reason, got.Status.Message, got.Spec.Decision)
			}
			return nil
		})
		if got.Status.Phase != clusterv1alpha1.EnrollmentPhaseAwaitingApproval || got.Spec.Decision != clusterv1alpha1.DecisionPending ||
			got.Status.Certificate != "" {
			t.Fatalf("switching to Automatic moved a waiting request on: %s/%s, decision %s", got.Status.Phase, got.Status.Reason, got.Spec.Decision)
		}
		got.Spec.Decision = clusterv1alpha1.DecisionApproved
		if err := h.as(asConsoleAdmin).Update(h.ctx, got); err != nil {
			t.Fatal(err)
		}
		h.waitPhase(e, clusterv1alpha1.EnrollmentPhaseIssued)
	})

	// 检查点 1 的复核 S2 与 S3：平台管理员经控制台拒绝的请求，回收之后按同一个名字重建（改报记录里的 UID）也不再受理；
	// 待批准的说明里没有 UID。令牌上的消费记录与结果只有注册控制器写得了：网关连更新令牌 Secret 的权限都没有。
	t.Run("an administrator's denial is final", func(t *testing.T) {
		h.t = t
		c := h.addCluster("denied", nil)
		var cur clusterv1alpha1.Cluster
		if err := h.admin.Get(h.ctx, client.ObjectKeyFromObject(c), &cur); err != nil {
			t.Fatal(err)
		}
		jt, js := issueToken(t, token.KindJoin, &cur, time.Now(), token.DefaultTTL)
		h.createAs(asGateway, js)
		first := tokenEnrollment(t, jt, clusterv1alpha1.EnrollmentInitial, requestID(1), newKey(t), clusterv1alpha1.PrivilegeProfileFull)
		first.Spec.Subject.ClusterID = cur.Spec.ClusterID
		h.createAs(asGateway, first)
		h.waitPhase(first, clusterv1alpha1.EnrollmentPhaseIssued) // 记下 kube-system UID

		rt, rs := issueToken(t, token.KindRecovery, &cur, time.Now(), token.DefaultTTL)
		h.createAs(asGateway, rs)
		attacker := newKey(t)
		const wrongUID = "99999999-0000-4000-8000-000000000000"
		submit := func(uid string) *clusterv1alpha1.Enrollment {
			e := tokenEnrollment(t, rt, clusterv1alpha1.EnrollmentRecovery, requestID(2), attacker, clusterv1alpha1.PrivilegeProfileFull)
			e.Spec.Subject.ClusterID = cur.Spec.ClusterID
			e.Spec.Reported.KubeSystemUID = uid
			h.createAs(asGateway, e)
			return e
		}
		imp := submit(wrongUID)
		got := h.waitPhase(imp, clusterv1alpha1.EnrollmentPhaseAwaitingApproval)
		if got.Status.Reason != ReasonKubeSystemUIDChanged {
			t.Fatalf("reason %s", got.Status.Reason)
		}
		if strings.Contains(got.Status.Message, testKubeSystem) || strings.Contains(got.Status.Message, wrongUID) {
			t.Fatalf("the hold message carries a kube-system UID: %q", got.Status.Message)
		}
		got.Spec.Decision = clusterv1alpha1.DecisionDenied
		if err := h.as(asConsoleAdmin).Update(h.ctx, got); err != nil {
			t.Fatal(err)
		}
		if d := h.waitPhase(imp, clusterv1alpha1.EnrollmentPhaseDenied); d.Status.Reason != clusterv1alpha1.EnrollmentReasonRejected {
			t.Fatalf("reason %s", d.Status.Reason)
		}
		s, err := h.tokenSecret(rt)
		if err != nil {
			t.Fatal(err)
		}
		if token.OutcomeOf(s) != token.OutcomeDenied || token.ConsumedByUID(s) != string(got.UID) {
			t.Fatalf("token record: outcome %q, consumer %q (enrollment %s)", token.OutcomeOf(s), token.ConsumedByUID(s), got.UID)
		}
		s.Annotations[token.AnnotationOutcome] = string(token.OutcomeIssued)
		if err := h.as(asGateway).Update(h.ctx, s); !apierrors.IsForbidden(err) {
			t.Fatalf("the gateway rewrote the token record: %v", err)
		}
		h.deleteAndWait(imp) // 生产里完结 1 小时后由控制器回收

		again := submit(testKubeSystem)
		if d := h.waitPhase(again, clusterv1alpha1.EnrollmentPhaseDenied); d.Status.Reason != clusterv1alpha1.EnrollmentReasonTokenAlreadyUsed {
			t.Fatalf("the re-created request was denied with %s: %s", d.Status.Reason, d.Status.Message)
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
