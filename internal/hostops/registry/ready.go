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

package registry

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// ReadyOptions 是 WaitReady 的输入。
type ReadyOptions struct {
	// Address 是客户端访问仓库用的 <主机>:<端口>；服务端证书按它的主机核对，请求也发给它。
	Address string
	// DialAddress 非空时实际连接这个地址（如本机回环），证书仍按 Address 的主机核对。
	DialAddress string
	// CAFile 是用来验仓库证书的根证书。
	CAFile string
	// Username 与 PasswordFile 是带凭据那次请求用的账号（通常是 matr-reader）。
	Username     string
	PasswordFile string
	// Attempts 与 Interval 是尝试的次数与间隔，默认 60 次、每秒一次（实现规格 supplychain §12.1）。
	Attempts int
	Interval time.Duration
}

// errRegistryOpen：不带凭据也能访问，说明认证没有生效。不再重试：这不是“还没起来”，而是配置错了。
var errRegistryOpen = errors.New("registry answers GET /v2/ without credentials; authentication is not in effect")

// WaitReady 等到仓库就绪：GET https://<Address>/v2/ 不带凭据得到 401、带凭据得到 200。两个条件都要：只看 200
// 的话，一个没开认证的仓库也会被当成就绪。连不上、证书验不过、状态码不对都重试，直到次数用完。
func WaitReady(ctx context.Context, o ReadyOptions) error {
	if o.Attempts <= 0 {
		o.Attempts = 60
	}
	if o.Interval <= 0 {
		o.Interval = time.Second
	}
	host, _, err := ParseAddress(o.Address)
	if err != nil {
		return err
	}
	dial := o.Address
	if o.DialAddress != "" {
		if _, _, err := ParseAddress(o.DialAddress); err != nil {
			return fmt.Errorf("dial address: %w", err)
		}
		dial = o.DialAddress
	}
	caPEM, err := os.ReadFile(o.CAFile)
	if err != nil {
		return fmt.Errorf("read CA certificate: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		return fmt.Errorf("CA file %s holds no PEM certificate", o.CAFile)
	}
	pw, err := os.ReadFile(o.PasswordFile)
	if err != nil {
		return fmt.Errorf("read password file: %w", err)
	}
	password := strings.TrimRight(string(pw), "\r\n")

	dialer := &net.Dialer{Timeout: 5 * time.Second}
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			// 访问本机的仓库不走代理：hub 主机上设了 HTTPS_PROXY 时，请求不该被发到外面去。
			Proxy:           nil,
			TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: host, MinVersion: tls.VersionTLS12},
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, dial)
			},
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()

	url := "https://" + o.Address + "/v2/"
	var last error
	for i := range o.Attempts {
		if i > 0 {
			t := time.NewTimer(o.Interval)
			select {
			case <-ctx.Done():
				t.Stop()
				return ctx.Err()
			case <-t.C:
			}
		}
		last = probe(ctx, client, url, o.Username, password)
		if last == nil {
			return nil
		}
		if errors.Is(last, errRegistryOpen) || ctx.Err() != nil {
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return fmt.Errorf("registry %s is not ready after %d attempts: %w", o.Address, o.Attempts, last)
}

// probe 做一次检查：nil 表示就绪。
func probe(ctx context.Context, client *http.Client, url, user, password string) error {
	status := func(withAuth bool) (int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return 0, err
		}
		if withAuth {
			req.SetBasicAuth(user, password)
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		return resp.StatusCode, nil
	}
	code, err := status(false)
	if err != nil {
		return err
	}
	switch code {
	case http.StatusUnauthorized:
	case http.StatusOK:
		return errRegistryOpen
	default:
		return fmt.Errorf("GET /v2/ without credentials: status %d, want 401", code)
	}
	code, err = status(true)
	if err != nil {
		return err
	}
	if code != http.StatusOK {
		return fmt.Errorf("GET /v2/ as %s: status %d, want 200", user, code)
	}
	return nil
}
