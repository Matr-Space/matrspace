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

package gateway

import (
	"crypto/tls"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"spike.local/impersonation/pkg/assertion"
	"spike.local/impersonation/pkg/pki"
)

// AgentCallMain 是 agentcall 子命令：扮演网关，直接向 agent 的内层端点发一个带断言的请求，
// 用来测 agent 一侧对 Audit-ID 与 Impersonate-* 的核对（RFC 0002 §9.5、RFC 0001 §5.1）。
func AgentCallMain(fs *flag.FlagSet, args []string) error {
	certDir := fs.String("pki", "pki", "")
	addr := fs.String("agent", "127.0.0.1:20511", "")
	id := fs.String("cluster-id", "", "")
	cs := fs.String("case", "ok", "ok | mismatch-audit-id | missing-audit-id | impersonate-header")
	target := fs.String("target", "/api/v1/namespaces/shop-storefront/configmaps/app-config", "")
	_ = fs.Parse(args)
	key, err := pki.LoadSigningKey(*certDir + "/assertion.key")
	if err != nil {
		return err
	}
	tc, err := pki.LoadPair(*certDir, "tunnel-client")
	if err != nil {
		return err
	}
	pool, err := pki.LoadPool(*certDir + "/ca.crt")
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	rid := newRequestID()
	c := &assertion.Claims{Ver: 1, Iss: "https://hub.v05.invalid", Aud: "matr:cluster:" + *id, Sub: "matr:user:alice", UID: "uid-alice",
		Groups: []string{"matr:authenticated", "matr:project:shop:storefront:developer"}, Chan: "console", Cred: "session",
		JTI: rid + ".1", RID: rid, RTH: assertion.Binding(http.MethodGet, "", *target, nil), Iat: now, Exp: now + 30}
	sig, err := assertion.Sign(key, "assertion-v05", c)
	if err != nil {
		return err
	}
	req, _ := http.NewRequest(http.MethodGet, "https://"+*addr+"/k8s"+*target, nil)
	req.Header.Set(assertion.HeaderName, sig)
	switch *cs {
	case "ok":
		req.Header.Set("Audit-ID", c.JTI)
	case "mismatch-audit-id":
		req.Header.Set("Audit-ID", "forged-"+c.JTI)
	case "missing-audit-id":
	case "impersonate-header":
		req.Header.Set("Audit-ID", c.JTI)
		req.Header.Set("Impersonate-Group", "system:masters")
	}
	cl := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{
		Certificates: []tls.Certificate{tc}, RootCAs: pool, ServerName: pki.AgentDNS(*id)}, ForceAttemptHTTP2: true}}
	resp, err := cl.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	msg := strings.TrimSpace(string(b))
	if len(msg) > 160 {
		msg = msg[:160]
	}
	fmt.Printf("case=%s jti=%s status=%d audit-id-response=%q body=%s\n", *cs, c.JTI, resp.StatusCode, resp.Header.Get("Audit-Id"), msg)
	return nil
}
