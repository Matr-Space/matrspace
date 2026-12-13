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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/envtestutil"
	"matrspace.com/matrspace/internal/rbac/names"
	"matrspace.com/matrspace/internal/scheme"
)

// envtest 的公共部分：真实的 kube-apiserver（RBAC 与 ValidatingAdmissionPolicy 都开着）、内核 CRD、
// matr-controller-manager 的 ClusterRole（config/rbac/controller-manager/role.yaml，由 +kubebuilder:rbac 标记生成）
// 与 chart 里多集群的两个模板的渲染结果（testdata/multicluster.yaml）。各身份经 impersonation 发请求，准入策略
// 看到的就是被模拟的用户名、组与附加信息。

const envPlatformNS = names.PlatformNamespace

// identity 是一个请求身份。
type identity struct {
	user   string
	groups []string
	extra  map[string][]string
}

// testWriters 是测试里给“有 RBAC 写权限的身份”加的组：准入策略的表要先过 RBAC 才轮到准入。
const testWriters = "test:writers"

// writer 返回加上 testWriters 组的同一身份。
func (id identity) writer() identity {
	id.groups = append(slices.Clone(id.groups), testWriters)
	return id
}

// with 返回改了一项附加信息的同一身份。
func (id identity) with(key string, values ...string) identity {
	extra := map[string][]string{}
	for k, v := range id.extra {
		extra[k] = v
	}
	extra[key] = values
	id.extra = extra
	return id
}

func serviceAccount(ns, name string) identity {
	return identity{user: "system:serviceaccount:" + ns + ":" + name,
		groups: []string{"system:serviceaccounts", "system:serviceaccounts:" + ns}}
}

func proxy(groups ...string) identity {
	return identity{user: "matr:proxy", groups: append([]string{names.Authenticated}, groups...),
		extra: map[string][]string{"matrspace.com/channel": {"console"}, "matrspace.com/credential": {"session"}, "matrspace.com/path": {"hub"}}}
}

var (
	idCM         = serviceAccount(envPlatformNS, names.ServiceAccountControllerManager)
	idGateway    = serviceAccount(envPlatformNS, names.ServiceAccountAPIServer)
	idCompiler   = serviceAccount(envPlatformNS, names.ServiceAccountRBACCompiler)
	consoleAdmin = proxy(names.GlobalGroup("platform-admin"))
	consoleView  = proxy(names.GlobalGroup("platform-viewer"))
	patAdmin     = consoleAdmin.with("matrspace.com/credential", "pat")
	mcpAdmin     = consoleAdmin.with("matrspace.com/channel", "mcp").with("matrspace.com/credential", "delegated")
	reauthAdmin  = consoleAdmin.with("matrspace.com/reauth", "true")
	oidcAdmin    = consoleAdmin.with("matrspace.com/credential", "oidc")
	alice        = identity{user: "alice", groups: []string{"team-a"}}

	// localAdmin 是 kubeadm 建的 hub 交给管理员的 /etc/kubernetes/admin.conf 的身份（决定 XK-48）：kubeadm 1.29 起
	// 这个文件的客户端证书的组是 kubeadm:cluster-admins（kubeadm 的 constants.ClusterAdminsGroupAndClusterRoleBinding），
	// kubeadm init 再建同名的 ClusterRoleBinding 把这个组绑到 cluster-admin；只有 super-admin.conf 带 system:masters。
	// envtest 没有 kubeadm，startEnvtest 照样建这个 ClusterRoleBinding，所以 localAdmin 不加 testWriters：它的写权限
	// 只来自 cluster-admin，与真实的 hub 相同。用户名 kubernetes-admin 是 kubeadm 写进 admin.conf 的名字，准入策略
	// 不看它。
	// XK-48 要求的核对已做（2026-12-13，检查点 1 的复验）：kind 建的 hub（kubeadm 与 kube-apiserver 都是 v1.37.0）上，
	// 以 kind 导出的 admin kubeconfig 跑 kubectl auth whoami 得到
	//   Username  kubernetes-admin
	//   Groups    [kubeadm:cluster-admins system:authenticated]
	// 与这里的 localAdmin 相同。组名写错的话，各条策略的本地管理员豁免一起落空，本地 matrctl 被当成普通身份。
	localAdmin = identity{user: "kubernetes-admin", groups: []string{localAdminGroup, "system:authenticated"}}
	// otherClusterAdmin 同样绑了 cluster-admin，组名却不是本地管理员的两个组之一：准入策略按组名豁免，不按 RBAC 的
	// 权限大小，所以它照样受全部策略约束。
	otherClusterAdmin = identity{user: "ops", groups: []string{"ops-admins", "system:authenticated"}}
)

// localAdminGroup 是 kubeadm 的 admin.conf 所在的组（决定 XK-48）。
const localAdminGroup = "kubeadm:cluster-admins"

func agentOf(ns string) identity { return serviceAccount(ns, "matr-agent") }

type harness struct {
	t      *testing.T
	ctx    context.Context
	cfg    *rest.Config
	scheme *runtime.Scheme
	admin  client.Client
	logs   *lockedBuffer

	mu      sync.Mutex
	clients map[string]client.Client
}

var (
	logsOnce sync.Once
	logsBuf  = &lockedBuffer{}
)

func testLogs() *lockedBuffer {
	logsOnce.Do(func() { logf.SetLogger(zap.New(zap.UseDevMode(true), zap.WriteTo(logsBuf))) })
	return logsBuf
}

// lockedBuffer 收集 Manager 的日志，测试失败时再打印。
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

// startEnvtest 起 envtest，装好命名空间、controller-manager 的 ClusterRole、chart 的多集群模板与测试用的写权限，
// 等到每条准入策略都生效。
func startEnvtest(t *testing.T) *harness {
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
	// 起好之后再接日志：envtest 自己装 CRD 的调试日志没有用。controller-runtime 的日志只能设一次（之后的
	// SetLogger 不生效），所以全包共用一个缓冲区。
	logs := testLogs()
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("日志：\n%s", logs.String())
		}
	})
	s := runtime.NewScheme()
	if err := scheme.AddAll(s); err != nil {
		t.Fatal(err)
	}
	admin, err := client.New(cfg, client.Options{Scheme: s})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	h := &harness{t: t, ctx: ctx, cfg: cfg, scheme: s, admin: admin, logs: logs, clients: map[string]client.Client{}}

	for _, ns := range []string{envPlatformNS, names.RegistrationNamespace, names.PKINamespace, names.PKIServerNamespace,
		names.GatewayCertsNamespace, names.SystemNamespace} {
		h.create(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}})
	}
	root := envtestutil.RootDir(t)
	h.applyFile(filepath.Join(root, "config", "rbac", "controller-manager", "role.yaml"))
	h.create(&rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "matr:controller-manager"},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "matr:controller-manager"},
		Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Namespace: envPlatformNS, Name: names.ServiceAccountControllerManager}},
	})
	h.applyFile(chartTestdata)
	h.create(&rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: testWriters}, Rules: []rbacv1.PolicyRule{{
		APIGroups: []string{"*"}, Resources: []string{"*"},
		Verbs: []string{"get", "list", "watch", "create", "update", "patch", "delete", "deletecollection"},
	}}})
	h.create(&rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: testWriters},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: testWriters},
		Subjects:   []rbacv1.Subject{{Kind: "Group", APIGroup: rbacv1.GroupName, Name: testWriters}},
	})
	// kubeadm init 建的 ClusterRoleBinding（见 localAdmin），与另一个绑 cluster-admin 的组。
	for name, group := range map[string]string{localAdminGroup: localAdminGroup, "test:ops-admins": "ops-admins"} {
		h.create(&rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "cluster-admin"},
			Subjects:   []rbacv1.Subject{{Kind: "Group", APIGroup: rbacv1.GroupName, Name: group}},
		})
	}
	h.waitForPolicies()
	return h
}

// as 返回以 id 身份发请求的客户端（经 impersonation）。
func (h *harness) as(id identity) client.Client {
	h.t.Helper()
	key := fmt.Sprintf("%s|%v|%v", id.user, id.groups, id.extra)
	h.mu.Lock()
	defer h.mu.Unlock()
	if c, ok := h.clients[key]; ok {
		return c
	}
	c, err := client.New(impersonating(h.cfg, id), client.Options{Scheme: h.scheme})
	if err != nil {
		h.t.Fatal(err)
	}
	h.clients[key] = c
	return c
}

func (h *harness) create(obj client.Object) {
	h.t.Helper()
	if err := h.admin.Create(h.ctx, obj); err != nil {
		h.t.Fatalf("create %T %s: %v", obj, obj.GetName(), err)
	}
}

// applyFile 以管理员身份逐个创建一个多文档 YAML 里的对象。
func (h *harness) applyFile(path string) {
	h.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		h.t.Fatal(err)
	}
	dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)
	n := 0
	for {
		u := &unstructured.Unstructured{}
		if err := dec.Decode(&u.Object); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			h.t.Fatalf("%s: %v", path, err)
		}
		if len(u.Object) == 0 {
			continue
		}
		if err := h.admin.Create(h.ctx, u); err != nil {
			h.t.Fatalf("%s: create %s %s: %v", path, u.GetKind(), u.GetName(), err)
		}
		n++
	}
	if n == 0 {
		h.t.Fatalf("%s: no objects", path)
	}
}

// eventually 反复调用 f，直到它返回 nil 或超时。
func (h *harness) eventually(what string, timeout time.Duration, f func() error) {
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

// impersonating 返回以 id 身份发请求的 rest 配置：管理员（system:masters）经 impersonation 扮成 id，kube-apiserver 的
// RBAC 与准入策略看到的就是 id 的用户名、组与附加信息。附加信息只能这样带上（客户端证书只有用户名与组），所以测试
// 在这里构造 impersonation；产品代码里的这道门禁（.golangci.yml 的 forbidigo，RFC 0001 §5.1 第 3 点）不受影响。
func impersonating(cfg *rest.Config, id identity) *rest.Config {
	c := rest.CopyConfig(cfg)
	c.Impersonate = rest.ImpersonationConfig{UserName: id.user, Groups: id.groups, Extra: id.extra} //nolint:forbidigo // 测试以 impersonation 模拟各身份，见上
	return c
}

// deniedBy 报告 err 是不是准入策略 policy 的拒绝。
func deniedBy(err error, policy string) bool {
	return err != nil && strings.Contains(err.Error(), "ValidatingAdmissionPolicy '"+policy+"'")
}

// waitForPolicies 等每条准入策略都生效：apiserver 经 informer 装载策略与绑定，创建之后要过一会儿才拦得住。
// 每条用一个预期被它拒绝的试运行请求探测，没有副作用。
func (h *harness) waitForPolicies() {
	h.t.Helper()
	probeNS := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "matr-cluster-probe",
		Labels: map[string]string{"cluster.matrspace.com/id": "probe"}}}
	h.create(probeNS)
	plainNS := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "probe-plain"}}
	h.create(plainNS)
	// 探测 matr-cluster-registration-approval 与 matr-enrollment-status 要用的已有对象（管理员建，不受策略约束）。
	probeCluster := managed("probe-approval", "")
	h.create(probeCluster)
	probeEnrollment := enrollment(probeNS.Name, "probe-status", "")
	h.create(probeEnrollment)
	writer := alice.writer()
	dry := client.DryRunAll
	probes := map[string]func() error{
		"matr-cluster-id": func() error {
			return h.as(writer).Create(h.ctx, managed("probe-id", "4d1a3c2b-0000-4000-8000-000000000000"), dry)
		},
		"matr-cluster-type": func() error {
			c := managed("probe-type", "")
			c.Spec.Type = "Hub"
			return h.as(writer).Create(h.ctx, c, dry)
		},
		"matr-cluster-reserved-labels": func() error {
			c := managed("probe-labels", "")
			c.Labels = map[string]string{"matrspace.com/x": "y"}
			return h.as(writer).Create(h.ctx, c, dry)
		},
		"matr-enrollment-placement": func() error {
			return h.as(writer).Create(h.ctx, enrollment(plainNS.Name, "probe", ""), dry)
		},
		"matr-enrollment-writes": func() error {
			return h.as(writer).Create(h.ctx, enrollment(probeNS.Name, "probe", ""), dry)
		},
		"matr-cluster-namespace-guard": func() error {
			return h.as(writer).Create(h.ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: probeNS.Name, Name: "probe"}}, dry)
		},
		"matr-registration-secrets": func() error {
			return h.as(writer).Create(h.ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: names.RegistrationNamespace, Name: "probe"}}, dry)
		},
		"matr-cluster-scaffold-bindings": func() error {
			return h.as(writer).Create(h.ctx, roleBinding(plainNS.Name, "probe", names.RoleAgent, nil), dry)
		},
		"matr-cluster-namespace-labels": func() error {
			return h.as(writer).Create(h.ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "probe-ns",
				Labels: map[string]string{"cluster.matrspace.com/id": "x"}}}, dry)
		},
		"matr-cluster-registration-approval": func() error {
			c := &clusterv1alpha1.Cluster{}
			if err := h.admin.Get(h.ctx, client.ObjectKeyFromObject(probeCluster), c); err != nil {
				return err
			}
			c.Spec.Registration = &clusterv1alpha1.RegistrationSpec{Approval: clusterv1alpha1.ApprovalAutomatic}
			return h.as(writer).Update(h.ctx, c, dry)
		},
		"matr-enrollment-status": func() error {
			e := &clusterv1alpha1.Enrollment{}
			if err := h.admin.Get(h.ctx, client.ObjectKeyFromObject(probeEnrollment), e); err != nil {
				return err
			}
			e.Status.Message = "probe"
			return h.as(writer).Status().Update(h.ctx, e, dry)
		},
	}
	// 另外三条要已有的对象，在各自的用例里覆盖；它们与上面这些同时装载。
	for policy, probe := range probes {
		h.eventually("wait for policy "+policy, time.Minute, func() error {
			err := probe()
			if deniedBy(err, policy) {
				return nil
			}
			return errors.Join(errors.New("probe not denied by "+policy+" yet"), err)
		})
	}
	// 探测用的 Cluster 与 Enrollment 用完即删（控制器还没起，没有终结器）：免得跑集群控制器的测试为它建命名空间。
	for _, o := range []client.Object{probeEnrollment, probeCluster} {
		if err := h.admin.Delete(h.ctx, o); err != nil {
			h.t.Fatalf("delete probe %s: %v", o.GetName(), err)
		}
	}
}
