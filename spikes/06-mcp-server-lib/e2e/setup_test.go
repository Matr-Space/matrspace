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

// Package e2e 在两套 envtest 控制面（hub 与成员集群 member-1）上跑三问。
//
// 拓扑：
//
//	MCP 客户端（官方 Go SDK v1.8.0）
//	  → httptest：网关认证过滤器（mcp 通道）→ 各接法的 handler
//	      A    上游服务端：上游 pkg/mcp.Server + adapter.Shim（规范化、确认与 tools/list 裁剪），两个副本轮转
//	      A0   同 A，Shim 不做确认、不裁剪 tools/list：写调用全部落到 writeGate
//	      B    只取工具实现：自建 SDK Server（Stateless）+ 上游 core 工具实现，两个副本轮转
//	      U    对照：上游确认规则打开、回落取上游默认 allow、没有 writeGate
//	      UD   对照：同 U，回落为 deny
//	      S    对照：上游有状态模式（stateless=false）
//	  → adapter.Provider
//	      hub：以 mcp impersonator 的证书 + Impersonate-* 访问 hub 的 kube-apiserver（开了审计日志）
//	      member-1：经 tunneltest 内存隧道拨到 agentstub（校验断言后以 agent 证书 + Impersonate-* 转发）
package e2e

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/identity"
	"matrspace.com/matrspace/internal/tunnel/tunneltest"
	"matrspace.com/matrspace/spikes/06-mcp-server-lib/adapter"
	"matrspace.com/matrspace/spikes/06-mcp-server-lib/agentstub"
	"matrspace.com/matrspace/spikes/06-mcp-server-lib/whole"
)

const (
	impersonatorName = "matr-mcp-impersonator"
	agentName        = "matr-agent"
	memberID         = assertion.ClusterID("c-member-1")
	hubID            = assertion.ClusterID("c-hub")
)

var (
	hubAdmin, memberAdmin kubernetes.Interface
	auditLogPath          string
	agent                 *agentstub.Agent
	provider              *adapter.Provider // A、A0、B、S 共用
	providerU             *adapter.Provider // U、UD 共用，没有 writeGate
	confirmer             *adapter.Confirmer
	ownServer             *adapter.OwnServer
	endpointA, endpointB  string
	endpointA0            string
	endpointU, endpointUD string
	endpointS             string
	hitsA, hitsB          [2]atomic.Int64
	adminSAToken          string
	resultsDir            string
)

// rulesTOML 是对照组 U、UD 打开的上游确认规则：一条工具级（destructiveHint=true 的工具），
// 一条 Kubernetes 级（创建 Pod）。
const rulesTOML = `
[[confirmation_rules]]
destructive = true
message = "destructive tool"

[[confirmation_rules]]
verb = "create"
kind = "Pod"
message = "create pod"
`

// extraKeys 是 impersonator 被允许写的附加信息键。
var extraKeys = []string{
	adapter.ExtraChannel, adapter.ExtraCredential, adapter.ExtraPath,
	adapter.ExtraScope, adapter.ExtraMCPClient, adapter.ExtraMCPTool,
}

func TestMain(m *testing.M) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		fmt.Println("跳过：没有设置 KUBEBUILDER_ASSETS（envtest 的 kube-apiserver 与 etcd 目录）")
		if os.Getenv("MATR_REQUIRE_ENVTEST") == "1" {
			os.Exit(1)
		}
		os.Exit(0)
	}
	code, err := run(m)
	if err != nil {
		fmt.Fprintln(os.Stderr, "setup:", err)
		os.Exit(1)
	}
	os.Exit(code)
}

func run(m *testing.M) (int, error) {
	ctx := context.Background()
	tmp, err := os.MkdirTemp("", "v06-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)
	resultsDir = os.Getenv("SPIKE_RESULTS_DIR")

	policy := filepath.Join(tmp, "audit-policy.yaml")
	if err := os.WriteFile(policy, []byte("apiVersion: audit.k8s.io/v1\nkind: Policy\nrules:\n- level: Metadata\n"), 0o600); err != nil {
		return 0, err
	}
	auditLogPath = filepath.Join(tmp, "hub-audit.log")

	hubEnv := &envtest.Environment{}
	hubEnv.ControlPlane.GetAPIServer().Configure().
		Set("audit-policy-file", policy).
		Set("audit-log-path", auditLogPath)
	hubCfg, err := hubEnv.Start()
	if err != nil {
		return 0, fmt.Errorf("start hub envtest: %w", err)
	}
	defer func() { _ = hubEnv.Stop() }()
	memberEnv := &envtest.Environment{}
	memberCfg, err := memberEnv.Start()
	if err != nil {
		return 0, fmt.Errorf("start member envtest: %w", err)
	}
	defer func() { _ = memberEnv.Stop() }()

	hubAdmin = kubernetes.NewForConfigOrDie(hubCfg)
	memberAdmin = kubernetes.NewForConfigOrDie(memberCfg)
	if err := seed(ctx); err != nil {
		return 0, fmt.Errorf("seed: %w", err)
	}

	impUser, err := hubEnv.ControlPlane.AddUser(envtest.User{Name: impersonatorName}, nil)
	if err != nil {
		return 0, err
	}
	agentUser, err := memberEnv.ControlPlane.AddUser(envtest.User{Name: agentName}, nil)
	if err != nil {
		return 0, err
	}

	key := []byte("spike-assertion-key-not-a-secret")
	agent, err = agentstub.New(memberID, &adapter.Verifier{Key: key}, agentUser.Config())
	if err != nil {
		return 0, err
	}
	tun := tunneltest.New()
	if err := tun.ConnectHTTP(memberID, agent); err != nil {
		return 0, err
	}

	cfg, err := adapter.SpikeConfig(ctx, "")
	if err != nil {
		return 0, err
	}
	targets := func() []*adapter.Target {
		return []*adapter.Target{
			{Name: "member-1", ClusterID: memberID, Dialer: tun, Signer: &adapter.Signer{Key: key, Issuer: "https://hub.spike.invalid"}},
			{Name: "hub", ClusterID: hubID, Hub: impUser.Config()},
		}
	}
	provider, err = adapter.NewProvider(cfg, targets()...)
	if err != nil {
		return 0, err
	}
	auth := testAuthenticator()
	confirmer = &adapter.Confirmer{Key: []byte("spike-confirm-key-not-a-secret"), TTL: 2 * time.Minute}

	var replicasA, replicasB [2]http.Handler
	for i := range 2 {
		h, srv, err := whole.NewHandler(ctx, cfg, provider, auth, whole.Options{Confirmer: confirmer, FilterToolsList: true})
		if err != nil {
			return 0, fmt.Errorf("upstream server: %w", err)
		}
		defer srv.Close()
		replicasA[i] = h
	}
	for i := range 2 {
		h, own, err := adapter.NewOwnHandler(ctx, cfg, provider, auth, confirmer)
		if err != nil {
			return 0, fmt.Errorf("own server: %w", err)
		}
		replicasB[i] = h
		ownServer = own
	}
	hA0, srvA0, err := whole.NewHandler(ctx, cfg, provider, auth, whole.Options{})
	if err != nil {
		return 0, err
	}
	defer srvA0.Close()

	// 对照组：上游确认规则 + 上游默认回落（allow）或 deny，没有 writeGate。
	cfgU, err := adapter.SpikeConfig(ctx, rulesTOML+"\n")
	if err != nil {
		return 0, err
	}
	cfgU.ConfirmationFallback.SetForTest("allow")
	cfgUD, err := adapter.SpikeConfig(ctx, rulesTOML)
	if err != nil {
		return 0, err
	}
	providerU, err = adapter.NewProvider(cfgU, targets()...)
	if err != nil {
		return 0, err
	}
	providerU.UnsafeNoWriteGate = true
	hU, srvU, err := whole.NewHandler(ctx, cfgU, providerU, auth, whole.Options{})
	if err != nil {
		return 0, err
	}
	defer srvU.Close()
	providerUD, err := adapter.NewProvider(cfgUD, targets()...)
	if err != nil {
		return 0, err
	}
	providerUD.UnsafeNoWriteGate = true
	hUD, srvUD, err := whole.NewHandler(ctx, cfgUD, providerUD, auth, whole.Options{})
	if err != nil {
		return 0, err
	}
	defer srvUD.Close()

	// 对照组：上游有状态模式。
	cfgS, err := adapter.SpikeConfig(ctx, "")
	if err != nil {
		return 0, err
	}
	cfgS.Stateless.SetForTest(false)
	providerS, err := adapter.NewProvider(cfgS, targets()...)
	if err != nil {
		return 0, err
	}
	hS, srvS, err := whole.NewHandler(ctx, cfgS, providerS, auth, whole.Options{})
	if err != nil {
		return 0, err
	}
	defer srvS.Close()

	srvA := httptest.NewServer(roundRobin(&hitsA, replicasA))
	defer srvA.Close()
	srvB := httptest.NewServer(roundRobin(&hitsB, replicasB))
	defer srvB.Close()
	endpointA, endpointB = srvA.URL+"/mcp", srvB.URL+"/mcp"
	for _, e := range []struct {
		h   http.Handler
		dst *string
	}{{hA0, &endpointA0}, {hU, &endpointU}, {hUD, &endpointUD}, {hS, &endpointS}} {
		ts := httptest.NewServer(e.h)
		defer ts.Close()
		*e.dst = ts.URL + "/mcp"
	}

	code := m.Run()
	if resultsDir != "" {
		_ = copyFile(auditLogPath, filepath.Join(resultsDir, "hub-audit.log"))
	}
	return code, nil
}

// roundRobin 把相邻的 HTTP 请求交给不同副本，模拟网关多副本且没有会话亲和。
func roundRobin(hits *[2]atomic.Int64, replicas [2]http.Handler) http.Handler {
	var n atomic.Uint64
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := n.Add(1) % 2
		hits[i].Add(1)
		replicas[i].ServeHTTP(w, r)
	})
}

type tokenUser struct {
	name, uid string
	groups    []string
	scope     string
}

var tokens = map[string]tokenUser{
	"tok-alice":    {"matr:user:alice", "u-alice", []string{"matr:authenticated", "matr:ws:a"}, "write"},
	"tok-alice-ro": {"matr:user:alice", "u-alice", []string{"matr:authenticated", "matr:ws:a"}, "read"},
	"tok-bob":      {"matr:user:bob", "u-bob", []string{"matr:authenticated", "matr:ws:b"}, "write"},
	"tok-carol":    {"matr:user:carol", "u-carol", []string{"matr:authenticated"}, "read"},
	"tok-dave":     {"matr:user:dave", "u-dave", []string{"matr:authenticated", "matr:ops"}, "read"},
}

// testAuthenticator 代替授权服务器：按不透明令牌给出主体（第 4 项的范围）。
func testAuthenticator() identity.Authenticator {
	return identity.AuthenticatorFunc(func(r *http.Request) (*identity.Result, bool, error) {
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			return nil, false, nil
		}
		u, ok := tokens[tok]
		if !ok {
			return nil, false, nil
		}
		return &identity.Result{
			User: &user.DefaultInfo{
				Name: u.name, UID: u.uid, Groups: u.groups,
				Extra: map[string][]string{adapter.ExtraMCPClient: {"client-x"}, adapter.ExtraScope: {u.scope}},
			},
			Credential: assertion.CredentialOIDC,
		}, true, nil
	})
}

func seed(ctx context.Context) error {
	imp := &rbacv1.ClusterRole{
		ObjectMeta: metav1.ObjectMeta{Name: "spike:impersonator"},
		Rules: []rbacv1.PolicyRule{
			{APIGroups: []string{""}, Resources: []string{"users", "groups"}, Verbs: []string{"impersonate"}},
			{APIGroups: []string{"authentication.k8s.io"}, Resources: append([]string{"uids"}, extraResources()...), Verbs: []string{"impersonate"}},
		},
	}
	for _, c := range []struct {
		cs   kubernetes.Interface
		subj string
	}{{hubAdmin, impersonatorName}, {memberAdmin, agentName}} {
		if _, err := c.cs.RbacV1().ClusterRoles().Create(ctx, imp.DeepCopy(), metav1.CreateOptions{}); err != nil {
			return err
		}
		if _, err := c.cs.RbacV1().ClusterRoleBindings().Create(ctx, &rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "spike:impersonator"},
			RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: "spike:impersonator"},
			Subjects:   []rbacv1.Subject{{Kind: "User", APIGroup: "rbac.authorization.k8s.io", Name: c.subj}},
		}, metav1.CreateOptions{}); err != nil {
			return err
		}
	}
	// 成员集群：team-a 给 matr:ws:a 读，team-b 给 matr:ws:b 读；alice 另可删 team-a 的 Pod。
	for _, ns := range []string{"team-a", "team-b"} {
		if err := mkNS(ctx, memberAdmin, ns); err != nil {
			return err
		}
	}
	if err := grant(ctx, memberAdmin, "team-a", "reader", rbacv1.Subject{Kind: "Group", APIGroup: "rbac.authorization.k8s.io", Name: "matr:ws:a"}, []string{"pods", "configmaps", "events"}, []string{"get", "list", "watch"}); err != nil {
		return err
	}
	if err := grant(ctx, memberAdmin, "team-b", "reader", rbacv1.Subject{Kind: "Group", APIGroup: "rbac.authorization.k8s.io", Name: "matr:ws:b"}, []string{"pods", "configmaps", "events"}, []string{"get", "list", "watch"}); err != nil {
		return err
	}
	alice := rbacv1.Subject{Kind: "User", APIGroup: "rbac.authorization.k8s.io", Name: "matr:user:alice"}
	if err := grant(ctx, memberAdmin, "team-a", "pod-writer", alice, []string{"pods", "configmaps"}, []string{"delete", "create", "patch"}); err != nil {
		return err
	}
	// alice 另可读与扩缩 team-a 的 Deployment（resources_scale：GET 与 PUT scale 子资源）。
	if _, err := memberAdmin.RbacV1().Roles("team-a").Create(ctx, &rbacv1.Role{
		ObjectMeta: metav1.ObjectMeta{Name: "deploy-scaler"},
		Rules: []rbacv1.PolicyRule{
			{APIGroups: []string{"apps"}, Resources: []string{"deployments", "deployments/scale"}, Verbs: []string{"get", "list"}},
			{APIGroups: []string{"apps"}, Resources: []string{"deployments/scale"}, Verbs: []string{"update"}},
		},
	}, metav1.CreateOptions{}); err != nil {
		return err
	}
	if _, err := memberAdmin.RbacV1().RoleBindings("team-a").Create(ctx, &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "deploy-scaler"},
		RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: "deploy-scaler"},
		Subjects:   []rbacv1.Subject{alice},
	}, metav1.CreateOptions{}); err != nil {
		return err
	}
	// dave（组 matr:ops）在成员集群与 hub 上有常用资源与节点的读，另有 nodes/proxy 的 get：
	// 用来逐个调用 core 的读工具，并核对 nodes/proxy 即使 RBAC 允许也被适配层拒绝。
	for _, cs := range []kubernetes.Interface{memberAdmin, hubAdmin} {
		if err := opsRead(ctx, cs); err != nil {
			return err
		}
	}
	for _, p := range []struct{ ns, name string }{{"team-a", "a-pod-1"}, {"team-a", "a-pod-2"}, {"team-b", "b-pod-1"}} {
		if err := mkPod(ctx, memberAdmin, p.ns, p.name); err != nil {
			return err
		}
	}
	if _, err := memberAdmin.CoreV1().Nodes().Create(ctx, &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "n1"}}, metav1.CreateOptions{}); err != nil {
		return err
	}
	if _, err := memberAdmin.CoreV1().Secrets("team-a").Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "a-secret"}, StringData: map[string]string{"k": "v"}}, metav1.CreateOptions{}); err != nil {
		return err
	}
	// hub：hub-ns 给 matr:ws:b 读 ConfigMap。
	if err := mkNS(ctx, hubAdmin, "hub-ns"); err != nil {
		return err
	}
	if err := grant(ctx, hubAdmin, "hub-ns", "reader", rbacv1.Subject{Kind: "Group", APIGroup: "rbac.authorization.k8s.io", Name: "matr:ws:b"}, []string{"configmaps"}, []string{"get", "list"}); err != nil {
		return err
	}
	if _, err := hubAdmin.CoreV1().ConfigMaps("hub-ns").Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "hub-cm"}, Data: map[string]string{"k": "v"}}, metav1.CreateOptions{}); err != nil {
		return err
	}
	// 成员集群里一个 cluster-admin 的 ServiceAccount，用来试“客户端自带集群令牌”能否提权。
	if _, err := memberAdmin.CoreV1().ServiceAccounts("default").Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "admin-sa"}}, metav1.CreateOptions{}); err != nil {
		return err
	}
	if _, err := memberAdmin.RbacV1().ClusterRoleBindings().Create(ctx, &rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "spike:admin-sa"},
		RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: "cluster-admin"},
		Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: "admin-sa", Namespace: "default"}},
	}, metav1.CreateOptions{}); err != nil {
		return err
	}
	tr, err := memberAdmin.CoreV1().ServiceAccounts("default").CreateToken(ctx, "admin-sa", &authenticationv1.TokenRequest{
		Spec: authenticationv1.TokenRequestSpec{ExpirationSeconds: ptr.To[int64](3600)},
	}, metav1.CreateOptions{})
	if err != nil {
		return err
	}
	adminSAToken = tr.Status.Token
	return nil
}

func opsRead(ctx context.Context, cs kubernetes.Interface) error {
	if _, err := cs.RbacV1().ClusterRoles().Create(ctx, &rbacv1.ClusterRole{
		ObjectMeta: metav1.ObjectMeta{Name: "spike:ops-read"},
		Rules: []rbacv1.PolicyRule{
			// envtest 不跑 kube-controller-manager，聚合角色 view 没有规则，所以这里平铺写出。
			{APIGroups: []string{""}, Resources: []string{"pods", "pods/log", "events", "namespaces", "configmaps", "services"}, Verbs: []string{"get", "list", "watch"}},
			{APIGroups: []string{"events.k8s.io"}, Resources: []string{"events"}, Verbs: []string{"get", "list", "watch"}},
			{APIGroups: []string{""}, Resources: []string{"nodes", "nodes/proxy"}, Verbs: []string{"get", "list"}},
			{APIGroups: []string{"metrics.k8s.io"}, Resources: []string{"pods", "nodes"}, Verbs: []string{"get", "list"}},
		},
	}, metav1.CreateOptions{}); err != nil {
		return err
	}
	for _, role := range []string{"spike:ops-read"} {
		if _, err := cs.RbacV1().ClusterRoleBindings().Create(ctx, &rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "spike:ops:" + strings.ReplaceAll(role, ":", "-")},
			RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: role},
			Subjects:   []rbacv1.Subject{{Kind: "Group", APIGroup: "rbac.authorization.k8s.io", Name: "matr:ops"}},
		}, metav1.CreateOptions{}); err != nil {
			return err
		}
	}
	return nil
}

func podExists(ctx context.Context, ns, name string) bool {
	_, err := memberAdmin.CoreV1().Pods(ns).Get(ctx, name, metav1.GetOptions{})
	return err == nil
}

func extraResources() []string {
	out := make([]string, 0, len(extraKeys))
	for _, k := range extraKeys {
		out = append(out, "userextras/"+k)
	}
	return out
}

func mkNS(ctx context.Context, cs kubernetes.Interface, name string) error {
	_, err := cs.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}, metav1.CreateOptions{})
	return err
}

func mkPod(ctx context.Context, cs kubernetes.Interface, ns, name string) error {
	_, err := cs.CoreV1().Pods(ns).Create(ctx, &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "registry.invalid/spike:1"}}},
	}, metav1.CreateOptions{})
	return err
}

func grant(ctx context.Context, cs kubernetes.Interface, ns, name string, subj rbacv1.Subject, resources, verbs []string) error {
	if _, err := cs.RbacV1().Roles(ns).Create(ctx, &rbacv1.Role{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Rules:      []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: resources, Verbs: verbs}},
	}, metav1.CreateOptions{}); err != nil {
		return err
	}
	_, err := cs.RbacV1().RoleBindings(ns).Create(ctx, &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: name},
		Subjects:   []rbacv1.Subject{subj},
	}, metav1.CreateOptions{})
	return err
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}

// 编译期确认 rest 包被引用（AddUser 的配置类型）。
var _ *rest.Config
