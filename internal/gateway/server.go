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
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/go-logr/logr"
)

// readHeaderTimeout 是读完请求头的上限（慢速请求头攻击）。
const readHeaderTimeout = 10 * time.Second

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
