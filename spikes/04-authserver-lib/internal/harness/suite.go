package harness

import (
	"os"
	"testing"
	"time"

	"spike.local/authserverlib/internal/keys"
	"spike.local/authserverlib/internal/kstore"
	"spike.local/authserverlib/internal/spec"
)

// NewKeySet 生成密钥：oidc 环里放三把（已退役、在用、待用），用来核对 ①–③。
func NewKeySet() *keys.Set {
	ks := keys.NewSet()
	ks.OIDC.Add(keys.Active)  // 第一把改为已退役
	ks.OIDC.Add(keys.Standby) // 待用
	return ks
}

func newTarget(t *testing.T, lib string, env *Env, c *Cluster) *Target {
	st, err := kstore.New(env.Cfg, spec.Namespace)
	if err != nil {
		t.Fatal(err)
	}
	return &Target{Lib: lib, Env: env, C: c, Store: st, HTTP: NewClient()}
}

// RunSuite 依次跑正确性场景：凭据、探测、密钥、一次性、轮换、直读、上限，以及读缓存的对照实验。
func RunSuite(t *testing.T, lib string) {
	env := StartEnv(t)
	ks := NewKeySet()
	tg := newTarget(t, lib, env, StartReplicas(t, env, ks, 3))
	var toks map[string]string
	t.Run("credentials", func(t *testing.T) { toks = Credentials(t, tg) })
	t.Run("probes", func(t *testing.T) { Probes(t, tg, toks) })
	t.Run("keys", func(t *testing.T) { Keys(t, tg, toks) })
	t.Run("code-race-same", func(t *testing.T) { CodeRace(t, tg, "same", 20, 100) })
	t.Run("code-race-cross", func(t *testing.T) { CodeRace(t, tg, "cross", 20, 100) })
	t.Run("refresh-race", func(t *testing.T) { RefreshRace(t, tg, 10, 50) })
	t.Run("direct-read", func(t *testing.T) { DirectControl(t, tg) })
	t.Run("limits", func(t *testing.T) { Limits(t, tg) })
	lag := 2 * time.Second
	lagged := newTarget(t, lib, env, StartReplicas(t, env, ks, 3, EnvReadLag+"="+lag.String()))
	t.Run("lagged-control", func(t *testing.T) { LaggedControl(t, lagged, lag) })
}

// RunLoad 在一套新的 envtest 上跑负载。时长取 SPIKE_LOAD_DURATION，默认 30 秒；判定用 10m。
func RunLoad(t *testing.T, lib string) {
	d := 30 * time.Second
	if v := os.Getenv("SPIKE_LOAD_DURATION"); v != "" {
		var err error
		if d, err = time.ParseDuration(v); err != nil {
			t.Fatal(err)
		}
	}
	env := StartEnv(t)
	tg := newTarget(t, lib, env, StartReplicas(t, env, NewKeySet(), 3))
	Load(t, tg, LoadOpts{Duration: d, LoginsPerSec: 20, RefreshPerSec: 50, Warm: 300})
}
