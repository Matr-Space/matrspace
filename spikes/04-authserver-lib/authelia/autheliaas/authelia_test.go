package autheliaas

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	gojose "github.com/go-jose/go-jose/v4"

	"spike.local/authserverlib/internal/creds"
	"spike.local/authserverlib/internal/harness"
	"spike.local/authserverlib/internal/keys"
	"spike.local/authserverlib/internal/spec"
)

const lib = "authelia"

func TestMain(m *testing.M) {
	if harness.ReplicaMain(Build) {
		return
	}
	os.Exit(m.Run())
}

// TestSuite 是正确性场景（3 个副本进程，envtest）。
func TestSuite(t *testing.T) { harness.RunSuite(t, lib) }

// TestLoad 是负载场景；设 SPIKE_LOAD_DURATION 才跑。
func TestLoad(t *testing.T) {
	if os.Getenv("SPIKE_LOAD_DURATION") == "" {
		t.Skip("设 SPIKE_LOAD_DURATION 才跑负载")
	}
	harness.RunLoad(t, lib)
}

// TestKidSelection 核对 ②：库验证自己签的令牌时按 kid 选钥（jwt.DefaultStrategy.Decode 经 Issuer 按 kid 取公钥）。
func TestKidSelection(t *testing.T) {
	r := harness.NewRec(t, lib, "keys-kid")
	ks := harness.NewKeySet()
	p := New(ks, NewStore(nil, ks, NewClients()))
	ctx := context.Background()
	var retired, standby *keys.Key
	for _, k := range ks.OIDC.Keys() {
		switch k.State {
		case keys.Retired:
			retired = k
		case keys.Standby:
			standby = k
		}
	}
	sign := func(with *keys.Key, kid string) string {
		s, err := gojose.NewSigner(gojose.SigningKey{Algorithm: gojose.ES256, Key: creds.OpaqueSigner{K: with}},
			(&gojose.SignerOptions{}).WithType("at+jwt").WithHeader("kid", kid))
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		b, _ := json.Marshal(map[string]any{"iss": spec.Issuer, "sub": "matr:user:alice", "aud": spec.MCPResource, "iat": now.Unix(), "exp": now.Add(time.Minute).Unix(), "jti": "x", "client_id": spec.ClientMCP})
		j, _ := s.Sign(b)
		out, _ := j.CompactSerialize()
		return out
	}
	_, err := p.Strategy.Decode(ctx, sign(retired, retired.ID))
	r.Check("② 已退役密钥签的令牌（kid 正确）能验过", err == nil, "%v", err)
	_, err = p.Strategy.Decode(ctx, sign(retired, standby.ID))
	r.Check("② 头里的 kid 与签名密钥不符时验不过（按 kid 选钥，不逐个尝试）", err != nil, "%v", err)
}
