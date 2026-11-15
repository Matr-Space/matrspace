// Package agentsim 是压测用的 agent 端点：每个响应都带本集群 ID，压测端据此检查串集群。
//
//	/healthz         隧道连通性探测
//	/echo?size=N     返回本集群 ID 与 N 字节负载（交互请求）
//	/watch?interval= 长连接，每隔 interval 写一行事件（非交互的长连接 watch）
//	/k8s/...         转给真实的成员集群 apiserver（只在配置了 kubeconfig 的集群上有）
package agentsim

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Stats 是一个 agent 端点的计数。
type Stats struct {
	Requests atomic.Int64
	Watches  atomic.Int64 // 当前打开的 watch
}

// Handler 返回集群 id 的端点。k8s 为 nil 时 /k8s 返回 501。
func Handler(id string, k8s http.Handler, st *Stats) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Cluster", id)
		_, _ = io.WriteString(w, "ok "+id)
	})
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		st.Requests.Add(1)
		n, _ := strconv.Atoi(r.URL.Query().Get("size"))
		if n < 0 || n > 1<<20 {
			n = 0
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Cluster", id)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"cluster": id,
			"payload": strings.Repeat("x", n),
		})
	})
	mux.HandleFunc("/watch", func(w http.ResponseWriter, r *http.Request) {
		st.Watches.Add(1)
		defer st.Watches.Add(-1)
		iv, err := time.ParseDuration(r.URL.Query().Get("interval"))
		if err != nil || iv < 100*time.Millisecond {
			iv = 5 * time.Second
		}
		var dur time.Duration
		if d, err := time.ParseDuration(r.URL.Query().Get("dur")); err == nil {
			dur = d
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("X-Cluster", id)
		w.WriteHeader(http.StatusOK)
		rc := http.NewResponseController(w)
		_ = rc.Flush()
		t := time.NewTicker(iv)
		defer t.Stop()
		var end <-chan time.Time
		if dur > 0 {
			end = time.After(dur)
		}
		for seq := 1; ; seq++ {
			select {
			case <-r.Context().Done():
				return
			case <-end:
				return
			case <-t.C:
				if _, err := fmt.Fprintf(w, "{\"cluster\":%q,\"seq\":%d}\n", id, seq); err != nil {
					return
				}
				if err := rc.Flush(); err != nil {
					return
				}
			}
		}
	})
	if k8s != nil {
		mux.Handle("/k8s/", http.StripPrefix("/k8s", k8s))
	} else {
		mux.HandleFunc("/k8s/", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "no apiserver behind this simulated cluster", http.StatusNotImplemented)
		})
	}
	return mux
}

// APIServerProxy 把请求转给成员集群 apiserver，用 agent 自己的传输（客户端证书来自 kubeconfig）。
func APIServerProxy(server string, rt http.RoundTripper) (http.Handler, error) {
	u, err := url.Parse(server)
	if err != nil {
		return nil, err
	}
	p := httputil.NewSingleHostReverseProxy(u)
	p.Transport = rt
	p.FlushInterval = -1
	return p, nil
}
