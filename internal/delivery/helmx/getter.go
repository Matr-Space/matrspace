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

package helmx

import (
	"sync"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"matrspace.com/matrspace/internal/version"
)

// 客户端限速（实现规格 X3 §7.4）：一次 Helm 动作在短时间里要 GET 与 apply chart 的全部对象。
const (
	getterQPS   = 20
	getterBurst = 40
)

// restGetter 实现 genericclioptions.RESTClientGetter，供 action.Configuration.Init 使用。
//
// 每个 Helm 动作新建一个：发现信息只缓存在这一个实例里，前一步 ApplyCRDs 新装的 CRD 因此一定能被这一次
// 动作的 RESTMapper 找到（实现规格 X3 §7.4）。rest.Config 来自调用方（agent 是 matr-installer 的令牌，
// bootstrap 是 hub 管理员的 kubeconfig），不读 KUBECONFIG 等环境变量。
type restGetter struct {
	cfg       *rest.Config
	namespace string

	once   sync.Once
	disc   discovery.CachedDiscoveryInterface
	mapper meta.RESTMapper
	err    error
}

var _ genericclioptions.RESTClientGetter = (*restGetter)(nil)

func newRESTGetter(cfg *rest.Config, namespace, userAgent string) *restGetter {
	c := rest.CopyConfig(cfg)
	c.QPS, c.Burst = getterQPS, getterBurst
	if userAgent == "" {
		userAgent = "matrspace/" + version.Get().GitVersion + " helmx"
	}
	c.UserAgent = userAgent
	return &restGetter{cfg: c, namespace: namespace}
}

// ToRESTConfig 实现 RESTClientGetter。每次返回副本：Helm 与 kubectl 的工厂会改它（例如 GroupVersion）。
func (g *restGetter) ToRESTConfig() (*rest.Config, error) { return rest.CopyConfig(g.cfg), nil }

// ToDiscoveryClient 实现 RESTClientGetter。
func (g *restGetter) ToDiscoveryClient() (discovery.CachedDiscoveryInterface, error) {
	g.init()
	return g.disc, g.err
}

// ToRESTMapper 实现 RESTClientGetter。
func (g *restGetter) ToRESTMapper() (meta.RESTMapper, error) {
	g.init()
	return g.mapper, g.err
}

// ToRawKubeConfigLoader 实现 RESTClientGetter。Helm 只用它取默认命名空间（release 命名空间）。
func (g *restGetter) ToRawKubeConfigLoader() clientcmd.ClientConfig { return namespaceConfig{g} }

func (g *restGetter) init() {
	g.once.Do(func() {
		dc, err := discovery.NewDiscoveryClientForConfig(rest.CopyConfig(g.cfg))
		if err != nil {
			g.err = err
			return
		}
		g.disc = memory.NewMemCacheClient(dc)
		g.mapper = restmapper.NewDeferredDiscoveryRESTMapper(g.disc)
	})
}

// namespaceConfig 是只给出命名空间与 rest.Config 的 clientcmd.ClientConfig，不读任何 kubeconfig 文件。
type namespaceConfig struct{ g *restGetter }

func (n namespaceConfig) RawConfig() (clientcmdapi.Config, error) {
	cfg := clientcmdapi.NewConfig()
	ctx := clientcmdapi.NewContext()
	ctx.Namespace = n.g.namespace
	cfg.Contexts["matrspace"] = ctx
	cfg.CurrentContext = "matrspace"
	return *cfg, nil
}

func (n namespaceConfig) ClientConfig() (*rest.Config, error) { return n.g.ToRESTConfig() }

func (n namespaceConfig) Namespace() (string, bool, error) { return n.g.namespace, false, nil }

// ConfigAccess 实现 clientcmd.ClientConfig。没有可写的 kubeconfig；Helm 与 kubectl 的工厂在安装、升级、
// 卸载路径上都不调用它。
func (n namespaceConfig) ConfigAccess() clientcmd.ConfigAccess { return nil }
