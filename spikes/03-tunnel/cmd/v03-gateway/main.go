// v03-gateway 是网关副本的原型：一个公共 TLS 端口（隧道、拉取、(b1) 转发共用），一个面向用户的
// h2c 前端（/clusters/<集群 ID>/...），一个管理端口（统计、故障注入、开销测量）。
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httputil"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/sirupsen/logrus"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"matrspace.com/matrspace/internal/tunnel"
	"matrspace.com/matrspace/spikes/03-tunnel/anptunnel"
	"matrspace.com/matrspace/spikes/03-tunnel/inner"
	"matrspace.com/matrspace/spikes/03-tunnel/pki"
	"matrspace.com/matrspace/spikes/03-tunnel/rdtunnel"
	"matrspace.com/matrspace/spikes/03-tunnel/stats"
)

var (
	impl        = flag.String("impl", "a", "a = remotedialer, b = apiserver-network-proxy")
	replicaID   = flag.String("id", "gw-1", "replica ID")
	pkiDir      = flag.String("pki", "pki", "PKI directory")
	listen      = flag.String("listen", "127.0.0.1:20301", "public TLS listener (tunnel, pull, b1 forward)")
	peerListen  = flag.String("peer-listen", "", "(a) peer mTLS listener")
	peers       = flag.String("peers", "", "(a) id=host:port of other replicas' peer listeners, comma separated")
	frontend    = flag.String("frontend", "127.0.0.1:20321", "user-facing h2c listener")
	admin       = flag.String("admin", "127.0.0.1:20331", "admin listener")
	psFrontends = flag.String("proxy-servers", "", "(b) proxy-server frontend addresses, comma separated")
	psAgents    = flag.String("proxy-server-agent-ports", "", "(b1) proxy-server agent addresses, comma separated")
	agentPort   = flag.String("agent-port", "20350", "(b) agent endpoint port on the member side")
	kubeconfig  = flag.String("direct-kubeconfig", "", "kubeconfig of the member apiserver for the direct baseline")
	rebalance   = flag.Bool("rebalance", false, "(a) enable session rebalancing (RFC 0002 §9.3)")
	peerAdmins  = flag.String("peer-admins", "", "(a) other replicas' admin addresses for rebalancing")
	quiet       = flag.Bool("quiet", true, "silence remotedialer info logs")
	noRewrite   = flag.Bool("b1-no-rewrite", false, "(b1) do not rewrite agentID/agentIdentifiers (identity test only)")
)

func main() {
	flag.Parse()
	if *quiet {
		logrus.SetLevel(logrus.WarnLevel)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	agentCAs := must(pki.Pool(*pkiDir, "agent-ca"))
	gwCAs := must(pki.Pool(*pkiDir, "gateway-ca"))
	entry := must(pki.LoadPair(*pkiDir, "entry"))
	gwCert := must(pki.LoadPair(*pkiDir, "gateway"))

	var tun tunnel.Tunnel
	var plainDial tunnel.Dialer
	var rd *rdtunnel.Server
	var fwd *anptunnel.Forwarder
	var dialStats func() map[string]int64
	publicMux := http.NewServeMux()

	switch *impl {
	case "a":
		// 第二版：只用库的会话层，peering 由包装层做（rdtunnel/peer.go），peer 之间直接双向 TLS。
		rd = rdtunnel.NewServer(*replicaID, agentCAs, gwCert, gwCAs)
		tun = rd
		plainDial = tunnel.DialFunc(rd.DialPlain)
		publicMux.Handle("/agent/v1/tunnel", rd.AgentHandler())
		if *peerListen != "" {
			go servePeer(rd, *peerListen, gwCert)
		}
		for _, p := range split(*peers) {
			id, addr, _ := strings.Cut(p, "=")
			rd.AddPeer(ctx, id, addr)
		}
		dialStats = func() map[string]int64 {
			m := map[string]int64{
				"accepted": rd.Stats.Accepted.Load(), "rejectedAuth": rd.Stats.RejectedAuth.Load(),
				"rejectedDup": rd.Stats.RejectedDup.Load(), "upgradeFailed": rd.Stats.UpgradeFailed.Load(),
				"ended": rd.Stats.Ended.Load(), "dialOK": rd.Stats.DialOK.Load(), "dialViaPeer": rd.Stats.DialViaPeer.Load(),
				"dialNoSession": rd.Stats.DialNoSession.Load(), "dialFailed": rd.Stats.DialFailed.Load(),
				"peerServed": rd.Stats.PeerServed.Load(), "peerLinksIn": rd.Stats.PeerLinksIn.Load(),
				"registryDrops": rd.Stats.RegistryDrops.Load(), "noWriteTimeout": rd.Stats.NoWriteTO.Load(),
				"writeTimeouts": rdtunnel.WriteTimeouts(), "localSessions": int64(rd.LocalCount()),
			}
			for id, n := range rd.PeerStatus() {
				m["peer:"+id] = int64(n)
			}
			return m
		}
		if *rebalance {
			go rebalanceLoop(ctx, rd)
		}
	case "b":
		psCert := must(pki.LoadPair(*pkiDir, "gateway"))
		fwd = anptunnel.NewForwarder(agentCAs, split(*psAgents), psCert, gwCAs)
		fwd.NoRewrite = *noRewrite
		d, err := anptunnel.NewDialer(ctx, split(*psFrontends), *agentPort, psCert, gwCAs, fwd)
		if err != nil {
			log.Fatal(err)
		}
		tun = struct {
			tunnel.Dialer
			tunnel.SessionRegistry
		}{d, d}
		plainDial = tunnel.DialFunc(d.DialPlain)
		dialStats = func() map[string]int64 {
			c, s := fwd.Count()
			return map[string]int64{
				"accepted": fwd.Stats.Accepted.Load(), "rejectedAuth": fwd.Stats.RejectedAuth.Load(),
				"rewritten": fwd.Stats.Rewritten.Load(), "ended": fwd.Stats.Ended.Load(),
				"dialOK": d.Stats.DialOK.Load(), "dialNoSession": d.Stats.DialNoSession.Load(),
				"dialFailed": d.Stats.DialFailed.Load(), "localClusters": int64(c), "localStreams": int64(s),
			}
		}
	default:
		log.Fatalf("unknown impl %q", *impl)
	}

	// 拉取连接的替身：与隧道共用同一个端口，要求有效的 agent 证书。
	publicMux.HandleFunc("/agent/v1/pull", func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil {
			http.Error(w, "tls required", http.StatusForbidden)
			return
		}
		id, err := pki.AgentIDFromChain(r.TLS.PeerCertificates, agentCAs, time.Now())
		if err != nil {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"cluster": id, "replica": *replicaID, "proto": r.Proto})
	})
	var publicHandler http.Handler = publicMux
	if fwd != nil {
		publicHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if anptunnel.IsAgentStream(r) {
				fwd.ServeHTTP(w, r)
				return
			}
			publicMux.ServeHTTP(w, r)
		})
	}
	go servePublic(publicHandler, entry, agentCAs)

	pool := inner.NewPool(tun, gwCert, agentCAs)
	plainPool := inner.NewPool(plainDial, gwCert, agentCAs)
	plainPool.Plain = true
	fe := newFrontend(pool, *replicaID)
	go serveH2C(*frontend, fe)

	var direct http.RoundTripper
	var directHost string
	if *kubeconfig != "" {
		cfg, err := clientcmd.BuildConfigFromFlags("", *kubeconfig)
		if err != nil {
			log.Fatal(err)
		}
		rt, err := rest.TransportFor(cfg)
		if err != nil {
			log.Fatal(err)
		}
		direct, directHost = rt, cfg.Host
	}

	amux := http.DefaultServeMux // 带 pprof
	amux.HandleFunc("/debug/stats", func(w http.ResponseWriter, _ *http.Request) {
		out := map[string]any{"replica": *replicaID, "impl": *impl, "tunnel": dialStats(), "frontend": fe.snapshot(), "proc": stats.Proc()}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	amux.HandleFunc("/debug/sessions", func(w http.ResponseWriter, _ *http.Request) {
		var ids []string
		if rd != nil {
			for id := range rd.LocalIDs() {
				ids = append(ids, string(id))
			}
		} else {
			for _, id := range fwd.IDs() {
				ids = append(ids, string(id))
			}
		}
		sort.Strings(ids)
		_ = json.NewEncoder(w).Encode(ids)
	})
	// 故障注入：关闭本副本上指定集群的会话的外层连接，agent 一侧看到的就是连接断开。
	amux.HandleFunc("/debug/close", func(w http.ResponseWriter, r *http.Request) {
		n := 0
		for _, id := range strings.Split(r.URL.Query().Get("ids"), ",") {
			if id == "" {
				continue
			}
			if rd != nil && rd.CloseSession(tunnel.ClusterID(id)) {
				n++
			}
			if fwd != nil && fwd.CloseSession(tunnel.ClusterID(id)) {
				n++
			}
		}
		fmt.Fprintf(w, "%d\n", n)
	})
	// 开销测量：在网关进程里按固定速率发同一组请求，经隧道（内层 TLS 或不加内层 TLS）或直连。
	amux.HandleFunc("/debug/bench", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		rps, _ := strconv.Atoi(q.Get("rps"))
		dur, _ := time.ParseDuration(q.Get("dur"))
		paths := split(q.Get("paths"))
		ids := split(q.Get("clusters"))
		target := q.Get("target")
		if rps <= 0 || dur <= 0 || len(paths) == 0 {
			http.Error(w, "need rps, dur, paths", 400)
			return
		}
		var do func(i int) (int, error)
		switch target {
		case "direct":
			if direct == nil {
				http.Error(w, "no direct kubeconfig", 400)
				return
			}
			c := &http.Client{Transport: direct, Timeout: 30 * time.Second}
			do = func(i int) (int, error) { return get(c, directHost+paths[i%len(paths)]) }
		case "tunnel", "tunnel-plain":
			p, scheme := pool, "https"
			if target == "tunnel-plain" {
				p, scheme = plainPool, "http"
			}
			if len(ids) == 0 {
				http.Error(w, "need clusters", 400)
				return
			}
			do = func(i int) (int, error) {
				id := ids[i%len(ids)]
				c := &http.Client{Transport: p.Transport(tunnel.ClusterID(id)), Timeout: 30 * time.Second}
				return get(c, scheme+"://agent/k8s"+paths[(i/len(ids))%len(paths)])
			}
		default:
			http.Error(w, "target must be direct, tunnel or tunnel-plain", 400)
			return
		}
		res := runBench(r.Context(), rps, dur, do)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(res)
	})
	go func() { log.Fatal(http.ListenAndServe(*admin, amux)) }()
	log.Printf("gateway %s (impl %s) up: public %s frontend %s admin %s", *replicaID, *impl, *listen, *frontend, *admin)
	<-ctx.Done()
}

func get(c *http.Client, u string) (int, error) {
	resp, err := c.Get(u)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	buf := make([]byte, 32<<10)
	for {
		if _, err := resp.Body.Read(buf); err != nil {
			break
		}
	}
	return resp.StatusCode, nil
}

type benchResult struct {
	Sent, OK, Errors int
	P50, P90, P99    float64 // 毫秒
	Max, Mean        float64
	FirstErr         string `json:",omitempty"`
}

func runBench(ctx context.Context, rps int, dur time.Duration, do func(int) (int, error)) benchResult {
	var mu sync.Mutex
	var lat []float64
	var res benchResult
	var wg sync.WaitGroup
	iv := time.Second / time.Duration(rps)
	t := time.NewTicker(iv)
	defer t.Stop()
	end := time.After(dur)
	i := 0
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-end:
			break loop
		case <-t.C:
			n := i
			i++
			wg.Add(1)
			go func() {
				defer wg.Done()
				st := time.Now()
				code, err := do(n)
				d := float64(time.Since(st).Microseconds()) / 1000
				mu.Lock()
				defer mu.Unlock()
				res.Sent++
				if err != nil || code >= 400 {
					res.Errors++
					if res.FirstErr == "" {
						res.FirstErr = fmt.Sprintf("code=%d err=%v", code, err)
					}
					return
				}
				res.OK++
				lat = append(lat, d)
			}()
		}
	}
	wg.Wait()
	sort.Float64s(lat)
	if len(lat) > 0 {
		pct := func(p float64) float64 { return lat[int(math.Ceil(p*float64(len(lat))))-1] }
		res.P50, res.P90, res.P99, res.Max = pct(0.5), pct(0.9), pct(0.99), lat[len(lat)-1]
		sum := 0.0
		for _, v := range lat {
			sum += v
		}
		res.Mean = sum / float64(len(lat))
	}
	return res
}

type feProxy struct {
	pool    *inner.Pool
	replica string
	ok      atomic.Int64
	e503    atomic.Int64
	e502    atomic.Int64
	active  atomic.Int64
	fresh   atomic.Int64
}

func newFrontend(p *inner.Pool, replica string) *feProxy { return &feProxy{pool: p, replica: replica} }

func (f *feProxy) snapshot() map[string]int64 {
	return map[string]int64{"ok": f.ok.Load(), "503": f.e503.Load(), "502": f.e502.Load(), "active": f.active.Load(), "fresh": f.fresh.Load()}
}

// ServeHTTP 处理 /clusters/<id>/<rest>：集群只在这里解析一次，之后只按 ID 拨号。
func (f *feProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rest, ok := strings.CutPrefix(r.URL.Path, "/clusters/")
	if !ok {
		http.NotFound(w, r)
		return
	}
	id, path, _ := strings.Cut(rest, "/")
	f.active.Add(1)
	defer f.active.Add(-1)
	cid := tunnel.ClusterID(id)
	// v03fresh=1：独占一条隧道连接（exec、端口转发一类），否则走按集群复用的 HTTP/2 连接。
	var rt http.RoundTripper = f.pool.Transport(cid)
	if r.URL.Query().Get("v03fresh") == "1" {
		f.fresh.Add(1)
		rt = f.pool.FreshTransport(cid)
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "https"
			pr.Out.URL.Host = "agent"
			pr.Out.URL.Path = "/" + path
			pr.Out.Host = "agent"
		},
		Transport:     rt,
		FlushInterval: -1,
		ModifyResponse: func(resp *http.Response) error {
			resp.Header.Set("X-V03-Replica", f.replica)
			f.ok.Add(1)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			w.Header().Set("X-V03-Replica", f.replica)
			switch {
			case errors.Is(err, tunnel.ErrNoSession), strings.Contains(err.Error(), tunnel.ErrNoSession.Error()):
				f.e503.Add(1)
				w.Header().Set("Retry-After", "1")
				http.Error(w, "no session: "+err.Error(), http.StatusServiceUnavailable)
			case errors.Is(err, tunnel.ErrSessionLost), strings.Contains(err.Error(), tunnel.ErrSessionLost.Error()):
				f.e503.Add(1)
				f.pool.Forget(cid)
				w.Header().Set("Retry-After", "1")
				http.Error(w, "session lost: "+err.Error(), http.StatusServiceUnavailable)
			default:
				f.e502.Add(1)
				f.pool.Forget(cid)
				http.Error(w, "bad gateway: "+err.Error(), http.StatusBadGateway)
			}
		},
	}
	rp.ServeHTTP(w, r)
}

func servePublic(h http.Handler, entry tls.Certificate, agentCAs interface{ Subjects() [][]byte }) {
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	ln = rdtunnel.WrapListener(ln) // (a) 的隧道连接在升级前开启写超时；其他连接不受影响
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return anptunnel.WithConn(rdtunnel.WithConn(ctx, c), c)
		},
		TLSConfig: &tls.Config{
			Certificates: []tls.Certificate{entry},
			// 监听只索取证书、不判定（RFC 0002 §5.2）；判定在处理器里逐请求做。
			ClientAuth: tls.RequestClientCert,
			NextProtos: []string{"h2", "http/1.1"},
			MinVersion: tls.VersionTLS12,
		},
	}
	srv.HTTP2 = &http.HTTP2Config{MaxConcurrentStreams: 1000}
	log.Fatal(srv.ServeTLS(ln, "", ""))
}

func servePeer(rd *rdtunnel.Server, addr string, cert tls.Certificate) {
	pool := must(pki.Pool(*pkiDir, "gateway-ca"))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{
		Handler:           rd.PeerHandler(),
		ReadHeaderTimeout: 10 * time.Second,
		ConnContext:       rdtunnel.WithConn,
		TLSConfig: &tls.Config{
			Certificates: []tls.Certificate{cert},
			ClientAuth:   tls.RequireAndVerifyClientCert,
			ClientCAs:    pool,
			NextProtos:   []string{"http/1.1"},
			MinVersion:   tls.VersionTLS13,
		},
	}
	log.Fatal(srv.ServeTLS(rdtunnel.WrapListener(ln), "", ""))
}

func serveH2C(addr string, h http.Handler) {
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	var p http.Protocols
	p.SetHTTP1(true)
	p.SetUnencryptedHTTP2(true)
	srv.Protocols = &p
	srv.HTTP2 = &http.HTTP2Config{MaxConcurrentStreams: 20000}
	log.Fatal(srv.ListenAndServe())
}

// rebalanceLoop 实现 RFC 0002 §9.3 的重新均衡：本副本的会话数超出平均数 20% 以上时，
// 每分钟至多关闭 2% 的会话。各副本的会话数从 peer 的管理端口取（原型的替身：正式实现读会话登记表）。
func rebalanceLoop(ctx context.Context, rd *rdtunnel.Server) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	c := &http.Client{Timeout: 5 * time.Second}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		counts := []int{rd.LocalCount()}
		for _, a := range split(*peerAdmins) {
			resp, err := c.Get("http://" + a + "/debug/stats")
			if err != nil {
				continue // 副本不在：不计入平均
			}
			var s struct {
				Tunnel map[string]int64 `json:"tunnel"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&s)
			resp.Body.Close()
			counts = append(counts, int(s.Tunnel["localSessions"]))
		}
		sum := 0
		for _, n := range counts {
			sum += n
		}
		avg := float64(sum) / float64(len(counts))
		local := counts[0]
		if float64(local) <= avg*1.2 {
			continue
		}
		budget := int(math.Ceil(float64(local) * 0.02))
		excess := local - int(math.Ceil(avg))
		if budget > excess {
			budget = excess
		}
		ids := rd.LocalIDs()
		keys := make([]tunnel.ClusterID, 0, len(ids))
		for id := range ids {
			keys = append(keys, id)
		}
		rand.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
		closed := 0
		for _, id := range keys[:min(budget, len(keys))] {
			if rd.CloseSession(id) {
				closed++
			}
		}
		log.Printf("rebalance: local=%d avg=%.1f closed=%d", local, avg, closed)
	}
}

func split(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func must[T any](v T, err error) T {
	if err != nil {
		log.Fatal(err)
	}
	return v
}

func init() {
	if os.Getenv("GOMAXPROCS") == "" {
		runtime.GOMAXPROCS(runtime.NumCPU())
	}
}
