package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"k8s.io/client-go/rest"

	"spike.local/authserverlib/internal/keys"
	"spike.local/authserverlib/internal/kstore"
	"spike.local/authserverlib/internal/spec"
)

// 副本进程的环境变量。
const (
	EnvReplica    = "SPIKE_REPLICA"
	EnvKubeconfig = "SPIKE_KUBECONFIG"
	EnvKeys       = "SPIKE_KEYS"
	EnvAddr       = "SPIKE_ADDR"
	// EnvReadLag 非空时，授权码与授权记录改从“落后这么久的 watch 缓存”读（对照实验）。
	EnvReadLag = "SPIKE_READ_LAG"
)

// ReplicaConfig 是一个副本进程拿到的配置。
type ReplicaConfig struct {
	Name  string
	Rest  *rest.Config
	Keys  *keys.Set
	Store *kstore.Store
}

// Server 是一个库的副本：Handler 处理全部端点。
type Server interface {
	Handler() http.Handler
}

// ReplicaMain 在 TestMain 里调用：设了 SPIKE_REPLICA 就作为副本进程运行，永不返回；否则返回 false。
func ReplicaMain(build func(ReplicaConfig) (http.Handler, error)) bool {
	name := os.Getenv(EnvReplica)
	if name == "" {
		return false
	}
	fail := func(err error) {
		fmt.Fprintf(os.Stderr, "replica %s: %v\n", name, err)
		os.Exit(2)
	}
	cfg, err := LoadKubeconfig(os.Getenv(EnvKubeconfig))
	if err != nil {
		fail(err)
	}
	ks, err := keys.Load(os.Getenv(EnvKeys))
	if err != nil {
		fail(err)
	}
	st, err := kstore.New(cfg, spec.Namespace)
	if err != nil {
		fail(err)
	}
	if lag := os.Getenv(EnvReadLag); lag != "" {
		d, err := time.ParseDuration(lag)
		if err != nil {
			fail(err)
		}
		lr, err := kstore.NewLaggedReader(context.Background(), cfg, spec.Namespace, d)
		if err != nil {
			fail(err)
		}
		st = st.WithReader(lr)
	}
	h, err := build(ReplicaConfig{Name: name, Rest: cfg, Keys: ks, Store: st})
	if err != nil {
		fail(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("/spike/debug", func(w http.ResponseWriter, r *http.Request) {
		calls := map[string]int64{}
		for _, k := range ks.OIDC.Keys() {
			if rm, ok := k.Signer.(*keys.Remote); ok {
				calls[k.ID] = rm.Calls.Load()
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"replica": name, "oidc_active": ks.OIDC.Active().ID, "oidc_sign_calls": calls,
			"store": map[string]int64{"creates": st.Stats.Creates.Load(), "updates": st.Stats.Updates.Load(), "deletes": st.Stats.Deletes.Load(), "gets": st.Stats.Gets.Load(), "lists": st.Stats.Lists.Load()},
		})
	})
	mux.Handle("/", h)
	srv := &http.Server{Addr: os.Getenv(EnvAddr), Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	fail(srv.ListenAndServe())
	return true
}

// Replica 是一个运行中的副本进程。
type Replica struct {
	Name string
	Base string
	cmd  *exec.Cmd
}

// Cluster 是一组副本。
type Cluster struct {
	Replicas []*Replica
	Keys     *keys.Set
	KeysFile string
	next     atomic.Uint64
}

// Bases 返回各副本的地址。
func (c *Cluster) Bases() []string {
	out := []string{}
	for _, r := range c.Replicas {
		out = append(out, r.Base)
	}
	return out
}

// Pick 轮流返回一个副本地址。
func (c *Cluster) Pick() string {
	return c.Replicas[int(c.next.Add(1))%len(c.Replicas)].Base
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// StartReplicas 用当前测试二进制启动 n 个副本进程，共享同一份密钥与同一个 apiserver。
func StartReplicas(t testing.TB, env *Env, ks *keys.Set, n int, extraEnv ...string) *Cluster {
	t.Helper()
	dir := t.TempDir()
	kf := filepath.Join(dir, "keys.json")
	if err := ks.Save(kf); err != nil {
		t.Fatal(err)
	}
	c := &Cluster{Keys: ks, KeysFile: kf}
	for i := 0; i < n; i++ {
		port, err := freePort()
		if err != nil {
			t.Fatal(err)
		}
		name := "r" + strconv.Itoa(i)
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		cmd.Env = append(os.Environ(), EnvReplica+"="+name, EnvKubeconfig+"="+env.Kubeconfig, EnvKeys+"="+kf,
			EnvAddr+"="+fmt.Sprintf("127.0.0.1:%d", port))
		cmd.Env = append(cmd.Env, extraEnv...)
		logf, err := os.Create(filepath.Join(dir, name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stdout, cmd.Stderr = logf, logf
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		r := &Replica{Name: name, Base: fmt.Sprintf("http://127.0.0.1:%d", port), cmd: cmd}
		c.Replicas = append(c.Replicas, r)
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
			_ = logf.Close()
			if t.Failed() {
				b, _ := os.ReadFile(logf.Name())
				t.Logf("replica %s log:\n%s", name, b)
			}
		})
	}
	deadline := time.Now().Add(60 * time.Second)
	for _, r := range c.Replicas {
		for {
			resp, err := http.Get(r.Base + "/healthz")
			if err == nil && resp.StatusCode == 200 {
				resp.Body.Close()
				break
			}
			if resp != nil {
				resp.Body.Close()
			}
			if time.Now().After(deadline) {
				t.Fatalf("replica %s not ready: %v", r.Name, err)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	return c
}
