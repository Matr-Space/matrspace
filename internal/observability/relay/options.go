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

package relay

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	// WritePath 是中继唯一的路径：Prometheus 远程写入的惯用路径，vmagent 的 -remoteWrite.url 指向它。
	WritePath = "/api/v1/write"

	// DefaultBindAddress 是中继的默认监听地址：agent 与网关都是 :9440（计划 §12.2.3 的端口表）。
	DefaultBindAddress = ":9440"
	// Disabled 作为监听地址时表示不起中继；空串同义。与 internal/health 的地址约定一致。
	Disabled = "0"

	// DefaultAudience 是 vmagent 的投射令牌必须带的受众（计划 §12.2.3）。charts/observability-cluster 的
	// 投射卷用同一个值。
	DefaultAudience = "matrspace.com/metrics-relay"

	// DefaultMaxBodyBytes 是请求体（压缩后）的上限，与写入代理和机器端点的 4 MiB 一致（计划 XK13）。
	DefaultMaxBodyBytes int64 = 4 << 20
	// DefaultMaxInFlight 是同时转发的请求数上限，超出回 429。一个集群只有一个 vmagent，每 10 秒一批，
	// 4 个足够；它同时给内存定了上限（MaxInFlight × MaxBodyBytes）。
	DefaultMaxInFlight = 4

	// CollectorServiceAccountName 是 vmagent 的 ServiceAccount（charts/observability-cluster，计划
	// §12.2.3 的 X2 身份）。
	CollectorServiceAccountName = "observability-cluster-vmagent"
	// MemberCollectorNamespace 是成员集群上 vmagent 所在的命名空间（决定 OB-7）。
	MemberCollectorNamespace = "matr-ext-observability"
	// HubCollectorNamespace 是 hub 集群上 vmagent 所在的命名空间：hub 侧的 matr-ext-observability 已经
	// 是后端，hub 集群自己的成员侧加 -cluster 后缀（RFC 0003 §5.12，决定 OB-7）。
	HubCollectorNamespace = "matr-ext-observability-cluster"
	// DefaultMemberAllowedServiceAccount 是 agent 里中继默认放行的 ServiceAccount。
	DefaultMemberAllowedServiceAccount = MemberCollectorNamespace + "/" + CollectorServiceAccountName
	// DefaultHubAllowedServiceAccount 是网关里中继默认放行的 ServiceAccount。
	DefaultHubAllowedServiceAccount = HubCollectorNamespace + "/" + CollectorServiceAccountName
)

// Options 是中继的配置。前三项有命令行参数（BindFlags），网关与 agent 用同样的参数名；后两项只取默认值，
// 为 0 时 NewServer 填上默认值。
type Options struct {
	// BindAddress 是监听地址（--metrics-relay-bind-address）；空串或 "0" 表示不起中继。
	BindAddress string
	// AllowedSA 是唯一放行的 ServiceAccount，写成 "<命名空间>/<名字>"（--metrics-relay-allowed-serviceaccount）。
	AllowedSA string
	// Audience 是令牌必须带的受众（--metrics-relay-audience）。
	Audience string
	// MaxBodyBytes 是请求体的上限，超出回 413。
	MaxBodyBytes int64
	// MaxInFlight 是同时转发的请求数上限，超出回 429。
	MaxInFlight int
}

// DefaultMemberOptions 返回 agent 里中继的默认配置：默认开启，放行 matr-ext-observability 里的 vmagent。
// 默认开启，所以 agent 的 Deployment 不用改（规格 X2 §4.8）。
func DefaultMemberOptions() Options {
	return defaultOptions(DefaultMemberAllowedServiceAccount)
}

// DefaultHubOptions 返回网关里中继的默认配置：放行 matr-ext-observability-cluster 里的 vmagent。网关只在
// 开启可观测时起中继（规格 X2 §4.7）。
func DefaultHubOptions() Options {
	return defaultOptions(DefaultHubAllowedServiceAccount)
}

func defaultOptions(sa string) Options {
	return Options{
		BindAddress:  DefaultBindAddress,
		AllowedSA:    sa,
		Audience:     DefaultAudience,
		MaxBodyBytes: DefaultMaxBodyBytes,
		MaxInFlight:  DefaultMaxInFlight,
	}
}

// BindFlags 把三项配置绑定到命令行参数，默认值取 o 当前的值。
func (o *Options) BindFlags(fs *flag.FlagSet) {
	fs.StringVar(&o.BindAddress, "metrics-relay-bind-address", o.BindAddress,
		`指标中继的监听地址（明文 HTTP，只收 POST `+WritePath+`）；空或 "0" 表示不起中继`)
	fs.StringVar(&o.AllowedSA, "metrics-relay-allowed-serviceaccount", o.AllowedSA,
		"指标中继唯一放行的 ServiceAccount（<命名空间>/<名字>），令牌须绑定 Pod")
	fs.StringVar(&o.Audience, "metrics-relay-audience", o.Audience,
		"指标中继要求令牌带的受众")
}

// Enabled 报告是否起中继。
func (o Options) Enabled() bool {
	return o.BindAddress != "" && o.BindAddress != Disabled
}

// Validate 检查配置。不起中继时不检查其余各项。
func (o Options) Validate() error {
	if !o.Enabled() {
		return nil
	}
	var errs []error
	if _, port, err := net.SplitHostPort(o.BindAddress); err != nil {
		errs = append(errs, fmt.Errorf("--metrics-relay-bind-address: %w", err))
	} else if n, err := strconv.ParseUint(port, 10, 16); err != nil || (n == 0 && port != "0") {
		errs = append(errs, fmt.Errorf("--metrics-relay-bind-address: invalid port %q", port))
	}
	if err := o.validateAccess(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// validateAccess 检查监听地址以外的各项（Server.Serve 用别人给的监听，不看地址）。
func (o Options) validateAccess() error {
	var errs []error
	if _, _, err := ParseServiceAccount(o.AllowedSA); err != nil {
		errs = append(errs, fmt.Errorf("--metrics-relay-allowed-serviceaccount: %w", err))
	}
	if o.Audience == "" || strings.TrimSpace(o.Audience) != o.Audience {
		errs = append(errs, fmt.Errorf("--metrics-relay-audience must be non-empty without surrounding spaces, got %q", o.Audience))
	}
	if o.MaxBodyBytes < 0 {
		errs = append(errs, fmt.Errorf("relay MaxBodyBytes must not be negative, got %d", o.MaxBodyBytes))
	}
	if o.MaxInFlight < 0 {
		errs = append(errs, fmt.Errorf("relay MaxInFlight must not be negative, got %d", o.MaxInFlight))
	}
	return errors.Join(errs...)
}

// ParseServiceAccount 把 "<命名空间>/<名字>" 拆开并检查两半：命名空间是 DNS-1123 标签，名字是 DNS-1123
// 子域名（与 apiserver 对这两种对象名字的校验一致）。
func ParseServiceAccount(s string) (namespace, name string, err error) {
	namespace, name, ok := strings.Cut(s, "/")
	if !ok || strings.Contains(name, "/") {
		return "", "", fmt.Errorf("want <namespace>/<name>, got %q", s)
	}
	if msgs := validation.IsDNS1123Label(namespace); len(msgs) > 0 {
		return "", "", fmt.Errorf("namespace %q: %s", namespace, strings.Join(msgs, "; "))
	}
	if msgs := validation.IsDNS1123Subdomain(name); len(msgs) > 0 {
		return "", "", fmt.Errorf("name %q: %s", name, strings.Join(msgs, "; "))
	}
	return namespace, name, nil
}

// serviceAccountUsername 是 ServiceAccount 在 TokenReview 结果里的用户名。
func serviceAccountUsername(namespace, name string) string {
	return "system:serviceaccount:" + namespace + ":" + name
}
