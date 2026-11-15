package rdtunnel

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"
)

// remotedialer v0.6.2 的 peer 拨号（peer.go 的 peer.start）用一个写死的 websocket.Dialer：
// TLSClientConfig 为 InsecureSkipVerify，不能带客户端证书，也不能换拨号函数（RFC 0002 §9.3 的
// “peer 的拨号能否带自定义的 TLS 配置”，V-R7）。所以 peer 的 URL 指向本副本回环上的转发，
// 由转发以 matr:gateway 证书向目标副本的 peer 端口做双向 TLS。
//
// 转发路径：ws://127.0.0.1:<egress>/peer/<目标副本 ID>  →  wss://<目标 peer 地址>/

// PeerEgress 是回环上的 peer 转发。
type PeerEgress struct {
	mu      sync.Mutex
	targets map[string]*httputil.ReverseProxy
	tlsConf *tls.Config
}

// NewPeerEgress 返回转发；clientCert 是本副本的 matr:gateway 证书，gatewayCAs 校验目标副本。
func NewPeerEgress(clientCert tls.Certificate, gatewayCAs *x509.CertPool) *PeerEgress {
	return &PeerEgress{
		targets: map[string]*httputil.ReverseProxy{},
		tlsConf: &tls.Config{
			Certificates: []tls.Certificate{clientCert},
			RootCAs:      gatewayCAs,
			ServerName:   "gateway.v03.test",
			MinVersion:   tls.VersionTLS13,
		},
	}
}

// SetTarget 登记目标副本 id 的 peer 地址（host:port）。
func (e *PeerEgress) SetTarget(id, addr string) {
	u := &url.URL{Scheme: "https", Host: addr}
	p := httputil.NewSingleHostReverseProxy(u)
	p.Transport = &http.Transport{
		TLSClientConfig: e.tlsConf.Clone(),
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 5 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2: false, // WebSocket 升级只能走 HTTP/1.1
	}
	p.FlushInterval = -1
	e.mu.Lock()
	e.targets[id] = p
	e.mu.Unlock()
}

func (e *PeerEgress) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rest, ok := strings.CutPrefix(r.URL.Path, "/peer/")
	if !ok {
		http.NotFound(w, r)
		return
	}
	id, _, _ := strings.Cut(rest, "/")
	e.mu.Lock()
	p := e.targets[id]
	e.mu.Unlock()
	if p == nil {
		http.Error(w, "unknown peer", http.StatusBadGateway)
		return
	}
	r.URL.Path = "/"
	p.ServeHTTP(w, r)
}
