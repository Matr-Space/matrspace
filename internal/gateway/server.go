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
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-logr/logr"

	"matrspace.com/matrspace/internal/gateway/console"
)

const (
	// DefaultBindAddress 是业务端口的默认监听地址（与 charts/ 的约定一致）。
	DefaultBindAddress = ":8443"

	defaultShutdownTimeout = 30 * time.Second
	readHeaderTimeout      = 10 * time.Second
)

// Options 是网关业务端口的配置。
type Options struct {
	// BindAddress 是业务端口的监听地址，默认 :8443。
	BindAddress string
	// TLSCertFile 与 TLSKeyFile 是服务端证书，必须给出：这个入口承载会话 cookie、API 令牌与 OAuth
	// 授权码，默认值不能是明文。
	TLSCertFile string
	TLSKeyFile  string
	// InsecureServePlaintext 为真时允许不给证书、以明文 HTTP 提供服务。只用于开发与测试，默认 false；
	// 开发环境本身也走 TLS（hack/devpki）。
	InsecureServePlaintext bool
	// ExternalURL 是 hub 的对外入口地址（首装时固定，总体设计 4.6），形如 https://hub.example.internal。
	// 允许的 Origin 由它推出（RFC 0001 §6.2、总体设计 4.8 的 Origin 校验），它同时是签发方标识
	// （RFC 0001 §4.1）。
	//
	// TODO(RFC 0001 §6.2、§4.1)：Origin 校验与签发方实现后改为必填。
	ExternalURL string
	// DevAllowedOrigins 是只供开发的额外允许源，例如控制台 dev server 的 https://localhost:3000。
	DevAllowedOrigins []string
	// ConsoleAssetsDir 是控制台构建产物的目录（internal/gateway/console）；为空时不提供控制台。
	ConsoleAssetsDir string
	// ShutdownTimeout 是收到退出信号后等待进行中请求结束的上限。
	ShutdownTimeout time.Duration
}

// DefaultOptions 返回默认配置。
func DefaultOptions() Options {
	return Options{
		BindAddress:      DefaultBindAddress,
		ConsoleAssetsDir: console.DefaultAssetsDir,
		ShutdownTimeout:  defaultShutdownTimeout,
	}
}

// BindFlags 把配置绑定到命令行参数。
func (o *Options) BindFlags(fs *flag.FlagSet) {
	fs.StringVar(&o.BindAddress, "bind-address", o.BindAddress, "业务端口的监听地址")
	fs.StringVar(&o.TLSCertFile, "tls-cert-file", o.TLSCertFile, "服务端证书（PEM），必填（除非 --insecure-serve-plaintext）")
	fs.StringVar(&o.TLSKeyFile, "tls-private-key-file", o.TLSKeyFile, "服务端证书的私钥（PEM）")
	fs.BoolVar(&o.InsecureServePlaintext, "insecure-serve-plaintext", o.InsecureServePlaintext,
		"不给证书时以明文 HTTP 提供服务。只用于开发与测试，切勿在任何共享环境使用")
	fs.StringVar(&o.ExternalURL, "external-url", o.ExternalURL, "hub 的对外入口地址（https URL），允许的 Origin 由它推出")
	fs.Func("dev-allowed-origins", "只供开发的额外允许源，逗号分隔，例如 https://localhost:3000", func(v string) error {
		for _, s := range strings.Split(v, ",") {
			if s = strings.TrimSpace(s); s != "" {
				o.DevAllowedOrigins = append(o.DevAllowedOrigins, s)
			}
		}
		return nil
	})
	fs.StringVar(&o.ConsoleAssetsDir, "console-assets-dir", o.ConsoleAssetsDir, "控制台构建产物的目录；为空时不提供控制台")
	fs.DurationVar(&o.ShutdownTimeout, "shutdown-timeout", o.ShutdownTimeout, "退出时等待进行中请求结束的上限")
}

// Validate 检查配置：没有证书且没有显式的 --insecure-serve-plaintext 时拒绝启动。
func (o Options) Validate() error {
	if o.BindAddress == "" {
		return errors.New("--bind-address is required")
	}
	if (o.TLSCertFile == "") != (o.TLSKeyFile == "") {
		return errors.New("--tls-cert-file and --tls-private-key-file must be set together")
	}
	if o.TLSCertFile == "" && !o.InsecureServePlaintext {
		return errors.New("--tls-cert-file and --tls-private-key-file are required " +
			"(use --insecure-serve-plaintext only for development)")
	}
	if o.TLSCertFile != "" && o.InsecureServePlaintext {
		return errors.New("--insecure-serve-plaintext conflicts with --tls-cert-file")
	}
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
func (o Options) AllowedOrigins() []string {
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

// Server 是 matr-apiserver 的业务端口：hub 的唯一入口（总体设计 3.2）。
//
// TODO(RFC 0001 §4.1；RFC 0002 §5.2)：hub 入口须四层直通到网关；监听用 tls.RequestClientCert
// 只索取、不判定客户端证书，判定在中间件里逐请求做（机器端点只接受机器证书，其余路径拒绝机器证书）。
// TODO(总体设计 4.6)：服务端证书是 hub 入口证书，由 cert-manager 续签，网关热加载。
// TODO(RFC 0001 §4.1)：只在集群内可达的内部监听端口与 peer 端口另起监听。
type Server struct {
	opts    Options
	handler http.Handler
	log     logr.Logger
}

// NewServer 返回一个业务端口服务器。handler 通常是 NewRouter 的结果。
func NewServer(opts Options, handler http.Handler, log logr.Logger) (*Server, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if opts.ShutdownTimeout == 0 {
		opts.ShutdownTimeout = defaultShutdownTimeout
	}
	return &Server{opts: opts, handler: handler, log: log}, nil
}

// Start 监听并提供服务，直到 ctx 取消；取消后优雅关闭。
func (s *Server) Start(ctx context.Context) error {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", s.opts.BindAddress)
	if err != nil {
		return fmt.Errorf("gateway: listen on %s: %w", s.opts.BindAddress, err)
	}
	return s.Serve(ctx, ln)
}

// Serve 在给定的监听上提供服务，直到 ctx 取消。供测试使用任意端口。
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: readHeaderTimeout,
	}

	useTLS := s.opts.TLSCertFile != ""
	if useTLS {
		srv.TLSConfig = &tls.Config{
			MinVersion: tls.VersionTLS12,
			// 只索取、不判定客户端证书（RFC 0001 §4.1）。
			ClientAuth: tls.RequestClientCert,
		}
		s.log.Info("serving gateway over HTTPS", "address", ln.Addr().String())
	} else {
		// 只有显式的 --insecure-serve-plaintext 才会走到这里（Validate）。
		s.log.Info("WARNING: serving gateway over plain HTTP because --insecure-serve-plaintext is set; development only",
			"address", ln.Addr().String())
	}

	errCh := make(chan error, 1)
	go func() {
		var err error
		if useTLS {
			err = srv.ServeTLS(ln, s.opts.TLSCertFile, s.opts.TLSKeyFile)
		} else {
			err = srv.Serve(ln)
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err, ok := <-errCh:
		if ok {
			return err
		}
		return nil
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.opts.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("gateway: shutdown: %w", err)
	}
	return nil
}
