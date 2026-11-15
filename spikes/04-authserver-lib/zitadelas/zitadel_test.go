package zitadelas

import (
	"context"
	"os"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"

	"spike.local/authserverlib/internal/creds"
	"spike.local/authserverlib/internal/harness"
	"spike.local/authserverlib/internal/keys"
	"spike.local/authserverlib/internal/spec"
)

const lib = "zitadel"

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

// TestKidSelection 核对 ②：库验证自己签的令牌时按 kid 选钥。
// 做法：用密钥 A 签名、头里写 B 的 kid。按 kid 选钥则验不过；逐个尝试全部公钥则能验过。
func TestKidSelection(t *testing.T) {
	r := harness.NewRec(t, lib, "keys-kid")
	ks := harness.NewKeySet()
	st := &Storage{Keys: ks}
	v := op.NewAccessTokenVerifier(spec.Issuer, &op.OpenIDKeySet{Storage: st})
	ctx := context.Background()
	claims := func() map[string]any {
		now := time.Now()
		return map[string]any{"iss": spec.Issuer, "sub": "matr:user:alice", "aud": spec.MCPResource, "iat": now.Unix(), "exp": now.Add(time.Minute).Unix(), "jti": "x"}
	}
	var retired, standby *keys.Key
	for _, k := range ks.OIDC.Keys() {
		switch k.State {
		case keys.Retired:
			retired = k
		case keys.Standby:
			standby = k
		}
	}
	sign := func(signWith *keys.Key, kid string) string {
		s, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: creds.OpaqueSigner{K: signWith}},
			(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", kid))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := jsonMarshal(claims())
		j, _ := s.Sign(b)
		out, _ := j.CompactSerialize()
		return out
	}
	_, err := op.VerifyAccessToken[*oidc.AccessTokenClaims](ctx, sign(retired, retired.ID), v)
	r.Check("② 已退役密钥签的令牌（kid 正确）能验过", err == nil, "%v", err)
	_, err = op.VerifyAccessToken[*oidc.AccessTokenClaims](ctx, sign(retired, standby.ID), v)
	r.Check("② 头里的 kid 与签名密钥不符时验不过（按 kid 选钥，不逐个尝试）", err != nil, "%v", err)
}
