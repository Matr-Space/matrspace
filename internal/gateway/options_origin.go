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

package gateway

import (
	"errors"
	"flag"
	"fmt"
	"net/url"
	"strings"
)

// OriginOptions 是 hub 的对外地址、认证源的地址与浏览器请求允许的源。
type OriginOptions struct {
	// ExternalURL 是 hub 的对外入口地址（首装时固定，总体设计 4.6），形如 https://hub.example.internal。
	// 允许的 Origin 由它推出（RFC 0001 §6.2、总体设计 4.8 的 Origin 校验），它同时是签发方标识
	// （RFC 0001 §4.1）。
	//
	// TODO(RFC 0001 §6.2、§4.1)：Origin 校验与签发方实现后改为必填。
	ExternalURL string
	// AuthURL 是认证源的地址（决定 H-2；MCP 规格第 8 节），形如 https://auth.example.internal[:端口]：登录、
	// 同意页与重新认证放在这第二个主机名上，与入口同一个监听、同一张入口证书。主机名必须不同于 ExternalURL
	// 的主机名（只差端口不行：cookie 不按端口隔离），给了它就必须给 ExternalURL。
	//
	// v0.3.0 计划 P4.1（安装器写入 apiserver.authURL）之前可选（决定 K-44）：为空时不分流，OAuth 的授权
	// 端点回 501。分流由 internal/authserver/authorigin.Split 做，接线在 cmd/matr-apiserver/wire_oauth.go
	// （计划 P2.9）。
	AuthURL string
	// DevAllowedOrigins 是只供开发的额外允许源，例如控制台 dev server 的 https://localhost:3000。
	DevAllowedOrigins []string
}

func (o *OriginOptions) setDefaults() {}

func (o *OriginOptions) bindFlags(fs *flag.FlagSet) {
	fs.StringVar(&o.ExternalURL, "external-url", o.ExternalURL, "hub 的对外入口地址（https URL），允许的 Origin 由它推出")
	fs.StringVar(&o.AuthURL, "auth-url", o.AuthURL,
		"认证源的地址（https URL，主机名不同于 --external-url 的主机名）：登录、同意页与重新认证在这里；为空时不分流")
	fs.Func("dev-allowed-origins", "只供开发的额外允许源，逗号分隔，例如 https://localhost:3000", func(v string) error {
		for _, s := range strings.Split(v, ",") {
			if s = strings.TrimSpace(s); s != "" {
				o.DevAllowedOrigins = append(o.DevAllowedOrigins, s)
			}
		}
		return nil
	})
}

func (o *OriginOptions) validate() error {
	if o.ExternalURL != "" {
		if _, err := origin(o.ExternalURL, true); err != nil {
			return fmt.Errorf("--external-url: %w", err)
		}
	}
	if err := o.validateAuthURL(); err != nil {
		return err
	}
	for _, s := range o.DevAllowedOrigins {
		if _, err := origin(s, false); err != nil {
			return fmt.Errorf("--dev-allowed-origins: %w", err)
		}
	}
	return nil
}

func (o *OriginOptions) validateAuthURL() error {
	if o.AuthURL == "" {
		return nil
	}
	if _, err := origin(o.AuthURL, true); err != nil {
		return fmt.Errorf("--auth-url: %w", err)
	}
	if o.ExternalURL == "" {
		return errors.New("--auth-url requires --external-url: the auth origin must be a different host than the hub entry")
	}
	if hostname(o.AuthURL) == hostname(o.ExternalURL) {
		return fmt.Errorf("--auth-url %q must use a different host name than --external-url %q (cookies are not isolated by port)",
			o.AuthURL, o.ExternalURL)
	}
	return nil
}

// AuthOrigin 返回认证源的源（scheme://host[:port]，主机小写）；没有配置或不合法时为空。
func (o OriginOptions) AuthOrigin() string {
	if o.AuthURL == "" {
		return ""
	}
	s, err := origin(o.AuthURL, true)
	if err != nil {
		return ""
	}
	return s
}

// AuthHost 返回认证源的主机部分（host[:port]），交给 authorigin.Split 分流；没有配置或不合法时为空。
func (o OriginOptions) AuthHost() string {
	s := o.AuthOrigin()
	if s == "" {
		return ""
	}
	return strings.TrimPrefix(s, "https://")
}

// hostname 返回 URL 的主机名（不含端口，小写，去掉结尾的点），比较两个地址是不是同一个主机用。
func hostname(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

// AllowedOrigins 返回浏览器请求允许的 Origin：ExternalURL 的源，加上 DevAllowedOrigins。
//
// TODO(RFC 0001 §6.2；总体设计 4.8)：cookie 鉴权的非安全方法与 WebSocket / SSE 升级按它校验 Origin，
// 随过滤器链第 7 步实现。认证源（AuthURL）不在这份名单里：认证源的页面另按 authorigin 的校验，主入口的
// cookie 鉴权请求不接受来自认证源的 Origin。
func (o OriginOptions) AllowedOrigins() []string {
	var out []string
	if o.ExternalURL != "" {
		if s, err := origin(o.ExternalURL, true); err == nil {
			out = append(out, s)
		}
	}
	for _, s := range o.DevAllowedOrigins {
		if v, err := origin(s, false); err == nil {
			out = append(out, v)
		}
	}
	return out
}

// origin 把 URL 归一成 scheme://host[:port]。requireHTTPS 为真时只接受 https。
func origin(raw string, requireHTTPS bool) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	switch {
	case u.Host == "":
		return "", fmt.Errorf("%q must have a host", raw)
	case requireHTTPS && u.Scheme != "https":
		return "", fmt.Errorf("%q must be an https URL", raw)
	case u.Scheme != "https" && u.Scheme != "http":
		return "", fmt.Errorf("%q must be an http or https URL", raw)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("%q must be an origin without path, query or user info", raw)
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}
