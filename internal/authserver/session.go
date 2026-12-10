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

package authserver

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

// 会话与 CSRF 的 cookie（RFC 0001 §6.2，决定 H-7）。
const (
	// SessionCookieName 是会话 cookie：HttpOnly、Secure、SameSite=Lax、Path=/。
	SessionCookieName = "__Host-matr-session"
	// CSRFCookieName 是双重提交的 CSRF cookie：脚本可读，Secure、Path=/。
	CSRFCookieName = "__Host-matr-csrf"
	// CSRFHeaderName 是非安全方法必须带的请求头，值等于 CSRFCookieName 的值。
	CSRFHeaderName = "X-CSRF-Token"
)

// 会话的有效期（RFC 0001 §6.1：空闲 2 小时，绝对 12 小时）。
const (
	SessionIdleTimeout     = 2 * time.Hour
	SessionAbsoluteTimeout = 12 * time.Hour
)

const sessionFormat = "v1."

// Session 是会话 cookie 里的内容（RFC 0001 §6.2）：会话 ID、用户 UID、认证时间、认证方式、身份源、
// 签发时间、空闲到期与绝对到期、密钥标识。不含组。
type Session struct {
	ID       string `json:"sid"`
	UserUID  string `json:"uid"`
	UserName string `json:"usr"`
	AuthTime int64  `json:"at"`
	Method   string `json:"amr"`
	Provider string `json:"idp"`
	IssuedAt int64  `json:"iat"`
	IdleExp  int64  `json:"iex"`
	Expiry   int64  `json:"exp"`
	KeyID    string `json:"kid"`
}

// SessionCodec 用 session 用途的密钥认证加密会话（AES-256-GCM，附加数据是 cookie 名）。
type SessionCodec struct {
	KeyID string
	aead  cipher.AEAD
}

// NewSessionCodec 用 32 字节的密钥构造编码器。
func NewSessionCodec(keyID string, key []byte) (*SessionCodec, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &SessionCodec{KeyID: keyID, aead: aead}, nil
}

// Encode 加密会话。
func (c *SessionCodec) Encode(s Session) (string, error) {
	s.KeyID = c.KeyID
	plain, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := c.aead.Seal(nonce, nonce, plain, []byte(SessionCookieName))
	return sessionFormat + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// ErrInvalidSession 表示 cookie 无法解密或已过期。
var ErrInvalidSession = errors.New("invalid or expired session")

// Decode 解密并校验到期。
func (c *SessionCodec) Decode(value string, now time.Time) (*Session, error) {
	raw, ok := strings.CutPrefix(value, sessionFormat)
	if !ok {
		return nil, ErrInvalidSession
	}
	sealed, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(sealed) < c.aead.NonceSize() {
		return nil, ErrInvalidSession
	}
	plain, err := c.aead.Open(nil, sealed[:c.aead.NonceSize()], sealed[c.aead.NonceSize():], []byte(SessionCookieName))
	if err != nil {
		return nil, ErrInvalidSession
	}
	var s Session
	if err := json.Unmarshal(plain, &s); err != nil {
		return nil, ErrInvalidSession
	}
	if s.KeyID != c.KeyID || s.ID == "" || s.UserName == "" {
		return nil, ErrInvalidSession
	}
	t := now.Unix()
	if t >= s.Expiry || t >= s.IdleExp {
		return nil, ErrInvalidSession
	}
	return &s, nil
}

// NewSession 构造一个刚登录的会话。
func NewSession(userName, userUID, method, provider string, now time.Time) Session {
	t := now.Unix()
	return Session{
		ID:       randomToken(18),
		UserUID:  userUID,
		UserName: userName,
		AuthTime: t,
		Method:   method,
		Provider: provider,
		IssuedAt: t,
		IdleExp:  now.Add(SessionIdleTimeout).Unix(),
		Expiry:   now.Add(SessionAbsoluteTimeout).Unix(),
	}
}

// NeedsRenewal 判断空闲期是否已过半（滑动续期，RFC 0001 §6.2）。
func (s *Session) NeedsRenewal(now time.Time) bool {
	return s.IdleExp-now.Unix() < int64(SessionIdleTimeout/time.Second)/2 && s.IdleExp < s.Expiry
}

// Renewed 返回续期后的会话：空闲到期顺延，绝对到期不变。
func (s *Session) Renewed(now time.Time) Session {
	n := *s
	n.IssuedAt = now.Unix()
	n.IdleExp = min(now.Add(SessionIdleTimeout).Unix(), s.Expiry)
	return n
}

// SetSessionCookie 写会话 cookie。
func SetSessionCookie(w http.ResponseWriter, value string, expiry time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookieName, Value: value, Path: "/",
		Expires: expiry, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
}

// SetCSRFCookie 写 CSRF cookie（脚本可读）。
func SetCSRFCookie(w http.ResponseWriter, value string, expiry time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: CSRFCookieName, Value: value, Path: "/",
		Expires: expiry, Secure: true, SameSite: http.SameSiteLaxMode,
	})
}

// ClearCookies 清除会话与 CSRF cookie。
func ClearCookies(w http.ResponseWriter) {
	for _, name := range []string{SessionCookieName, CSRFCookieName} {
		http.SetCookie(w, &http.Cookie{
			Name: name, Value: "", Path: "/", MaxAge: -1,
			HttpOnly: name == SessionCookieName, Secure: true, SameSite: http.SameSiteLaxMode,
		})
	}
}

// randomToken 返回 n 字节随机数的 base64url。
func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
