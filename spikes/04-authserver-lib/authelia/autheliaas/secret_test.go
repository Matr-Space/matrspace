package autheliaas

import (
	"bytes"
	"context"
	"testing"
	"time"

	"authelia.com/provider/oauth2"
	"authelia.com/provider/oauth2/compose"

	"spike.local/authserverlib/internal/harness"
)

// TestGlobalSecret 核对 authelia 授权码的 HMAC 全局密钥：各副本必须相同；轮换时旧值放进 RotatedGlobalSecrets，
// 轮换前签出的授权码仍能兑换；存储键（签名部分）不随密钥变。不用 envtest，只用库的策略本身。
func TestGlobalSecret(t *testing.T) {
	r := harness.NewRec(t, lib, "global-secret")
	ctx := context.Background()
	a, b := bytes.Repeat([]byte{0xa1}, 32), bytes.Repeat([]byte{0xb2}, 32)
	strat := func(cur []byte, rotated ...[]byte) interface {
		GenerateAuthorizeCode(context.Context, oauth2.Requester) (string, string, error)
		ValidateAuthorizeCode(context.Context, oauth2.Requester, string) error
		AuthorizeCodeSignature(context.Context, string) string
	} {
		return compose.NewOAuth2HMACStrategy(&oauth2.Config{GlobalSecret: cur, RotatedGlobalSecrets: rotated})
	}
	req := &oauth2.Request{RequestedAt: time.Now().UTC(), Session: NewSession()}

	old := strat(a)
	code, sig, err := old.GenerateAuthorizeCode(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	r.Check("同一密钥的副本：授权码验过", old.ValidateAuthorizeCode(ctx, req, code) == nil, "")
	err = strat(b).ValidateAuthorizeCode(ctx, req, code)
	r.Check("密钥不同的副本：授权码验不过（所以各副本必须共享）", err != nil, "%v", err)
	rot := strat(b, a)
	err = rot.ValidateAuthorizeCode(ctx, req, code)
	r.Check("轮换后（新密钥在用、旧密钥在 RotatedGlobalSecrets）：轮换前的授权码仍验过", err == nil, "%v", err)
	r.Check("存储键（签名部分）与当前密钥无关", rot.AuthorizeCodeSignature(ctx, code) == sig, "")
	code2, _, err := rot.GenerateAuthorizeCode(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	err = old.ValidateAuthorizeCode(ctx, req, code2)
	r.Check("新密钥签的授权码，只有旧密钥的副本验不过（轮换要先让各副本都认识新密钥）", err != nil, "%v", err)
	err = strat(a, b).ValidateAuthorizeCode(ctx, req, code2)
	r.Check("待用：新密钥先只放进 RotatedGlobalSecrets（旧密钥仍在用），新密钥签的授权码验过", err == nil, "%v", err)
	err = strat(b).ValidateAuthorizeCode(ctx, req, code)
	r.Check("旧密钥从 RotatedGlobalSecrets 移除后，轮换前的授权码验不过", err != nil, "%v", err)
}
