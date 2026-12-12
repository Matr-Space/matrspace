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

package inner

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"
)

// agent 一侧内层服务的参数。
const (
	serverReadHeaderTimeout = 10 * time.Second
	// serverIdleTimeout 兜底关闭网关忘了关的空闲连接（网关一侧 90 秒就关）。
	serverIdleTimeout = 10 * time.Minute
	// serverMaxConcurrentStreams 是每条内层 HTTP/2 连接上的并发流上限（验证 3 原型的取值）。网关一侧的并发
	// 限额（每集群交互流 128、非交互流 64，RFC 0002 §9.6）在准入时卡，这里只是不让一条连接成为瓶颈。
	serverMaxConcurrentStreams = 1000
)

// ServerOptions 是 agent 一侧内层 TLS 的参数。
type ServerOptions struct {
	// Certificate 返回当前的 agent 证书（叶子加 agent 中间 CA）。必填。
	Certificate CertificateSource
	// Trust 返回平台根与信任包里的 gatewayIntermediates。必填。
	Trust TrustSource
	// Clock 是 hub 时钟（RFC 0002 §4.4）；为空时用 time.Now。
	Clock func() time.Time
	// Log 记录被拒绝的握手。
	Log logr.Logger
}

// ServerConfig 返回 agent 一侧内层 TLS 的服务端配置（RFC 0002 §9.5；多集群规格 MC-07）：
//
//   - 每次握手经 Certificate 取当前 agent 证书；
//   - 要求客户端证书（RequireAnyClientCert），由 VerifyConnection 核对：只经网关中间 CA 链到平台根、用途含
//     客户端认证、URI 主体备用名恰为 matr:gateway，时间取 hub 时钟；
//   - 只用 TLS 1.3，同时通告 h2 与 http/1.1（普通请求复用 HTTP/2，升级请求走 HTTP/1.1，决定 K-83）；
//   - 不发会话票据：网关不恢复会话，每条连接都完整核对一次证书。
func ServerConfig(o ServerOptions) *tls.Config {
	clock := o.Clock
	if clock == nil {
		clock = time.Now
	}
	return &tls.Config{
		MinVersion:             tls.VersionTLS13,
		NextProtos:             []string{"h2", "http/1.1"},
		ClientAuth:             tls.RequireAnyClientCert,
		SessionTicketsDisabled: true,
		Time:                   clock,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			return certificate(o.Certificate)
		},
		VerifyConnection: func(cs tls.ConnectionState) error {
			tr, err := trust(o.Trust)
			if err == nil {
				err = VerifyPeer(cs.PeerCertificates, tr, clock(), x509.ExtKeyUsageClientAuth, GatewayURI)
			}
			if err != nil {
				o.Log.Info("Rejected inner TLS client", "reason", err.Error())
			}
			return err
		},
	}
}

// NewServer 返回 agent 端点的内层服务：TLS 由 cfg 终结（ServerConfig），其上同时提供 HTTP/2 与 HTTP/1.1。
// 调用方用 srv.ServeTLS(ln, "", "") 在 PipeListener 上服务。log 接收 net/http 的内部日志（如握手失败）。
func NewServer(h http.Handler, cfg *tls.Config, log logr.Logger) *http.Server {
	s := &http.Server{
		Handler:           h,
		TLSConfig:         cfg,
		ReadHeaderTimeout: serverReadHeaderTimeout,
		IdleTimeout:       serverIdleTimeout,
		ErrorLog:          newStdLogger(log),
		HTTP2:             &http.HTTP2Config{MaxConcurrentStreams: serverMaxConcurrentStreams},
	}
	var protos http.Protocols
	protos.SetHTTP1(true)
	protos.SetHTTP2(true)
	s.Protocols = &protos
	return s
}

// newStdLogger 把 net/http 的 *log.Logger 输出转给 logr（详细级别 1）：握手失败之类的消息在 VerifyConnection
// 里已经按原因记过一次。
func newStdLogger(l logr.Logger) *log.Logger {
	return log.New(logrWriter{l.V(1)}, "", 0)
}

type logrWriter struct{ l logr.Logger }

func (w logrWriter) Write(p []byte) (int, error) {
	w.l.Info(strings.TrimSpace(string(p)))
	return len(p), nil
}

// PipeListener 是进程内的 net.Listener：Push 把一条连接交给 Accept。agent 不监听网络端口，隧道拨入的流
// 经它交给内层服务。
type PipeListener struct {
	ch     chan net.Conn
	once   sync.Once
	closed chan struct{}
}

// NewPipeListener 返回一个空的 PipeListener。
func NewPipeListener() *PipeListener {
	return &PipeListener{ch: make(chan net.Conn), closed: make(chan struct{})}
}

// Push 把 c 交给 Accept，直到被取走、监听关闭（net.ErrClosed）或 ctx 取消。
func (l *PipeListener) Push(ctx context.Context, c net.Conn) error {
	select {
	case l.ch <- c:
		return nil
	case <-l.closed:
		return net.ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Accept 实现 net.Listener。
func (l *PipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

// Close 实现 net.Listener；可以重复调用。
func (l *PipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

// Addr 实现 net.Listener。
func (l *PipeListener) Addr() net.Addr { return pipeAddr{} }

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "tunnel" }
