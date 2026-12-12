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
	"fmt"
	"os"

	"k8s.io/client-go/discovery"
	ctrl "sigs.k8s.io/controller-runtime"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/controllers"
	"matrspace.com/matrspace/internal/rbac/names"
)

// HubRegistrationName 是 HubRegistration 在登记表里的名字，也是它的日志名。
const HubRegistrationName = "hub-registration"

// 本包的控制器与 hub 自注册任务在这里登记到 matr-controller-manager 的登记表
// （internal/controllers/registry.go）。
func init() {
	controllers.Register(ControllerName, setupClusterReconciler)
	controllers.Register(HubRegistrationName, func(mgr ctrl.Manager, opts controllers.Options) error {
		return mgr.Add(&HubRegistration{
			Client: mgr.GetClient(), Name: opts.HubClusterName,
			ImpersonationMode: clusterv1alpha1.ImpersonationMode(opts.HubImpersonationMode),
		})
	})
}

// setupClusterReconciler 注册集群控制器与 hub 纪元的初始化任务（后者随本控制器登记，不另占登记表的名字）。
// 经 discovery 探测 controller-manager 所在的集群（即 hub）；Manager 没有 rest 配置时不探测。内核命名空间取
// 环境变量 POD_NAMESPACE（chart 注入），没有时用 matr-platform。
func setupClusterReconciler(mgr ctrl.Manager, _ controllers.Options) error {
	var prober Prober
	if cfg := mgr.GetConfig(); cfg != nil {
		dc, err := discovery.NewDiscoveryClientForConfig(cfg)
		if err != nil {
			return fmt.Errorf("discovery client: %w", err)
		}
		prober = &LocalProber{Discovery: dc, Reader: mgr.GetClient()}
	}
	platformNS := os.Getenv("POD_NAMESPACE")
	if platformNS == "" {
		platformNS = names.PlatformNamespace
	}
	r := &ClusterReconciler{
		Client:            mgr.GetClient(),
		APIReader:         mgr.GetAPIReader(),
		PlatformNamespace: platformNS,
		Prober:            prober,
		Recorder:          mgr.GetEventRecorder(FieldManager),
	}
	if err := r.SetupWithManager(mgr); err != nil {
		return err
	}
	return mgr.Add(&HubEpochInitializer{Client: mgr.GetClient(), Reader: mgr.GetAPIReader()})
}
