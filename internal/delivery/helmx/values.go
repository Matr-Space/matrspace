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
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// 平台注入的 values 键（RFC 0003 §3.6；实现规格 X3 §6.5；决定 XK1、XK9、XK36）。
const (
	// ValuesKey 是平台块的顶层键：chart 的模板读 .Values.matrspace.*。
	ValuesKey = "matrspace"
	// GlobalKey 是 Helm 的 global 键。平台块同时写成 global.matrspace，子 chart 读不到父 chart 的顶层键，
	// 只读得到 global（决定 XK36）。
	GlobalKey = "global"
	// RegistryPullSecretName 是每个扩展命名空间里的镜像拉取凭据 Secret（决定 XK9）。
	RegistryPullSecretName = "matr-registry-pull"
	// imagesPath 是仓库前缀下放镜像的路径：镜像 <规范主机>/<路径>@<digest> 在仓库里是
	// <端点>/images/<规范主机>/<路径>（供应链 SC-8 的映射；RFC 0003 §3.6、§12.3 第 4 条）。
	imagesPath = "images"
)

// 平台块里的键。
const (
	keyImageRegistry    = "imageRegistry"
	keyImagePullSecrets = "imagePullSecrets"
	keyBundle           = "bundle"
	keyCluster          = "cluster"
	keyNamespace        = "namespace"
	keyPodSecurity      = "podSecurity"
)

// 平台 Cluster 的类型，写进 matrspace.cluster.type（与 api/cluster/v1alpha1 的 ClusterType 取值相同）。
const (
	ClusterTypeManaged   = "Managed"
	ClusterTypeSelfBuilt = "SelfBuilt"
	ClusterTypeHub       = "Hub"
)

// ErrReservedValues 表示用户给的 values（发布清单一行的 values、管理员覆盖、Bundle.spec.helm.values、
// hub extension install --set）里出现了平台保留的键 matrspace 或 global.matrspace（决定 XK36）。
var ErrReservedValues = errors.New("helmx: values must not set the platform keys matrspace or global.matrspace")

// ClusterFacts 是写进 matrspace.cluster 的集群事实。
type ClusterFacts struct {
	// Name 是平台 Cluster 的名字。
	Name string
	// ID 是不可变的集群 ID（Cluster.spec.clusterID）。
	ID string
	// Type 是 Managed、SelfBuilt 或 Hub。
	Type string
}

// ImageRegistry 返回仓库端点 host[:port]/<前缀> 对应的 matrspace.imageRegistry：<端点>/images（决定 XK1）。
// 端点为空时返回空串：chart 渲染出规范镜像名，只用于开发安装（bootstrap 在没有仓库的开发环境里）。
func ImageRegistry(endpoint string) string {
	endpoint = strings.TrimSuffix(endpoint, "/")
	if endpoint == "" {
		return ""
	}
	return endpoint + "/" + imagesPath
}

// PlatformValues 返回平台注入的 values：
//
//	matrspace:
//	  imageRegistry: <端点>/images
//	  imagePullSecrets: [{name: matr-registry-pull}]   # pullSecret 为假时是 []
//	  bundle: <扩展名>
//	  cluster: {name, id, type}
//	  namespace: {podSecurity: <级别>}
//	global:
//	  matrspace: <同上>
//
// endpoint 是仓库端点 host[:port]/<前缀>（不带 /images；成员集群取 Cluster.spec.registry.endpoint，Hub 与
// 自建集群取 matr-release 的 registryAddress/registryPrefix）；psa 为空时取 DefaultPodSecurity。结果只含
// map[string]any、[]any 与 string，json.Marshal 后对同样的输入逐字节相同，hub 渲染、bootstrap 与测试因此
// 可以直接比较字节。调用方用 WithPlatformValues 把它放在用户 values 之上，平台键不可被覆盖。
func PlatformValues(ext string, c ClusterFacts, endpoint string, pullSecret bool, psa string) map[string]any {
	if psa == "" {
		psa = DefaultPodSecurity
	}
	block := func() map[string]any {
		secrets := []any{}
		if pullSecret {
			secrets = append(secrets, map[string]any{"name": RegistryPullSecretName})
		}
		return map[string]any{
			keyImageRegistry:    ImageRegistry(endpoint),
			keyImagePullSecrets: secrets,
			keyBundle:           ext,
			keyCluster:          map[string]any{"name": c.Name, "id": c.ID, "type": c.Type},
			keyNamespace:        map[string]any{keyPodSecurity: psa},
		}
	}
	return map[string]any{
		ValuesKey: block(),
		GlobalKey: map[string]any{ValuesKey: block()},
	}
}

// CheckUserValues 检查用户给的 values 没有设平台保留的键（决定 XK36）。
func CheckUserValues(vals map[string]any) error {
	if _, ok := vals[ValuesKey]; ok {
		return fmt.Errorf("%w (found %q)", ErrReservedValues, ValuesKey)
	}
	if g, ok := vals[GlobalKey]; ok {
		gm, isMap := g.(map[string]any)
		if !isMap {
			return fmt.Errorf("helmx: values key %q must be an object", GlobalKey)
		}
		if _, ok := gm[ValuesKey]; ok {
			return fmt.Errorf("%w (found %s.%s)", ErrReservedValues, GlobalKey, ValuesKey)
		}
	}
	return nil
}

// WithPlatformValues 返回 user 的深拷贝，并把 platform（PlatformValues 的结果）里的 matrspace 与
// global.matrspace 放上去；user 的 global 里其余的键保留。user 先过 CheckUserValues。
func WithPlatformValues(user, platform map[string]any) (map[string]any, error) {
	if err := CheckUserValues(user); err != nil {
		return nil, err
	}
	out, ok := deepCopyValue(user).(map[string]any)
	if !ok || out == nil {
		out = map[string]any{}
	}
	block, ok := platform[ValuesKey].(map[string]any)
	if !ok {
		return nil, errors.New("helmx: platform values carry no matrspace block")
	}
	out[ValuesKey] = deepCopyValue(block)
	g, _ := out[GlobalKey].(map[string]any)
	if g == nil {
		g = map[string]any{}
	}
	g[ValuesKey] = deepCopyValue(block)
	out[GlobalKey] = g
	return out, nil
}

// Platform 是从一份完整 values 里读出的平台块（agent 与 hub 上的进程内 agent 在应用前核对它）。
type Platform struct {
	ImageRegistry string
	Bundle        string
	PodSecurity   string
	PullSecrets   []string
	Cluster       ClusterFacts
}

// ParsePlatform 读出并核对 values 里的平台块：matrspace 必须是对象，imageRegistry 与 bundle 是字符串，
// namespace.podSecurity 是三种级别之一；有 global.matrspace 时必须与 matrspace 相同（hub 两处写的是同一份，
// 不同就是 values 被改过）。
func ParsePlatform(vals map[string]any) (Platform, error) {
	block, ok := vals[ValuesKey].(map[string]any)
	if !ok {
		return Platform{}, fmt.Errorf("values carry no %q object", ValuesKey)
	}
	if g, ok := vals[GlobalKey]; ok {
		gm, isMap := g.(map[string]any)
		if !isMap {
			return Platform{}, fmt.Errorf("values key %q is not an object", GlobalKey)
		}
		if gb, ok := gm[ValuesKey]; ok && !reflect.DeepEqual(gb, block) {
			return Platform{}, fmt.Errorf("values %s.%s differs from %s", GlobalKey, ValuesKey, ValuesKey)
		}
	}
	var p Platform
	var err error
	if p.ImageRegistry, err = stringField(block, keyImageRegistry); err != nil {
		return Platform{}, err
	}
	if p.Bundle, err = stringField(block, keyBundle); err != nil {
		return Platform{}, err
	}
	ns, ok := block[keyNamespace].(map[string]any)
	if !ok {
		return Platform{}, fmt.Errorf("values %s.%s is not an object", ValuesKey, keyNamespace)
	}
	if p.PodSecurity, err = stringField(ns, keyPodSecurity); err != nil {
		return Platform{}, err
	}
	if !ValidPodSecurity(p.PodSecurity) {
		return Platform{}, fmt.Errorf("values %s.%s.%s is %q, not restricted, baseline or privileged", ValuesKey, keyNamespace, keyPodSecurity, p.PodSecurity)
	}
	if c, ok := block[keyCluster].(map[string]any); ok {
		p.Cluster.Name, _ = c["name"].(string)
		p.Cluster.ID, _ = c["id"].(string)
		p.Cluster.Type, _ = c["type"].(string)
	}
	if ps, ok := block[keyImagePullSecrets].([]any); ok {
		for _, s := range ps {
			m, _ := s.(map[string]any)
			if n, _ := m["name"].(string); n != "" {
				p.PullSecrets = append(p.PullSecrets, n)
			}
		}
	}
	return p, nil
}

func stringField(m map[string]any, key string) (string, error) {
	v, ok := m[key]
	if !ok {
		return "", fmt.Errorf("values %s.%s is missing", ValuesKey, key)
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("values %s.%s is not a string", ValuesKey, key)
	}
	return s, nil
}

// deepCopyValue 深拷贝 JSON 形态的值（map[string]any、[]any 与标量）。
func deepCopyValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			out[k] = deepCopyValue(e)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = deepCopyValue(e)
		}
		return out
	default:
		return v
	}
}
