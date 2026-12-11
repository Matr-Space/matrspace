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

package requestinfo

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/net/http/httpguts"
	"k8s.io/apimachinery/pkg/api/validate/content"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apiserver/pkg/endpoints/request"

	"matrspace.com/matrspace/internal/assertion"
)

// factory 与 kube-apiserver 的默认配置相同（k8s.io/apiserver/pkg/server.NewRequestInfoResolver，
// LegacyAPIGroupPrefixes 只有 /api）。字段类型是已弃用的 sets.String，所以用底层的 map 字面量赋值。
var factory = &request.RequestInfoFactory{
	APIPrefixes:          map[string]sets.Empty{"api": {}, "apis": {}},
	GrouplessAPIPrefixes: map[string]sets.Empty{"api": {}},
}

// ErrInvalidTarget 表示请求目标不是 origin-form（以 / 开头的路径加可选的查询串）。
var ErrInvalidTarget = errors.New("requestinfo: invalid request target")

// ErrUnsupportedUpgrade 表示升级请求不是 pods 的 exec、attach 或 portforward（其余升级一律拒绝，
// 包括 h2c、proxy 子资源与经 WebSocket 的 watch）。调用方返回 400。
var ErrUnsupportedUpgrade = errors.New("upgrade is only supported for pods/exec, pods/attach and pods/portforward")

// Parse 按 kube-apiserver 的默认规则解析请求目标：去掉 /clusters/<名> 或 /k8s 前缀之后、带查询串的
// 原始字节，与 apiserver 收到的请求行里的目标相同。
//
// 目标不是 origin-form 时返回 ErrInvalidTarget 与 nil。RequestInfoFactory 本身报错时（例如
// /api/v1/watch 这样以特殊动词结尾的路径）与它一样返回出错前已解析出的部分和错误。kube-apiserver
// 对这样的请求回 500，调用方按 400 处理即可。
func Parse(method, target string) (*request.RequestInfo, error) {
	u, err := parseTarget(target)
	if err != nil {
		return nil, err
	}
	return parseURL(method, u)
}

func parseTarget(target string) (*url.URL, error) {
	if !strings.HasPrefix(target, "/") {
		return nil, fmt.Errorf("%w: %q", ErrInvalidTarget, target)
	}
	// 与 net/http 服务端解析请求行相同（http.ReadRequest 用 url.ParseRequestURI）：
	// 以 // 开头的目标仍是路径，不会被当成主机。
	u, err := url.ParseRequestURI(target)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidTarget, err)
	}
	return u, nil
}

func parseURL(method string, u *url.URL) (*request.RequestInfo, error) {
	info, err := factory.NewRequestInfo(&http.Request{Method: method, URL: u})
	if err != nil {
		return info, fmt.Errorf("requestinfo: %w", err)
	}
	return info, nil
}

// ConnKind 是请求的连接类别（RFC 0001 §6.9；长连接规格 §3.3）。
type ConnKind uint8

const (
	// Normal 是普通请求：断言不带 cmax，不登记长连接。
	Normal ConnKind = iota
	// Stream 是 watch 与跟随的日志：到期正常结束响应体（决定 K-86）。
	Stream
	// Upgrade 是 exec、attach 与端口转发：101 之后双向拷贝。
	Upgrade
)

// String 返回类别名，供日志与指标标签用。
func (k ConnKind) String() string {
	switch k {
	case Normal:
		return "normal"
	case Stream:
		return "stream"
	case Upgrade:
		return "upgrade"
	}
	return fmt.Sprintf("ConnKind(%d)", uint8(k))
}

// Protocol 是升级请求的协议，取值与 Upgrade 请求头比较时不区分大小写。
type Protocol string

const (
	// WebSocket 是 kubectl 1.37 默认的协议（v5.channel.k8s.io 等子协议）。
	WebSocket Protocol = "websocket"
	// SPDY 是回落的协议。
	SPDY Protocol = "SPDY/3.1"
)

// 升级与流涉及的子资源。
const (
	SubresourceExec        = "exec"
	SubresourceAttach      = "attach"
	SubresourcePortForward = "portforward"
	SubresourceLog         = "log"
)

// Classification 是 Classify 的结果。
type Classification struct {
	Kind ConnKind
	Info *request.RequestInfo
	// Protocol 只在 Upgrade 时非空。
	Protocol Protocol
	// Subresource 在 Upgrade 时是 exec、attach 或 portforward；跟随的日志是 log；watch 为空。
	Subresource string
	// TTY 是 exec、attach 的 tty 参数（终端空闲超时只对它为真的会话生效，决定 K-84）。
	TTY bool
}

// IsUpgrade 报告请求是否要求升级协议：Connection 含令牌 upgrade（不区分大小写）且 Upgrade 非空。
// 与 httputil.ReverseProxy 判定升级的规则相同，所以这里不算升级的请求，ReverseProxy 也会删掉它的
// Upgrade 头、按普通请求转发。
func IsUpgrade(h http.Header) bool {
	return httpguts.HeaderValuesContainsToken(h["Connection"], "upgrade") && h.Get("Upgrade") != ""
}

// Classify 解析请求目标并分类（长连接规格 §3.3）：
//
//   - Upgrade：IsUpgrade 为真，Upgrade 头是 websocket 或 SPDY/3.1，方法 GET 或 POST，目标恰为
//     /api/v1/namespaces/<ns>/pods/<名>/{exec,attach,portforward}（路径没有非规范的百分号编码，
//     命名空间与名字是合法的路径段）。其余升级返回 ErrUnsupportedUpgrade。
//   - Stream：不是升级，RequestInfo 的动词是 watch（含 ?watch=1 与旧式 /watch/ 路径），或是
//     pods/log 且 follow 为真。
//   - Normal：其余。
//
// 出错时 Classification 的 Info 是已解析出的部分（可能为 nil），Kind 为 Normal，调用方不应使用。
func Classify(method, target string, h http.Header) (Classification, error) {
	u, err := parseTarget(target)
	if err != nil {
		return Classification{}, err
	}
	info, err := parseURL(method, u)
	if err != nil {
		return Classification{Info: info}, err
	}
	c := Classification{Kind: Normal, Info: info}
	if IsUpgrade(h) {
		return classifyUpgrade(c, method, u, h.Get("Upgrade"))
	}
	switch {
	case info.Verb == "watch":
		c.Kind = Stream
	case isCorePodsSubresource(info, SubresourceLog) && queryBool(u.Query(), "follow"):
		c.Kind = Stream
		c.Subresource = SubresourceLog
	}
	return c, nil
}

func classifyUpgrade(c Classification, method string, u *url.URL, upgrade string) (Classification, error) {
	unsupported := Classification{Info: c.Info}
	switch {
	case strings.EqualFold(upgrade, string(WebSocket)):
		c.Protocol = WebSocket
	case strings.EqualFold(upgrade, string(SPDY)):
		c.Protocol = SPDY
	default:
		return unsupported, ErrUnsupportedUpgrade
	}
	if method != http.MethodGet && method != http.MethodPost {
		return unsupported, ErrUnsupportedUpgrade
	}
	info := c.Info
	sub := info.Subresource
	if sub != SubresourceExec && sub != SubresourceAttach && sub != SubresourcePortForward {
		return unsupported, ErrUnsupportedUpgrade
	}
	// 只认规范的形态：恰好 pods/<名>/<子资源> 三段，没有多余的路径段，没有非规范的百分号编码
	// （u.RawPath 只在原始路径不是 Path 的默认编码时才非空，例如 x%2Fexec），命名空间与名字是合法的
	// 路径段（不是 . 或 ..，不含 / 与 %）。kubectl 与控制台发出的请求都满足；任何别的写法都可能被
	// 下游另作解释，所以一律拒绝。
	if !isCorePodsSubresource(info, sub) || info.APIVersion != "v1" || len(info.Parts) != 3 ||
		u.RawPath != "" || info.Namespace == "" || info.Name == "" ||
		len(content.IsPathSegmentName(info.Namespace)) != 0 || len(content.IsPathSegmentName(info.Name)) != 0 {
		return unsupported, ErrUnsupportedUpgrade
	}
	c.Kind = Upgrade
	c.Subresource = sub
	if sub == SubresourceExec || sub == SubresourceAttach {
		c.TTY = queryBool(u.Query(), "tty")
	}
	return c, nil
}

// isCorePodsSubresource 报告请求是否是核心组（/api 前缀）pods 的子资源 sub。
func isCorePodsSubresource(info *request.RequestInfo, sub string) bool {
	return info.IsResourceRequest && info.APIPrefix == "api" && info.APIGroup == "" &&
		info.Resource == "pods" && info.Subresource == sub
}

// queryBool 按 kube-apiserver 解码查询参数的规则取布尔值（见包说明）。
func queryBool(q url.Values, key string) bool {
	values, ok := q[key]
	if !ok {
		return false
	}
	var b bool
	// 这个转换函数不会返回错误。
	_ = runtime.Convert_Slice_string_To_bool(&values, &b, nil)
	return b
}

// IsProxySubresource 报告请求是否是核心组的 proxy 子资源（pods、services、nodes 的 /proxy），或旧式
// /api/v1/proxy/... 路径（动词 proxy）。RFC 0001 §5.5 第 1 点：会话凭据一律拒绝。这是拒绝侧的判定，
// 所以不限定资源名，核心组里任何资源的 proxy 子资源都算。info 为 nil 时返回 false。
func IsProxySubresource(info *request.RequestInfo) bool {
	if info == nil || !info.IsResourceRequest || info.APIGroup != "" {
		return false
	}
	return info.Subresource == "proxy" || info.Verb == "proxy"
}

// APIGroup 返回请求所在的 API 组，第二个返回值表示请求在 /apis 之下。资源请求取 info.APIGroup；
// /apis/<组> 与 /apis/<组>/<版本> 这两种发现请求 RequestInfo 不填组，取路径的第二段。核心组（/api）
// 与其余非资源路径返回 ("", false)；info 为 nil 时同样。
func APIGroup(info *request.RequestInfo) (string, bool) {
	if info == nil {
		return "", false
	}
	if info.IsResourceRequest {
		return info.APIGroup, info.APIPrefix == "apis"
	}
	parts := strings.Split(strings.Trim(info.Path, "/"), "/")
	if len(parts) >= 2 && parts[0] == "apis" {
		return parts[1], true
	}
	return "", false
}

// IsPlatformGroup 报告请求是否落在平台 API 组上：组以 .matrspace.com 结尾或等于 matrspace.com，
// 含 /apis/<组> 与 /apis/<组>/<版本> 的发现请求（RFC 0001 §9.5：hub 的平台 API 组只经 /apis 提供）。
//
// 这是拒绝侧的判定，所以偏宽：不区分大小写；组名段里还有百分号编码时再解码一次也比对（apiserver 不会
// 把这样的组当平台组，多拒绝无害）。info 为 nil 时返回 false。
func IsPlatformGroup(info *request.RequestInfo) bool {
	g, ok := APIGroup(info)
	if !ok {
		return false
	}
	if isPlatformGroupName(g) {
		return true
	}
	u, err := url.PathUnescape(g)
	return err == nil && isPlatformGroupName(u)
}

func isPlatformGroupName(g string) bool {
	g = strings.ToLower(g)
	return strings.HasSuffix(g, assertion.PlatformAPIGroupSuffix) ||
		g == strings.TrimPrefix(assertion.PlatformAPIGroupSuffix, ".")
}
