/*
Copyright 2026 The MatrSpace Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package jws

import (
	"context"
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/assertion/assertiontest"
)

func setup(t *testing.T) (*Issuer, *Verifier, time.Time) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	clock := func() time.Time { return now }
	return &Issuer{KeyID: "k1", Key: priv, Now: clock},
		&Verifier{Keys: StaticKeys{"k1": pub}, Now: clock}, now
}

func claimsFor(binding assertion.RequestBinding, id string) assertion.Claims {
	return assertion.Claims{
		Issuer:      "https://hub.example",
		Audience:    assertion.Audience("c-1"),
		Subject:     "matr:user:alice",
		UID:         "u-1",
		Groups:      []string{"matr:authenticated", "matr:global:platform-admin"},
		Channel:     assertion.ChannelConsole,
		Credential:  assertion.CredentialSession,
		ID:          id,
		RequestID:   "r",
		RequestHash: binding.Hash(),
	}
}

func TestRoundTripAndChecks(t *testing.T) {
	iss, ver, _ := setup(t)
	ctx := context.Background()
	v := assertiontest.Vectors[0]
	b := v.Binding()

	s, err := iss.Issue(ctx, claimsFor(b, "r.1"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := ver.Verify(ctx, s.Token, "c-1", b)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if got.Subject != "matr:user:alice" || got.Version != assertion.Version {
		t.Fatalf("unexpected claims %+v", got)
	}
	// 重放。
	if _, err := ver.Verify(ctx, s.Token, "c-1", b); !errors.Is(err, ErrReplay) {
		t.Fatalf("replay: got %v", err)
	}

	cases := []struct {
		name    string
		mutate  func(*assertion.Claims)
		aud     assertion.ClusterID
		binding assertion.RequestBinding
		want    error
	}{
		{name: "audience", aud: "c-2", binding: b, want: ErrAudience},
		{name: "binding", aud: "c-1", binding: assertion.RequestBinding{Method: "DELETE", Target: "/x"}, want: ErrBinding},
		{name: "system group", aud: "c-1", binding: b, mutate: func(c *assertion.Claims) { c.Groups = append(c.Groups, "system:masters") }, want: ErrClaimValues},
		{name: "extension credential", aud: "c-1", binding: b, mutate: func(c *assertion.Claims) { c.Credential = assertion.CredentialExtension }, want: ErrClaimValues},
		{name: "lifetime", aud: "c-1", binding: b, mutate: func(c *assertion.Claims) { c.ExpiresAt = c.IssuedAt + 3600 }, want: ErrLifetime},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := claimsFor(b, "r.case."+string(rune('a'+i)))
			c.IssuedAt = 1_800_000_000
			if tc.mutate != nil {
				tc.mutate(&c)
			}
			s, err := iss.Issue(ctx, c)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ver.Verify(ctx, s.Token, tc.aud, tc.binding); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestRejectsTamperingAndOtherAlgs(t *testing.T) {
	iss, ver, _ := setup(t)
	ctx := context.Background()
	b := assertiontest.Vectors[0].Binding()
	s, err := iss.Issue(ctx, claimsFor(b, "r.2"))
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(s.Token, ".")
	// 换成 alg=none 的头。
	none := b64.EncodeToString([]byte(`{"alg":"none","kid":"k1","typ":"matr-assertion+jwt"}`))
	if _, err := ver.Verify(ctx, none+"."+parts[1]+"."+parts[2], "c-1", b); !errors.Is(err, ErrMalformed) {
		t.Fatalf("alg none: %v", err)
	}
	// 改声明。
	forged := b64.EncodeToString([]byte(strings.Replace(mustDecode(t, parts[1]), "alice", "admin", 1)))
	if _, err := ver.Verify(ctx, parts[0]+"."+forged+"."+parts[2], "c-1", b); !errors.Is(err, ErrSignature) {
		t.Fatalf("forged: %v", err)
	}
	// 过期。
	ver.Now = func() time.Time { return time.Unix(1_800_000_000, 0).Add(time.Hour) }
	if _, err := ver.Verify(ctx, s.Token, "c-1", b); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired: %v", err)
	}
}

func mustDecode(t *testing.T, s string) string {
	t.Helper()
	b, err := b64.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
