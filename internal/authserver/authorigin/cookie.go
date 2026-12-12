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

package authorigin

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"matrspace.com/matrspace/internal/authserver"
)

// 认证源的 cookie（MCP 规格第 8 节）。都带 __Host- 前缀：只能由本主机以 Secure、Path=/、不带 Domain 写入，
// 兄弟子域名写不进来，双重提交才成立。
const (
	// CookieName 是认证源的会话 cookie：HttpOnly、Secure、SameSite=Lax、Path=/。客户端在浏览器里打开授权
	// 页是跨站的顶层 GET，Lax 下照样带上。
	CookieName = "__Host-matr-authn"
	// CSRFCookieName 是同意表单与登出的双重提交 cookie。页面由服务端渲染、没有脚本，所以它也是 HttpOnly：
	// 令牌由服务端写进表单的隐藏字段。
	CSRFCookieName = "__Host-matr-authn-csrf"
	// CSRFField 是表单里双重提交的字段名；不是表单的请求用请求头 authserver.CSRFHeaderName。
	CSRFField = "csrf"
)

// cookieFormat 是会话 cookie 的格式前缀：a1.<密钥标识>.<base64url(随机数 ‖ AES-256-GCM 密文)>。密钥标识放在
// 外面，环里有几把密钥（以后轮换，RFC 0001 §7.4）时按它挑；与主入口的 v1. 格式不同，附加数据也不同。
const cookieFormat = "a1."

// maxCookieLen 是会话 cookie 值的长度上限：浏览器对单个 cookie 的上限约 4 KiB，会话的内容远小于它。
const maxCookieLen = 4096

// ErrInvalidCookie 表示会话 cookie 无法解密、格式不对、内容不全或已过期。
var ErrInvalidCookie = errors.New("invalid or expired auth origin session")

// cookieCodec 用 session 用途的密钥环认证加密认证源的会话（附加数据是 cookie 名，MCP 规格第 8 节）。
// 与主入口的 authserver.SessionCodec 同一把密钥、同一种内容；附加数据不同，两边的 cookie 不能互换。
type cookieCodec struct {
	ring authserver.SymmetricRing
}

func aeadFor(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func (c cookieCodec) encode(s authserver.Session) (string, error) {
	key, kid, err := c.ring.Active()
	if err != nil {
		return "", fmt.Errorf("auth origin session key: %w", err)
	}
	if kid == "" || strings.Contains(kid, ".") {
		return "", fmt.Errorf("auth origin session key id %q is not usable in a cookie", kid)
	}
	aead, err := aeadFor(key)
	if err != nil {
		return "", err
	}
	s.KeyID = kid
	plain, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := aead.Seal(nonce, nonce, plain, []byte(CookieName))
	return cookieFormat + kid + "." + base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (c cookieCodec) decode(value string, now time.Time) (*authserver.Session, error) {
	if len(value) > maxCookieLen {
		return nil, ErrInvalidCookie
	}
	rest, ok := strings.CutPrefix(value, cookieFormat)
	if !ok {
		return nil, ErrInvalidCookie
	}
	kid, data, ok := strings.Cut(rest, ".")
	if !ok || kid == "" {
		return nil, ErrInvalidCookie
	}
	key, ok := c.ring.Lookup(kid)
	if !ok {
		return nil, ErrInvalidCookie
	}
	sealed, err := base64.RawURLEncoding.DecodeString(data)
	if err != nil {
		return nil, ErrInvalidCookie
	}
	aead, err := aeadFor(key)
	if err != nil || len(sealed) < aead.NonceSize() {
		return nil, ErrInvalidCookie
	}
	plain, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], []byte(CookieName))
	if err != nil {
		return nil, ErrInvalidCookie
	}
	var s authserver.Session
	if err := json.Unmarshal(plain, &s); err != nil {
		return nil, ErrInvalidCookie
	}
	if s.KeyID != kid || s.ID == "" || s.UserName == "" || s.UserUID == "" {
		return nil, ErrInvalidCookie
	}
	if t := now.Unix(); t >= s.Expiry || t >= s.IdleExp {
		return nil, ErrInvalidCookie
	}
	return &s, nil
}

func setSessionCookie(w http.ResponseWriter, value string, expiry time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: CookieName, Value: value, Path: "/", Expires: expiry,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
}

func setCSRFCookie(w http.ResponseWriter, value string, expiry time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: CSRFCookieName, Value: value, Path: "/", Expires: expiry,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
}

func clearCookies(w http.ResponseWriter) {
	for _, name := range []string{CookieName, CSRFCookieName} {
		http.SetCookie(w, &http.Cookie{
			Name: name, Value: "", Path: "/", MaxAge: -1,
			HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
		})
	}
}

// csrfTokenLen 是 CSRF 令牌的字节数（base64url 之后 32 个字符）。
const csrfTokenLen = 24

func newCSRFToken() string {
	b := make([]byte, csrfTokenLen)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// validCSRFToken 判断 cookie 里的值像不像本包写的令牌（长度与字符集），不像的当作没有。
func validCSRFToken(v string) bool {
	if len(v) != base64.RawURLEncoding.EncodedLen(csrfTokenLen) {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(v)
	return err == nil
}

// equalToken 常数时间比较两个非空的令牌。
func equalToken(a, b string) bool {
	return a != "" && b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
