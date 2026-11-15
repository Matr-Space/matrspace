// v03-load 是压测端与故障注入：
//
//   - 每个集群 -interactive 个交互流（请求 /echo，随机思考时间）与 -watches 条长连接 watch；
//   - 每个集群一个 1 秒一次的 /healthz 探测，记录不可用区间，用于“副本被杀后会话重新可用”的 P99；
//   - 每个响应与每条 watch 事件都核对集群 ID，不一致即串集群；
//   - 每 -chaos-every 随机断开 -chaos-pct% 的会话（经各网关副本的 /debug/close）；
//   - 每 -kill-every 执行一次 -kill-cmd（杀掉一个网关副本，由脚本负责重启）。
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"matrspace.com/matrspace/spikes/03-tunnel/pki"
)

var (
	frontends   = flag.String("frontends", "127.0.0.1:20321,127.0.0.1:20322,127.0.0.1:20323", "gateway frontends")
	admins      = flag.String("admins", "127.0.0.1:20331,127.0.0.1:20332,127.0.0.1:20333", "gateway admin addresses")
	agentAdmins = flag.String("agent-admins", "127.0.0.1:20345", "agent harness admin addresses")
	clusters    = flag.Int("clusters", 500, "number of clusters")
	interactive = flag.Int("interactive", 20, "interactive streams per cluster")
	thinkMin    = flag.Duration("think-min", 5*time.Second, "")
	thinkMax    = flag.Duration("think-max", 15*time.Second, "")
	payload     = flag.Int("size", 512, "echo payload bytes")
	freshPct    = flag.Int("fresh-pct", 20, "percent of interactive requests that use a dedicated tunnel connection (exec-like)")
	watches     = flag.Int("watches", 10, "long watches per cluster")
	watchIv     = flag.Duration("watch-interval", 5*time.Second, "")
	watchMin    = flag.Duration("watch-life-min", 3*time.Minute, "")
	watchMax    = flag.Duration("watch-life-max", 8*time.Minute, "")
	probeIv     = flag.Duration("probe-interval", time.Second, "")
	duration    = flag.Duration("duration", 10*time.Minute, "")
	chaosPct    = flag.Int("chaos-pct", 10, "percent of sessions to disconnect each chaos round (0 = off)")
	chaosEvery  = flag.Duration("chaos-every", time.Minute, "")
	killEvery   = flag.Duration("kill-every", 0, "run -kill-cmd at this interval (0 = off)")
	killCmd     = flag.String("kill-cmd", "", "command that kills one gateway replica and prints its ID")
	warmup      = flag.Duration("warmup", 30*time.Second, "ramp workers over this duration")
	outDir      = flag.String("out", "out", "output directory")
)

// hist 是 0.1 毫秒分辨率、上限 30 秒的直方图。
type hist struct {
	mu sync.Mutex
	b  []int64
	n  int64
}

func newHist() *hist { return &hist{b: make([]int64, 300001)} }

func (h *hist) add(d time.Duration) {
	i := int(d / (100 * time.Microsecond))
	if i >= len(h.b) {
		i = len(h.b) - 1
	}
	h.mu.Lock()
	h.b[i]++
	h.n++
	h.mu.Unlock()
}

func (h *hist) pct(p float64) float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.n == 0 {
		return 0
	}
	want := int64(math.Ceil(p * float64(h.n)))
	var acc int64
	for i, c := range h.b {
		acc += c
		if acc >= want {
			return float64(i) / 10
		}
	}
	return float64(len(h.b)-1) / 10
}

type counters struct {
	reqOK, req503, req502, reqOther, reqErr atomic.Int64
	frontendRetry                           atomic.Int64
	cross                                   atomic.Int64
	watchOpen, watchOpened, watchBreaks     atomic.Int64
	watchEnds, watchEvents, watchGaps       atomic.Int64
	probeOK, probeFail                      atomic.Int64
	truncated                               atomic.Int64 // 状态 200、响应体中途断开
}

type outage struct {
	Cluster    string
	Start, End int64 // 毫秒
}

type state struct {
	c       counters
	lat     *hist
	fes     []string
	clients []*http.Client
	logf    *log.Logger
	crossf  *log.Logger

	omu      sync.Mutex
	down     map[string]int64
	outages  []outage
	kills    []kill
	chaos    []int64
	chaosIDs map[string][]int64
}

type kill struct {
	At      int64
	Replica string
}

func main() {
	flag.Parse()
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *duration)
	defer cancel()

	lf := mustCreate(filepath.Join(*outDir, "load.log"))
	cf := mustCreate(filepath.Join(*outDir, "cross-cluster.log"))
	s := &state{
		lat: newHist(), fes: split(*frontends),
		logf: log.New(io.MultiWriter(os.Stdout, lf), "", log.LstdFlags|log.Lmicroseconds),
		crossf: log.New(cf, "", log.LstdFlags|log.Lmicroseconds),
		down: map[string]int64{}, chaosIDs: map[string][]int64{},
	}
	for range s.fes {
		var p http.Protocols
		p.SetUnencryptedHTTP2(true)
		tr := &http.Transport{Protocols: &p, MaxIdleConnsPerHost: 64,
			DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
			HTTP2:       &http.HTTP2Config{StrictMaxConcurrentRequests: false}}
		s.clients = append(s.clients, &http.Client{Transport: tr})
	}

	var wg sync.WaitGroup
	total := *clusters * (*interactive + *watches + 1)
	k := 0
	for i := 1; i <= *clusters; i++ {
		id := pki.ClusterID(i)
		start := func(f func()) {
			delay := time.Duration(int64(*warmup) * int64(k) / int64(total))
			k++
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case <-time.After(delay):
				case <-ctx.Done():
					return
				}
				f()
			}()
		}
		start(func() { s.probe(ctx, id) })
		for j := 0; j < *interactive; j++ {
			start(func() { s.interactiveLoop(ctx, id) })
		}
		for j := 0; j < *watches; j++ {
			start(func() { s.watchLoop(ctx, id) })
		}
	}
	if *chaosPct > 0 {
		go s.chaosLoop(ctx)
	}
	if *killEvery > 0 && *killCmd != "" {
		go s.killLoop(ctx)
	}
	go s.report(ctx)
	wg.Wait()
	s.final()
}

func (s *state) do(ctx context.Context, path string) (*http.Response, error) {
	order := rand.Perm(len(s.fes))
	var last error
	for _, i := range order {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+s.fes[i]+path, nil)
		resp, err := s.clients[i].Do(req)
		if err == nil {
			return resp, nil
		}
		last = err
		if ctx.Err() != nil {
			return nil, err
		}
		// 前端副本连不上（被杀）：换一个，相当于用户侧负载均衡的重试。
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" {
			s.c.frontendRetry.Add(1)
			continue
		}
		return nil, err
	}
	return nil, last
}

func (s *state) interactiveLoop(ctx context.Context, id string) {
	for {
		think := *thinkMin + time.Duration(rand.Int64N(int64(*thinkMax-*thinkMin)+1))
		select {
		case <-ctx.Done():
			return
		case <-time.After(think):
		}
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		st := time.Now()
		path := fmt.Sprintf("/clusters/%s/echo?size=%d", id, *payload)
		if rand.IntN(100) < *freshPct {
			path += "&v03fresh=1"
		}
		resp, err := s.do(rctx, path)
		if err != nil {
			cancel()
			if ctx.Err() == nil {
				s.c.reqErr.Add(1)
			}
			continue
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		cancel()
		switch {
		case err != nil:
			s.c.reqErr.Add(1)
		case resp.StatusCode == 200:
			var m struct {
				Cluster string `json:"cluster"`
			}
			if json.Unmarshal(body, &m) != nil || m.Cluster != id || resp.Header.Get("X-Cluster") != id {
				s.c.cross.Add(1)
				s.crossf.Printf("echo want=%s got=%s hdr=%s replica=%s", id, m.Cluster, resp.Header.Get("X-Cluster"), resp.Header.Get("X-V03-Replica"))
				continue
			}
			s.c.reqOK.Add(1)
			s.lat.add(time.Since(st))
		case resp.StatusCode == 503:
			s.c.req503.Add(1)
		case resp.StatusCode == 502:
			s.c.req502.Add(1)
		default:
			s.c.reqOther.Add(1)
		}
	}
}

func (s *state) watchLoop(ctx context.Context, id string) {
	// 错开首次打开，避免同一时刻到期。
	for ctx.Err() == nil {
		life := *watchMin + time.Duration(rand.Int64N(int64(*watchMax-*watchMin)+1))
		resp, err := s.do(ctx, fmt.Sprintf("/clusters/%s/watch?interval=%s&dur=%s", id, *watchIv, life))
		if err != nil || resp.StatusCode != 200 {
			if resp != nil {
				resp.Body.Close()
			}
			if ctx.Err() == nil {
				s.c.watchBreaks.Add(1)
			}
			sleep(ctx, time.Second+time.Duration(rand.Int64N(int64(time.Second))))
			continue
		}
		if resp.Header.Get("X-Cluster") != id {
			s.c.cross.Add(1)
			s.crossf.Printf("watch-open want=%s hdr=%s replica=%s", id, resp.Header.Get("X-Cluster"), resp.Header.Get("X-V03-Replica"))
		}
		s.c.watchOpen.Add(1)
		s.c.watchOpened.Add(1)
		opened := time.Now()
		sc := bufio.NewScanner(resp.Body)
		last := 0
		for sc.Scan() {
			var ev struct {
				Cluster string `json:"cluster"`
				Seq     int    `json:"seq"`
			}
			if json.Unmarshal(sc.Bytes(), &ev) != nil {
				s.c.truncated.Add(1) // 断在半行：不算串集群
				continue
			}
			if ev.Cluster != id {
				s.c.cross.Add(1)
				s.crossf.Printf("watch-event want=%s line=%q replica=%s", id, sc.Text(), resp.Header.Get("X-V03-Replica"))
				continue
			}
			if ev.Seq != last+1 {
				s.c.watchGaps.Add(1)
			}
			last = ev.Seq
			s.c.watchEvents.Add(1)
		}
		resp.Body.Close()
		s.c.watchOpen.Add(-1)
		if ctx.Err() != nil {
			return
		}
		// 到期正常结束（服务端按 dur 关闭）还是中途断开。
		if time.Since(opened) >= life-time.Second && sc.Err() == nil {
			s.c.watchEnds.Add(1)
		} else {
			s.c.watchBreaks.Add(1)
		}
		sleep(ctx, 200*time.Millisecond+time.Duration(rand.Int64N(int64(800*time.Millisecond))))
	}
}

func (s *state) probe(ctx context.Context, id string) {
	t := time.NewTicker(*probeIv)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			s.omu.Lock()
			if st, ok := s.down[id]; ok {
				s.outages = append(s.outages, outage{Cluster: id, Start: st, End: -1})
			}
			s.omu.Unlock()
			return
		case <-t.C:
		}
		rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		resp, err := s.do(rctx, "/clusters/"+id+"/healthz")
		ok := false
		if err == nil {
			b, rerr := io.ReadAll(resp.Body)
			resp.Body.Close()
			hdr := resp.Header.Get("X-Cluster")
			switch {
			case resp.StatusCode != 200:
			case hdr != "" && hdr != id, rerr == nil && string(b) != "ok "+id:
				// 串集群：响应头或完整的响应体来自别的集群。
				s.c.cross.Add(1)
				s.crossf.Printf("probe want=%s got=%q hdr=%s replica=%s", id, b, hdr, resp.Header.Get("X-V03-Replica"))
			case rerr != nil:
				// 响应体中途断开（会话断了）：算探测失败，不算串集群。
				s.c.truncated.Add(1)
			default:
				ok = true
			}
		}
		cancel()
		if ctx.Err() != nil {
			continue
		}
		now := time.Now().UnixMilli()
		s.omu.Lock()
		st, wasDown := s.down[id]
		switch {
		case ok && wasDown:
			delete(s.down, id)
			s.outages = append(s.outages, outage{Cluster: id, Start: st, End: now})
		case !ok && !wasDown:
			s.down[id] = now
		}
		s.omu.Unlock()
		if ok {
			s.c.probeOK.Add(1)
		} else {
			s.c.probeFail.Add(1)
		}
	}
}

func (s *state) chaosLoop(ctx context.Context) {
	t := time.NewTicker(*chaosEvery)
	defer t.Stop()
	c := &http.Client{Timeout: 10 * time.Second}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		n := *clusters * *chaosPct / 100
		perm := rand.Perm(*clusters)[:n]
		ids := make([]string, 0, n)
		for _, p := range perm {
			ids = append(ids, pki.ClusterID(p+1))
		}
		at := time.Now().UnixMilli()
		closed := 0
		for _, a := range split(*admins) {
			resp, err := c.Get("http://" + a + "/debug/close?ids=" + strings.Join(ids, ","))
			if err != nil {
				continue
			}
			var k int
			_, _ = fmt.Fscan(resp.Body, &k)
			resp.Body.Close()
			closed += k
		}
		s.omu.Lock()
		s.chaos = append(s.chaos, at)
		for _, id := range ids {
			s.chaosIDs[id] = append(s.chaosIDs[id], at)
		}
		s.omu.Unlock()
		s.logf.Printf("chaos: disconnect %d sessions requested, %d connections closed", n, closed)
	}
}

func (s *state) killLoop(ctx context.Context) {
	t := time.NewTicker(*killEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		at := time.Now().UnixMilli()
		out, err := exec.Command(*killCmd).CombinedOutput()
		r := strings.TrimSpace(string(out))
		s.omu.Lock()
		s.kills = append(s.kills, kill{At: at, Replica: r})
		s.omu.Unlock()
		s.logf.Printf("kill: %s err=%v", r, err)
	}
}

func (s *state) report(ctx context.Context) {
	sf := mustCreate(filepath.Join(*outDir, "stats.jsonl"))
	enc := json.NewEncoder(sf)
	c := &http.Client{Timeout: 5 * time.Second}
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	var lastOK int64
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		ok := s.c.reqOK.Load()
		rec := map[string]any{
			"ts": time.Now().Format(time.RFC3339), "reqOK": ok, "rps": float64(ok-lastOK) / 30,
			"req503": s.c.req503.Load(), "req502": s.c.req502.Load(), "reqErr": s.c.reqErr.Load(), "reqOther": s.c.reqOther.Load(),
			"cross": s.c.cross.Load(), "watchOpen": s.c.watchOpen.Load(), "watchBreaks": s.c.watchBreaks.Load(),
			"watchEvents": s.c.watchEvents.Load(), "probeFail": s.c.probeFail.Load(),
			"p50": s.lat.pct(0.5), "p99": s.lat.pct(0.99), "frontendRetry": s.c.frontendRetry.Load(),
		}
		lastOK = ok
		gws := map[string]any{}
		for _, a := range append(split(*admins), split(*agentAdmins)...) {
			resp, err := c.Get("http://" + a + "/debug/stats")
			if err != nil {
				gws[a] = "unreachable"
				continue
			}
			var m any
			_ = json.NewDecoder(resp.Body).Decode(&m)
			resp.Body.Close()
			gws[a] = m
		}
		rec["procs"] = gws
		_ = enc.Encode(rec)
		s.logf.Printf("ok=%d rps=%.0f 503=%d 502=%d err=%d cross=%d watchOpen=%d watchBreaks=%d probeFail=%d p50=%.1fms p99=%.1fms",
			ok, rec["rps"], rec["req503"], rec["req502"], rec["reqErr"], rec["cross"], rec["watchOpen"], rec["watchBreaks"], rec["probeFail"], rec["p50"], rec["p99"])
	}
}

func (s *state) final() {
	s.omu.Lock()
	defer s.omu.Unlock()
	// 每次杀副本：在杀之后 5 秒内开始不可用的集群，从杀的时刻到第一次探测成功的时长。
	type killRes struct {
		Replica          string
		At               string
		Affected         int
		Unrecovered      int
		P50, P99, MaxSec float64
	}
	var krs []killRes
	var allRec []float64
	for _, k := range s.kills {
		var rec []float64
		unrec := 0
		for _, o := range s.outages {
			if o.Start >= k.At-1000 && o.Start <= k.At+5000 {
				if o.End < 0 {
					unrec++
					continue
				}
				rec = append(rec, float64(o.End-k.At)/1000)
			}
		}
		sort.Float64s(rec)
		allRec = append(allRec, rec...)
		kr := killRes{Replica: k.Replica, At: time.UnixMilli(k.At).Format(time.RFC3339), Affected: len(rec) + unrec, Unrecovered: unrec}
		if len(rec) > 0 {
			kr.P50, kr.P99, kr.MaxSec = pctOf(rec, 0.5), pctOf(rec, 0.99), rec[len(rec)-1]
		}
		krs = append(krs, kr)
	}
	sort.Float64s(allRec)
	var odur []float64
	open := 0
	for _, o := range s.outages {
		if o.End < 0 {
			open++
			continue
		}
		odur = append(odur, float64(o.End-o.Start)/1000)
	}
	sort.Float64s(odur)
	sum := map[string]any{
		"duration": duration.String(), "clusters": *clusters,
		"reqOK": s.c.reqOK.Load(), "req503": s.c.req503.Load(), "req502": s.c.req502.Load(),
		"reqErr": s.c.reqErr.Load(), "reqOther": s.c.reqOther.Load(), "frontendRetry": s.c.frontendRetry.Load(),
		"crossCluster": s.c.cross.Load(),
		"latencyMs":    map[string]float64{"p50": s.lat.pct(0.5), "p90": s.lat.pct(0.9), "p99": s.lat.pct(0.99), "p999": s.lat.pct(0.999)},
		"watch": map[string]int64{"opened": s.c.watchOpened.Load(), "normalEnds": s.c.watchEnds.Load(),
			"breaks": s.c.watchBreaks.Load(), "events": s.c.watchEvents.Load(), "seqGaps": s.c.watchGaps.Load()},
		"probe":           map[string]int64{"ok": s.c.probeOK.Load(), "fail": s.c.probeFail.Load(), "truncated": s.c.truncated.Load()},
		"chaosRounds":     len(s.chaos),
		"kills":           krs,
		"killRecoveryAll": map[string]float64{"n": float64(len(allRec)), "p50": pctOf(allRec, 0.5), "p99": pctOf(allRec, 0.99), "max": last(allRec)},
		"outages":         map[string]float64{"n": float64(len(odur)), "openAtEnd": float64(open), "p50": pctOf(odur, 0.5), "p99": pctOf(odur, 0.99), "max": last(odur)},
	}
	b, _ := json.MarshalIndent(sum, "", "  ")
	_ = os.WriteFile(filepath.Join(*outDir, "summary.json"), b, 0o644)
	ob, _ := json.Marshal(s.outages)
	_ = os.WriteFile(filepath.Join(*outDir, "outages.json"), ob, 0o644)
	fmt.Println(string(b))
}

func pctOf(v []float64, p float64) float64 {
	if len(v) == 0 {
		return 0
	}
	return v[int(math.Ceil(p*float64(len(v))))-1]
}

func last(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	return v[len(v)-1]
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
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

func mustCreate(p string) *os.File {
	f, err := os.Create(p)
	if err != nil {
		log.Fatal(err)
	}
	return f
}
