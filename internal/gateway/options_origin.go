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
	"flag"
	"fmt"
	"net/url"
	"strings"
)

// OriginOptions 是 hub 的对外地址与浏览器请求允许的源。
//
// v0.3.0 计划 P1.7 在这一组里加认证源的地址（--auth-url，决定 H-2）。
type OriginOptions struct {
	// ExternalURL 是 hub 的对外入口地址（首装时固定，总体设计 4.6），形如 https://hub.example.internal。
	// 允许的 Origin 由它推出（RFC 0001 §6.2、总体设计 4.8 的 Origin 校验），它同时是签发方标识
	// （RFC 0001 §4.1）。
	//
	// TODO(RFC 0001 §6.2、§4.1)：Origin 校验与签发方实现后改为必填。
	ExternalURL string
	// DevAllowedOrigins 是只供开发的额外允许源，例如控制台 dev server 的 https://localhost:3000。
	DevAllowedOrigins []string
}

func (o *OriginOptions) setDefaults() {}

func (o *OriginOptions) bindFlags(fs *flag.FlagSet) {
	fs.StringVar(&o.ExternalURL, "external-url", o.ExternalURL, "hub 的对外入口地址（https URL），允许的 Origin 由它推出")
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
	for _, s := range o.DevAllowedOrigins {
		if _, err := origin(s, false); err != nil {
			return fmt.Errorf("--dev-allowed-origins: %w", err)
		}
	}
	return nil
}

// AllowedOrigins 返回浏览器请求允许的 Origin：ExternalURL 的源，加上 DevAllowedOrigins。
//
// TODO(RFC 0001 §6.2；总体设计 4.8)：cookie 鉴权的非安全方法与 WebSocket / SSE 升级按它校验 Origin，
// 随过滤器链第 7 步实现。认证源若采纳（RFC 0001 §6.10），它不在这份名单里。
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
