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

// Package controllers 放已有主机 provider 的控制器：Host、HostCluster、HostMachine、HostRemediation
// 等。它们随集群生命周期系统扩展 cluster-lifecycle 部署在 hub 的 matr-ext-cluster-lifecycle 命名空间，
// 不在内核的 matr-controller-manager 里（RFC 0004 §17.7）。
//
// 设计依据：总体设计 3.2（交付形态“系统扩展”）、4.5；RFC 0004 §4（资源模型）、§5（主机身份与入网）、
// §11（同机重置重入）、§14（节点故障处置）、§17.7（系统扩展的组成）。
//
// 本 provider 按验证 1 的结论自研，不复用 k0smotron RemoteMachine（RFC 0004 §3）。
package controllers

import (
	"flag"
	"fmt"

	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"matrspace.com/matrspace/providers/host/scheme"
)

const (
	// DefaultLeaderElectionID 是已有主机 provider 选主所用 Lease 的名字。
	DefaultLeaderElectionID = "matr-host-provider"
	// DefaultMetricsBindAddress 是指标的默认监听地址：HTTPS，带认证与授权。
	DefaultMetricsBindAddress = ":8443"
	// DefaultHealthProbeBindAddress 是 /healthz 与 /readyz 的默认监听地址。
	DefaultHealthProbeBindAddress = ":8081"
)

// Options 是已有主机 provider 的 Manager 配置，与 matr-controller-manager 的参数同名。
// 端口默认值在本包声明，不依赖内核的包（provider 属于系统扩展，RFC 0004 §17.7）。
type Options struct {
	// MetricsBindAddress 是指标的监听地址，默认 :8443；"0" 表示不监听。
	MetricsBindAddress string
	// HealthProbeBindAddress 是 /healthz 与 /readyz 的监听地址，默认 :8081；"0" 表示不监听。
	HealthProbeBindAddress string
	// LeaderElection 为真时多副本之间选主。
	LeaderElection bool
	// LeaderElectionID 是选主 Lease 的名字。
	LeaderElectionID string
	// LeaderElectionNamespace 是选主 Lease 所在的命名空间；为空时在集群内取本 Pod 的命名空间。
	LeaderElectionNamespace string
}

// DefaultOptions 返回默认配置。
func DefaultOptions() Options {
	return Options{
		MetricsBindAddress:     DefaultMetricsBindAddress,
		HealthProbeBindAddress: DefaultHealthProbeBindAddress,
		LeaderElectionID:       DefaultLeaderElectionID,
	}
}

// BindFlags 把配置绑定到命令行参数。
func (o *Options) BindFlags(fs *flag.FlagSet) {
	fs.StringVar(&o.MetricsBindAddress, "metrics-bind-address", o.MetricsBindAddress, `指标的监听地址（HTTPS，带认证与授权）；"0" 表示不监听`)
	fs.StringVar(&o.HealthProbeBindAddress, "health-probe-bind-address", o.HealthProbeBindAddress, `/healthz 与 /readyz 的监听地址；"0" 表示不监听`)
	fs.BoolVar(&o.LeaderElection, "leader-elect", o.LeaderElection, "多副本之间选主，只有持有者运行控制器")
	fs.StringVar(&o.LeaderElectionID, "leader-election-id", o.LeaderElectionID, "选主 Lease 的名字")
	fs.StringVar(&o.LeaderElectionNamespace, "leader-election-namespace", o.LeaderElectionNamespace, "选主 Lease 所在的命名空间；为空时在集群内取本 Pod 的命名空间")
}

// 指标端点经 TokenReview 认证、SubjectAccessReview 授权（controller-runtime 的 metrics filters）。
// +kubebuilder:rbac:groups=authentication.k8s.io,resources=tokenreviews,verbs=create
// +kubebuilder:rbac:groups=authorization.k8s.io,resources=subjectaccessreviews,verbs=create

// NewManager 构造已有主机 provider 的 Manager。Scheme 只注册 provider 自己要用的组
// （providers/host/scheme）。
//
// 指标端点是 HTTPS，带认证与授权；证书没有指定时由 controller-runtime 生成自签证书。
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
		HealthProbeBindAddress:        opts.HealthProbeBindAddress,
		LeaderElection:                opts.LeaderElection,
		LeaderElectionID:              opts.LeaderElectionID,
		LeaderElectionNamespace:       opts.LeaderElectionNamespace,
		LeaderElectionReleaseOnCancel: true,
	})
	if err != nil {
		return nil, fmt.Errorf("create manager: %w", err)
	}
	if err := mgr.AddHealthzCheck("ping", healthz.Ping); err != nil {
		return nil, err
	}
	if err := mgr.AddReadyzCheck("ping", healthz.Ping); err != nil {
		return nil, err
	}
	if err := SetupReconcilers(mgr); err != nil {
		return nil, err
	}
	return mgr, nil
}

// SetupReconcilers 把本 provider 的控制器注册到 Manager。
//
// TODO(RFC 0004 §4.4、§5.5)：HostPool、HostAction、HostTask 的控制器。
// TODO(RFC 0004 §12、§13、§14.3、§17.7)：UpgradePlan、NodeMaintenance、EtcdBackupPolicy、EtcdRestore
// 的控制器也在本系统扩展里（CRD 由内核安装，§21），以及 hub 侧准入策略（§5.6）。
func SetupReconcilers(mgr ctrl.Manager) error {
	type setup interface {
		SetupWithManager(ctrl.Manager) error
	}
	for name, r := range map[string]setup{
		HostControllerName:            &HostReconciler{Client: mgr.GetClient()},
		HostClusterControllerName:     &HostClusterReconciler{Client: mgr.GetClient()},
		HostMachineControllerName:     &HostMachineReconciler{Client: mgr.GetClient()},
		HostRemediationControllerName: &HostRemediationReconciler{Client: mgr.GetClient()},
	} {
		if err := r.SetupWithManager(mgr); err != nil {
			return fmt.Errorf("setup controller %s: %w", name, err)
		}
	}
	return nil
}
