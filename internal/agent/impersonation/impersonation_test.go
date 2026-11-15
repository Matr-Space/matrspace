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

package impersonation

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/assertion/assertiontest"
)

func TestNoopHandlerNotImplemented(t *testing.T) {
	var m Module = Noop{}
	if m.Name() != Name {
		t.Fatalf("Name() = %q，期望 %q", m.Name(), Name)
	}
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/k8s/api/v1/namespaces", nil))
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("空实现应返回 501，得到 %d", rec.Code)
	}
}

// TestRejectsInboundImpersonationHeaders 是硬约束 1 在 agent 一侧的占位（RFC 0001 §5.1 第 4 点）。
func TestRejectsInboundImpersonationHeaders(t *testing.T) {
	t.Skip("TODO(RFC 0001 §5.1)：经隧道到达的请求带 Impersonate-* 一律拒绝；出站请求头恰好等于白名单，待 impersonation 代理实现")
}

// TestAssertionAudienceMismatch 是硬约束 3 在 agent 一侧的占位（RFC 0001 §5.3 第 3 点）。
func TestAssertionAudienceMismatch(t *testing.T) {
	t.Skip("TODO(RFC 0001 §5.3)：受众不等于本集群 ID 的断言被拒绝，待断言校验实现")
}

// TestInboundRequestTargetMatchesVectors 是 rth 在 agent 一侧的黄金向量用例（与网关一侧共用
// internal/assertion/assertiontest）：agent 取收到的原始请求行（RequestURI，不解码、不重编码），
// 去掉端点前缀、读完请求体后算出的摘要等于向量的 rth（RFC 0001 §6.6 第 5 步）。
func TestInboundRequestTargetMatchesVectors(t *testing.T) {
	type observed struct {
		hash string
		err  error
	}
	got := make(chan observed, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		target, err := assertion.Target(r.RequestURI)
		if err != nil {
			got <- observed{err: err}
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			got <- observed{err: err}
			return
		}
		b := assertion.RequestBinding{Method: r.Method, ContentType: r.Header.Get("Content-Type"), Target: target}
		if len(body) > 0 {
			b.BodySHA256 = assertion.BodyDigest(body)
		}
		got <- observed{hash: b.Hash()}
	}))
	defer srv.Close()

	for _, v := range assertiontest.Vectors {
		t.Run(v.Name, func(t *testing.T) {
			// 直接写原始请求行，模拟网关经隧道写出的字节。
			conn, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", srv.Listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			var raw bytes.Buffer
			raw.WriteString(v.Method + " " + v.RequestURI + " HTTP/1.1\r\nHost: agent\r\nConnection: close\r\n")
			if v.ContentType != "" {
				raw.WriteString("Content-Type: " + v.ContentType + "\r\n")
			}
			if v.Body != nil {
				raw.WriteString("Content-Length: " + strconv.Itoa(len(v.Body)) + "\r\n")
			}
			raw.WriteString("\r\n")
			raw.Write(v.Body)
			if _, err := conn.Write(raw.Bytes()); err != nil {
				t.Fatal(err)
			}
			o := <-got
			if o.err != nil || o.hash != v.WantHash {
				t.Fatalf("agent 算出的 rth = %s（%v），期望 %s", o.hash, o.err, v.WantHash)
			}
		})
	}
}
