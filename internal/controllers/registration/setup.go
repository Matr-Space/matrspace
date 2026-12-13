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
	"fmt"
	"os"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/selection"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/source"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/controllers"
	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/rbac/names"
	"matrspace.com/matrspace/internal/registration/token"
)

// Options 是注册控制器的配置。
type Options struct {
	// PlatformNamespace 是内核命名空间（matr-pki-public 所在的命名空间）。
	PlatformNamespace string
	// AgentCertificateValidity 是平台级的 agent 证书有效期，7–90 天，默认 30 天（RFC 0002 §4.4）。
	AgentCertificateValidity time.Duration
	// MaxConcurrentReconciles 是 Enrollment 控制器的工作协程数。
	MaxConcurrentReconciles int
	// PublishInterval 是 matr-pki-public 的轮询间隔。
	PublishInterval time.Duration
	// GatewayCertCheckInterval 是隧道客户端证书两次检查之间的最长间隔。
	GatewayCertCheckInterval time.Duration
	// KubeSystemUIDs 读自建集群的 kube-system UID；为空时自建集群不自动批准。
	KubeSystemUIDs KubeSystemUIDReader
	// UnauthenticatedDenialRetention 是没通过凭据核对就被拒的 Enrollment 的保留时长（默认
	// UnauthenticatedDenialRetention，一分钟），不超过 EnrollmentRetention。没有命令行参数，只有测试改它。
	UnauthenticatedDenialRetention time.Duration
}

// DefaultOptions 返回默认配置。内核命名空间取环境变量 POD_NAMESPACE（chart 注入），没有时用 matr-platform。
//
// 平台级有效期的默认值是 30 天；matr-controller-manager 经参数 --agent-certificate-validity
// （internal/controllers.Options.AgentCertificateValidity）改它，登记表里的 SetupFunc 把参数的值带进来（options）。
func DefaultOptions() Options {
	ns := os.Getenv("POD_NAMESPACE")
	if ns == "" {
		ns = names.PlatformNamespace
	}
	return Options{
		PlatformNamespace:        ns,
		AgentCertificateValidity: pki.DefaultAgentValidity,
		MaxConcurrentReconciles:  4,
		PublishInterval:          30 * time.Second,
		GatewayCertCheckInterval: time.Hour,

		UnauthenticatedDenialRetention: UnauthenticatedDenialRetention,
	}
}

// Validate 核对配置。
func (o Options) Validate() error {
	switch {
	case o.PlatformNamespace == "":
		return fmt.Errorf("platform namespace is empty")
	case o.AgentCertificateValidity < pki.MinAgentValidity || o.AgentCertificateValidity > pki.MaxAgentValidity:
		return fmt.Errorf("agent certificate validity %s is outside [%s, %s]", o.AgentCertificateValidity, pki.MinAgentValidity, pki.MaxAgentValidity)
	case o.MaxConcurrentReconciles < 0:
		return fmt.Errorf("max concurrent reconciles must not be negative")
	case o.UnauthenticatedDenialRetention <= 0 || o.UnauthenticatedDenialRetention > EnrollmentRetention:
		return fmt.Errorf("unauthenticated denial retention %s is outside (0, %s]", o.UnauthenticatedDenialRetention, EnrollmentRetention)
	}
	return nil
}

// KubeSystemUIDSource 由 Manager 构造 KubeSystemUIDReader（自建集群经连接 (1) 读 kube-system UID，计划 P3.3）。
type KubeSystemUIDSource func(mgr ctrl.Manager) (KubeSystemUIDReader, error)

var (
	uidSourceMu sync.Mutex
	uidSource   KubeSystemUIDSource
)

// RegisterKubeSystemUIDSource 登记自建集群的 kube-system UID 读取方，只在 init() 里调用、至多一次（重复登记是编程
// 错误，panic）。实现放在自建集群的包里（多集群规格 MC-14），本包不引用它，加它不用改这里的文件。
func RegisterKubeSystemUIDSource(s KubeSystemUIDSource) {
	uidSourceMu.Lock()
	defer uidSourceMu.Unlock()
	if s == nil || uidSource != nil {
		panic("registration: RegisterKubeSystemUIDSource called with nil or twice")
	}
	uidSource = s
}

// 本包在登记表（internal/controllers/registry.go）里只占一个名字：Enrollment 控制器、令牌控制器、公开 PKI 的发布与
// 隧道客户端证书的轮换同属注册控制器，一起注册（与集群控制器连带注册 hub 纪元的初始化同一做法）。
func init() {
	controllers.Register(ControllerName, func(mgr ctrl.Manager, co controllers.Options) error {
		o, err := options(mgr, co)
		if err != nil {
			return err
		}
		return Setup(mgr, o)
	})
}

// Setup 把注册控制器的四个部分注册到 mgr。
func Setup(mgr ctrl.Manager, o Options) error {
	if err := SetupEnrollmentReconciler(mgr, o); err != nil {
		return err
	}
	if err := SetupTokenReconciler(mgr); err != nil {
		return err
	}
	if err := mgr.Add(&PKIPublisher{
		Client: mgr.GetClient(), APIReader: mgr.GetAPIReader(),
		Namespace: o.PlatformNamespace, Interval: o.PublishInterval,
	}); err != nil {
		return err
	}
	return mgr.Add(&GatewayCertRotator{
		Client: mgr.GetClient(), APIReader: mgr.GetAPIReader(),
		Recorder: mgr.GetEventRecorder(FieldManager), Interval: o.GatewayCertCheckInterval,
	})
}

// options 返回登记表里的 SetupFunc 用的配置：默认配置，加上 matr-controller-manager 的参数里归注册控制器的部分
// （平台级的 agent 证书有效期）与登记过的 kube-system UID 读取方。有效期越界时 Validate 报错，Manager 起不来：
// 参数写错不该悄悄退回默认值。
func options(mgr ctrl.Manager, co controllers.Options) (Options, error) {
	o := DefaultOptions()
	o.AgentCertificateValidity = co.AgentCertificateValidity
	uidSourceMu.Lock()
	s := uidSource
	uidSourceMu.Unlock()
	if s != nil {
		r, err := s(mgr)
		if err != nil {
			return Options{}, fmt.Errorf("kube-system UID reader: %w", err)
		}
		o.KubeSystemUIDs = r
	}
	return o, o.Validate()
}

// SetupEnrollmentReconciler 把 Enrollment 控制器注册到 mgr。
func SetupEnrollmentReconciler(mgr ctrl.Manager, o Options) error {
	r, err := newEnrollmentReconciler(mgr, o)
	if err != nil {
		return err
	}
	return r.SetupWithManager(mgr)
}

// newEnrollmentReconciler 按 o 构造 Enrollment 控制器（核对过 o）。
func newEnrollmentReconciler(mgr ctrl.Manager, o Options) (*EnrollmentReconciler, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	return &EnrollmentReconciler{
		Client:                   mgr.GetClient(),
		APIReader:                mgr.GetAPIReader(),
		Recorder:                 mgr.GetEventRecorder(FieldManager),
		AgentCertificateValidity: o.AgentCertificateValidity,
		KubeSystemUIDs:           o.KubeSystemUIDs,
		MaxConcurrentReconciles:  o.MaxConcurrentReconciles,

		UnauthenticatedDenialRetention: o.UnauthenticatedDenialRetention,
	}, nil
}

// SetupTokenReconciler 把令牌控制器注册到 mgr。令牌 Secret 经一个只缓存 matr-registration、只看 join 与恢复令牌的
// informer 读：注册控制器在这个命名空间里有 Secret 的 list/watch，在别处没有；Manager 的默认缓存按对象类型建全集群的
// informer，用它 watch Secret 会因权限不足而起不来，也会把别处的 Secret 读进内存。
func SetupTokenReconciler(mgr ctrl.Manager) error {
	kinds, err := labels.NewRequirement(token.LabelKind, selection.In, []string{string(token.KindJoin), string(token.KindRecovery)})
	if err != nil {
		return err
	}
	tokens, err := cache.New(mgr.GetConfig(), cache.Options{
		HTTPClient:        mgr.GetHTTPClient(),
		Scheme:            mgr.GetScheme(),
		Mapper:            mgr.GetRESTMapper(),
		DefaultNamespaces: map[string]cache.Config{names.RegistrationNamespace: {}},
		ByObject: map[client.Object]cache.ByObject{
			&corev1.Secret{}: {Label: labels.NewSelector().Add(*kinds)},
		},
	})
	if err != nil {
		return fmt.Errorf("token cache: %w", err)
	}
	if err := mgr.Add(tokens); err != nil {
		return err
	}
	r := &TokenReconciler{Client: mgr.GetClient(), Tokens: tokens, APIReader: mgr.GetAPIReader()}
	return ctrl.NewControllerManagedBy(mgr).
		Named(TokenControllerName).
		WatchesRawSource(source.Kind(tokens, &corev1.Secret{}, &handler.TypedEnqueueRequestForObject[*corev1.Secret]{})).
		Watches(&clusterv1alpha1.Cluster{}, handler.EnqueueRequestsFromMapFunc(r.clusterTokens), builder.WithPredicates(clusterChanged)).
		Complete(r)
}
