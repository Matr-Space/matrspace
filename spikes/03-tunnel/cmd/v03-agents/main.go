// v03-agents 在一个进程里跑一批模拟 agent。
//
//	-impl a：每个 agent 一个 rdtunnel.Connector，经入口建 WebSocket 隧道；agent 端点在进程内。
//	-impl b：每个 agent 一个监听本地回环（127.3.x.y:<port>）的内层 TLS 端点；隧道由外部的
//	         proxy-agent 进程（上游二进制，一集群一个）建立，见 scripts/。
package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sirupsen/logrus"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"matrspace.com/matrspace/spikes/03-tunnel/agentsim"
	"matrspace.com/matrspace/spikes/03-tunnel/anptunnel"
	"matrspace.com/matrspace/spikes/03-tunnel/inner"
	"matrspace.com/matrspace/spikes/03-tunnel/pki"
	"matrspace.com/matrspace/spikes/03-tunnel/rdtunnel"
	"matrspace.com/matrspace/spikes/03-tunnel/stats"
)

var (
	impl       = flag.String("impl", "a", "a or b")
	from       = flag.Int("from", 1, "first cluster index")
	to         = flag.Int("to", 500, "last cluster index")
	entry      = flag.String("entry", "127.0.0.1:20300", "hub entry (L4 load balancer)")
	pkiDir     = flag.String("pki", "pki", "PKI directory")
	admin      = flag.String("admin", "127.0.0.1:20345", "admin listener")
	kubeconfig = flag.String("kubeconfig", "", "member apiserver kubeconfig for /k8s")
	k8sN       = flag.Int("k8s-clusters", 10, "how many clusters (from the first) proxy /k8s to the real apiserver")
	port       = flag.String("port", "20350", "(b) endpoint port")
	ramp       = flag.Duration("ramp", 10*time.Second, "spread agent start over this duration")
	eventsPath = flag.String("events", "", "(a) append connect/disconnect events to this file")
	certPath   = flag.String("cert", "", "use this cert/key (path without .crt/.key) for the first agent (identity tests)")
)

// EndpointIP 是 (b) 中第 i 个集群的 agent 端点地址。
func EndpointIP(i int) string { return fmt.Sprintf("127.3.%d.%d", i/100, i%100+1) }

type agent struct {
	id   string
	conn *rdtunnel.Connector
	st   agentsim.Stats
}

func main() {
	flag.Parse()
	logrus.SetLevel(logrus.ErrorLevel)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	gwCAs, err := pki.Pool(*pkiDir, "gateway-ca")
	if err != nil {
		log.Fatal(err)
	}
	var k8s http.Handler
	if *kubeconfig != "" {
		cfg, err := clientcmd.BuildConfigFromFlags("", *kubeconfig)
		if err != nil {
			log.Fatal(err)
		}
		rt, err := rest.TransportFor(cfg)
		if err != nil {
			log.Fatal(err)
		}
		k8s, err = agentsim.APIServerProxy(cfg.Host, rt)
		if err != nil {
			log.Fatal(err)
		}
	}

	var ev *eventLog
	if *eventsPath != "" {
		ev = newEventLog(*eventsPath)
		defer ev.close()
	}

	var agents []*agent
	n := *to - *from + 1
	for i := *from; i <= *to; i++ {
		id := pki.ClusterID(i)
		cert, err := pki.AgentPair(*pkiDir, id)
		if *certPath != "" && i == *from {
			cert, err = tls.LoadX509KeyPair(*certPath+".crt", *certPath+".key")
		}
		if err != nil {
			log.Fatal(err)
		}
		a := &agent{id: id}
		var h http.Handler
		if i-*from < *k8sN {
			h = agentsim.Handler(id, k8s, &a.st)
		} else {
			h = agentsim.Handler(id, nil, &a.st)
		}
		innerTLS := inner.ServerConfig(cert, gwCAs)
		switch *impl {
		case "a":
			a.conn = &rdtunnel.Connector{
				ID:  id,
				URL: "wss://" + *entry + "/agent/v1/tunnel",
				OuterTLS: &tls.Config{
					Certificates: []tls.Certificate{cert},
					RootCAs:      gwCAs,
					ServerName:   "hub.v03.test",
					MinVersion:   tls.VersionTLS12,
				},
				InnerTLS: innerTLS,
			}
			delay := time.Duration(int64(*ramp) * int64(i-*from) / int64(n))
			go func() {
				select {
				case <-time.After(delay):
				case <-ctx.Done():
					return
				}
				if ev != nil {
					go ev.watch(ctx, a)
				}
				_ = a.conn.Serve(ctx, h)
			}()
		case "b":
			ln, err := net.Listen("tcp", net.JoinHostPort(EndpointIP(i), *port))
			if err != nil {
				log.Fatal(err)
			}
			srv := inner.NewServer(h, false)
			srv.TLSConfig = innerTLS
			go func() { _ = srv.ServeTLS(ln, "", "") }()
			// 不加内层 TLS 的对照端点（只用于开销对照）。
			pln, err := net.Listen("tcp", net.JoinHostPort(EndpointIP(i), anptunnel.PlainPort))
			if err != nil {
				log.Fatal(err)
			}
			psrv := inner.NewServer(h, true)
			go func() { _ = psrv.Serve(pln) }()
		}
		agents = append(agents, a)
	}

	mux := http.DefaultServeMux
	mux.HandleFunc("/debug/stats", func(w http.ResponseWriter, _ *http.Request) {
		var connected, connects, failures, reqs, watches int64
		for _, a := range agents {
			if a.conn != nil {
				if a.conn.Connected() {
					connected++
				}
				connects += a.conn.Connects.Load()
				failures += a.conn.Failures.Load()
			}
			reqs += a.st.Requests.Load()
			watches += a.st.Watches.Load()
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"agents": len(agents), "connected": connected, "connects": connects, "sessionEnds": failures,
			"requests": reqs, "openWatches": watches, "proc": stats.Proc(),
		})
	})
	mux.HandleFunc("/debug/disconnect", func(w http.ResponseWriter, r *http.Request) {
		want := map[string]bool{}
		for _, id := range strings.Split(r.URL.Query().Get("ids"), ",") {
			want[id] = true
		}
		n := 0
		for _, a := range agents {
			if want[a.id] && a.conn != nil && a.conn.Disconnect() {
				n++
			}
		}
		fmt.Fprintf(w, "%d\n", n)
	})
	go func() { log.Fatal(http.ListenAndServe(*admin, mux)) }()
	log.Printf("%d agents (impl %s) started", len(agents), *impl)
	<-ctx.Done()
	time.Sleep(500 * time.Millisecond)
}

// eventLog 记录每个 agent 的连接状态变化（以 100 毫秒采样），用于核对恢复时间。
type eventLog struct {
	mu sync.Mutex
	w  *bufio.Writer
	f  *os.File
}

func newEventLog(p string) *eventLog {
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		log.Fatal(err)
	}
	e := &eventLog{f: f, w: bufio.NewWriter(f)}
	go func() {
		for range time.Tick(time.Second) {
			e.mu.Lock()
			_ = e.w.Flush()
			e.mu.Unlock()
		}
	}()
	return e
}

func (e *eventLog) watch(ctx context.Context, a *agent) {
	last := false
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		now := a.conn.Connected()
		if now != last {
			e.mu.Lock()
			fmt.Fprintf(e.w, "%d %s %v\n", time.Now().UnixMilli(), a.id, now)
			e.mu.Unlock()
			last = now
		}
	}
}

func (e *eventLog) close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	_ = e.w.Flush()
	_ = e.f.Close()
}
