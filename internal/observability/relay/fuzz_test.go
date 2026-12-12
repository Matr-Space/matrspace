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

package relay

import (
	"bufio"
	"crypto/sha256"
	"net/http"
	"strings"
	"testing"
	"time"
)

// FuzzBearerToken：Authorization 头来自集群网络里的任何人（go test 只跑种子；冒烟用
// go test -run '^$' -fuzz FuzzBearerToken ./internal/observability/relay/）。不变式：
//
//   - 不 panic，结果确定；
//   - 取到的令牌非空、不含空白，且是头值去掉方案名与分隔空格之后的剩余部分；
//   - 经 net/http 服务端读进来的请求，取令牌的结果与直接给头值相同。
func FuzzBearerToken(f *testing.F) {
	for _, s := range []string{
		"Bearer " + goodToken, "bearer x", "BEARER  x", "Bearer", "Bearer ", "Basic dXNlcjpwdw==",
		"Bearer a b", "Bearer\tx", "Bearer x\x00", "Bearer é", "", " Bearer x",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, v string) {
		h := http.Header{"Authorization": {v}}
		token, ok := bearerToken(h)
		token2, ok2 := bearerToken(h)
		if token != token2 || ok != ok2 {
			t.Fatal("结果不确定")
		}
		if ok {
			if token == "" || strings.ContainsAny(token, " \t\r\n") {
				t.Fatalf("令牌 %q 为空或带空白", token)
			}
			if !strings.HasSuffix(v, token) || !strings.EqualFold(v[:6], "Bearer") {
				t.Fatalf("令牌 %q 不是 %q 的剩余部分", token, v)
			}
		} else if token != "" {
			t.Fatalf("失败时返回了令牌 %q", token)
		}
		if strings.ContainsAny(v, "\r\n") {
			return // 换行会把头值拆成别的头，与直接给的头值没法比
		}
		raw := "POST " + WritePath + " HTTP/1.1\r\nHost: relay\r\nAuthorization: " + v + "\r\n\r\n"
		if req, err := http.ReadRequest(bufio.NewReader(strings.NewReader(raw))); err == nil {
			got, gotOK := bearerToken(req.Header)
			want, wantOK := bearerToken(http.Header{"Authorization": {strings.Trim(v, " \t")}})
			if got != want || gotOK != wantOK {
				t.Fatalf("经服务端读入：%q %v，直接给去掉首尾空白的头值：%q %v", got, gotOK, want, wantOK)
			}
		}
	})
}

// FuzzTokenParsing：令牌的形态检查与载荷的读取都面对任意字符串（复核之前读载荷来分路，载荷完全由调用方
// 决定）。不变式：不 panic；形态合格的令牌不超长、恰好三段；读出的 exp 在 1970 年之后、公元 10000 年之前，
// 与 tokenExpiry 一致；分路的结果确定，还没有令牌通过时总是第三路。
func FuzzTokenParsing(f *testing.F) {
	for _, s := range []string{
		jwt("seed", time.Time{}), jwt("seed", time.Unix(1800000000, 0)), "a.b.c", "a..c", "....", "",
		"eyJ9.eyJleHAiOjF9.c2ln", "eyJ9.eyJleHAiOiIxZTk5OTkifQ.c2ln", "eyJ9.eyJleHAiOi0xfQ.c2ln",
		strings.Repeat("A", MaxTokenBytes) + ".b.c",
		saJWT("seed", "sa-uid", time.Unix(1800000000, 0)),
		"eyJ9.eyJrdWJlcm5ldGVzLmlvIjp7InNlcnZpY2VhY2NvdW50Ijp7InVpZCI6MX19fQ.c2ln", // uid 是数字
		"eyJ9.eyJrdWJlcm5ldGVzLmlvIjpudWxsfQ.c2ln",                                 // kubernetes.io 是 null
	} {
		f.Add(s)
	}
	fresh := newTokenReviewAuthenticator(nil, DefaultMemberOptions(), time.Now, denyCacheSize)
	learned := newTokenReviewAuthenticator(nil, DefaultMemberOptions(), time.Now, denyCacheSize)
	uid := "sa-uid"
	learned.serviceAccountUID.Store(&uid)
	f.Fuzz(func(t *testing.T, token string) {
		if wellFormedToken(token) {
			if len(token) > MaxTokenBytes || strings.Count(token, ".") != 2 {
				t.Fatalf("形态合格的令牌 %q 超长或不是三段", token)
			}
		}
		c, ok := readClaims(token)
		if !ok && c != (claims{}) {
			t.Fatalf("读不出时返回了声明 %+v", c)
		}
		exp, expOK := tokenExpiry(token)
		if expOK != !c.exp.IsZero() || !exp.Equal(c.exp) {
			t.Fatalf("tokenExpiry = %v %v，readClaims 的 exp = %v", exp, expOK, c.exp)
		}
		if expOK && (exp.Unix() <= 0 || exp.Year() >= 10000) {
			t.Fatalf("exp = %v", exp)
		}
		key := sha256.Sum256([]byte(token))
		if l := fresh.classify(token, key); l != laneNew {
			t.Fatalf("还没有令牌通过时走了第 %d 路", l)
		}
		want := laneNew
		if ok && c.serviceAccountUID == uid {
			want = laneServiceAccount
		}
		if l := learned.classify(token, key); l != want {
			t.Fatalf("分路 = %d，期望 %d（声明 %+v）", l, want, c)
		}
	})
}

// FuzzParseRetryAfter：上游的 Retry-After 不可信（成员集群上来自 hub，hub 上来自写入代理）。不变式：
// 结果在 [0, maxRetryAfter]。
func FuzzParseRetryAfter(f *testing.F) {
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	for _, s := range []string{"", "0", "10", "-1", "1e9", "18446744073709551616", now.Format(http.TimeFormat), "Fri, 31 Dec 9999 23:59:59 GMT"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, v string) {
		if d := parseRetryAfter(v, now); d < 0 || d > maxRetryAfter {
			t.Fatalf("parseRetryAfter(%q) = %v", v, d)
		}
	})
}
