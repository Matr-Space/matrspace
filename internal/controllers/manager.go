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

package controllers

import (
	"flag"
	"fmt"

	"k8s.io/client-go/discovery"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/controllers/cluster"
	"matrspace.com/matrspace/internal/controllers/crds"
	"matrspace.com/matrspace/internal/controllers/delivery"
	"matrspace.com/matrspace/internal/controllers/extension"
	"matrspace.com/matrspace/internal/controllers/iam"
	"matrspace.com/matrspace/internal/controllers/ops"
	"matrspace.com/matrspace/internal/controllers/registration"
	"matrspace.com/matrspace/internal/controllers/tenant"
	"matrspace.com/matrspace/internal/health"
	"matrspace.com/matrspace/internal/scheme"
)

const (
	// DefaultLeaderElectionID 是 matr-controller-manager 选主所用 Lease 的名字。
	// charts/ 里给它的 RBAC 按这个名字授予 coordination.k8s.io/leases 的权限。
	DefaultLeaderElectionID = "matr-controller-manager"

	// DefaultMetricsBindAddress 是指标的默认监听地址：HTTPS，经 TokenReview 认证、
	// SubjectAccessReview 授权（与 charts/matrspace 一致）。
	DefaultMetricsBindAddress = ":8443"
)

// Options 是 matr-controller-manager 的 Manager 配置。
type Options struct {
	// MetricsBindAddress 是指标的监听地址，默认 :8443（HTTPS，带认证与授权）；"0" 表示不监听。
	MetricsBindAddress string
	// HealthProbeBindAddress 是 /healthz 与 /readyz 的监听地址，默认 :8081；"0" 表示不监听。
	HealthProbeBindAddress string
	// LeaderElection 为真时多副本之间选主，只有持有者运行控制器。
	LeaderElection bool
	// LeaderElectionID 是选主 Lease 的名字。
	LeaderElectionID string
	// LeaderElectionNamespace 是选主 Lease 所在的命名空间；为空时在集群内取本 Pod 的命名空间。
	LeaderElectionNamespace string

	// HubClusterName 是 hub 自身的平台 Cluster 的名字；为空时不注册（RFC 0002 §13.3）。
	HubClusterName string
	// HubImpersonationMode 是首次注册 hub 时 spec.impersonation.mode 的初值（RFC 0001 §9.3）。
	HubImpersonationMode string
	// AgentNamespace 是成员角色的身份所在的命名空间（RFC 0002 §13.2）。
	AgentNamespace string
}

// DefaultOptions 返回默认配置。
func DefaultOptions() Options {
	return Options{
		MetricsBindAddress:     DefaultMetricsBindAddress,
		HealthProbeBindAddress: health.DefaultHealthAddr,
		LeaderElectionID:       DefaultLeaderElectionID,
		HubClusterName:         clusterv1alpha1.HubClusterName,
		HubImpersonationMode:   string(clusterv1alpha1.ImpersonationConstrained),
		AgentNamespace:         "matr-system",
	}
}

// BindFlags 把配置绑定到命令行参数。
func (o *Options) BindFlags(fs *flag.FlagSet) {
	fs.StringVar(&o.MetricsBindAddress, "metrics-bind-address", o.MetricsBindAddress,
		`指标的监听地址（HTTPS，带认证与授权）；"0" 表示不监听`)
	fs.StringVar(&o.HealthProbeBindAddress, "health-probe-bind-address", o.HealthProbeBindAddress,
		`/healthz 与 /readyz 的监听地址；"0" 表示不监听`)
	fs.BoolVar(&o.LeaderElection, "leader-elect", o.LeaderElection,
		"多副本之间选主，只有持有者运行控制器")
	fs.StringVar(&o.LeaderElectionID, "leader-election-id", o.LeaderElectionID,
		"选主 Lease 的名字")
	fs.StringVar(&o.LeaderElectionNamespace, "leader-election-namespace", o.LeaderElectionNamespace,
		"选主 Lease 所在的命名空间；为空时在集群内取本 Pod 的命名空间")
	fs.StringVar(&o.HubClusterName, "hub-cluster-name", o.HubClusterName,
		`hub 自身的平台 Cluster 的名字；为空时不注册 hub（RFC 0002 §13.3）`)
	fs.StringVar(&o.HubImpersonationMode, "hub-impersonation-mode", o.HubImpersonationMode,
		"首次注册 hub 时 spec.impersonation.mode 的初值：Constrained 或 HubLegacyScoped（RFC 0001 §9.3）")
	fs.StringVar(&o.AgentNamespace, "agent-namespace", o.AgentNamespace,
		"成员角色的身份所在的命名空间（RFC 0002 §13.2）")
}

// 指标端点经 TokenReview 认证、SubjectAccessReview 授权（controller-runtime 的 metrics filters）。
// +kubebuilder:rbac:groups=authentication.k8s.io,resources=tokenreviews,verbs=create
// +kubebuilder:rbac:groups=authorization.k8s.io,resources=subjectaccessreviews,verbs=create

// NewManager 构造 matr-controller-manager 的 Manager：注册内核六个 API 组的 scheme、健康与就绪
// 检查，以及各组控制器与内核 CRD 的生命周期任务。
//
// 指标端点是 HTTPS，带认证与授权；证书没有指定时由 controller-runtime 生成自签证书。抓取方要绑定
// charts/matrspace 里的 matr:metrics-reader ClusterRole。
// TODO(实现，决定 H-8)：指标端点的服务证书不在 RFC 0002 §4.3 的证书清单里，随实现写定；在此之前用
// controller-runtime 生成的自签证书。
func NewManager(cfg *rest.Config, opts Options) (ctrl.Manager, error) {
	s, err := scheme.New()
	if err != nil {
		return nil, fmt.Errorf("build scheme: %w", err)
	}

	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme: s,
		Metrics: metricsserver.Options{
			BindAddress:    opts.MetricsBindAddress,
			SecureServing:  true,
			FilterProvider: filters.WithAuthenticationAndAuthorization,
		},
		HealthProbeBindAddress:  opts.HealthProbeBindAddress,
		LeaderElection:          opts.LeaderElection,
		LeaderElectionID:        opts.LeaderElectionID,
		LeaderElectionNamespace: opts.LeaderElectionNamespace,
		// 进程在 Manager 停止后立即退出，所以可以主动释放 Lease，缩短切换时间。
		LeaderElectionReleaseOnCancel: true,
	})
	if err != nil {
		return nil, fmt.Errorf("create manager: %w", err)
	}

	if err := mgr.AddHealthzCheck("ping", healthz.Ping); err != nil {
		return nil, fmt.Errorf("add healthz check: %w", err)
	}
	// TODO(总体设计 4.4)：就绪检查目前只是 ping；控制器依赖的缓存同步、签名密钥等就绪条件随各控制器实现补上。
	if err := mgr.AddReadyzCheck("ping", healthz.Ping); err != nil {
		return nil, fmt.Errorf("add readyz check: %w", err)
	}

	if err := SetupReconcilers(mgr, opts); err != nil {
		return nil, err
	}
	return mgr, nil
}

// SetupReconcilers 把各组控制器与内核 CRD 的生命周期任务注册到 Manager。
//
// TODO(总体设计 3.2；RFC 0002 §13.1)：单集群模式下 agent 的应用器、租户同步器、状态上报与
// 支持包采集也编入本进程，届时在这里按部署形态注册。
func SetupReconcilers(mgr ctrl.Manager, opts Options) error {
	type setup interface {
		SetupWithManager(ctrl.Manager) error
	}
	c := mgr.GetClient()
	var prober cluster.Prober
	if mgr.GetConfig() != nil {
		dc, err := discovery.NewDiscoveryClientForConfig(mgr.GetConfig())
		if err != nil {
			return fmt.Errorf("discovery client: %w", err)
		}
		prober = &cluster.LocalProber{Discovery: dc, Reader: c}
	}
	for _, r := range []struct {
		name string
		r    setup
	}{
		{iam.ControllerName, &iam.UserReconciler{Client: c}},
		{iam.MCPAccessPolicyControllerName, &iam.MCPAccessPolicyReconciler{Client: c}},
		{tenant.ControllerName, &tenant.WorkspaceReconciler{Client: c}},
		{tenant.ProjectControllerName, &tenant.ProjectReconciler{Client: c, AgentNamespace: opts.AgentNamespace}},
		{cluster.ControllerName, &cluster.ClusterReconciler{Client: c, Prober: prober}},
		{registration.ControllerName, &registration.EnrollmentReconciler{Client: c}},
		{extension.ControllerName, &extension.InstallationReconciler{Client: c}},
		{delivery.ControllerName, &delivery.BundleReconciler{Client: c}},
		{ops.ControllerName, &ops.SupportBundleReconciler{Client: c}},
	} {
		if err := r.r.SetupWithManager(mgr); err != nil {
			return fmt.Errorf("setup controller %s: %w", r.name, err)
		}
	}
	// TODO(总体设计 4.6)：Installer 与 StorageVersionMigrator 的实现，见 internal/controllers/crds。
	if err := mgr.Add(&cluster.HubRegistration{
		Client: c, Name: opts.HubClusterName,
		ImpersonationMode: clusterv1alpha1.ImpersonationMode(opts.HubImpersonationMode),
	}); err != nil {
		return fmt.Errorf("add hub registration: %w", err)
	}
	if err := mgr.Add(&crds.Runnable{}); err != nil {
		return fmt.Errorf("add %s: %w", crds.Name, err)
	}
	return nil
}
