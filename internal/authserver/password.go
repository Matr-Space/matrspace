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
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// 本地用户的口令哈希（v0.3.0-alpha.1，决定 R-4）：PBKDF2-HMAC-SHA256，60 万次迭代（OWASP 2023 的
// 建议值），16 字节随机盐，32 字节输出。格式 pbkdf2-sha256$<迭代次数>$<盐>$<哈希>，后两段是无填充的
// base64url。只用标准库，不引入新依赖。
const (
	passwordScheme     = "pbkdf2-sha256"
	passwordIterations = 600_000
	// MinPasswordLength 是口令的最短长度。
	MinPasswordLength = 10
	// MaxPasswordLength 是口令的最长长度，防止用超长口令拖慢 PBKDF2。
	MaxPasswordLength = 256
)

// ErrPasswordPolicy 表示口令不满足长度要求。
var ErrPasswordPolicy = fmt.Errorf("password must be %d to %d characters", MinPasswordLength, MaxPasswordLength)

// HashPassword 返回口令的哈希串。
func HashPassword(password string) (string, error) {
	if n := len([]rune(password)); n < MinPasswordLength || len(password) > MaxPasswordLength {
		return "", ErrPasswordPolicy
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk, err := pbkdf2.Key(sha256.New, password, salt, passwordIterations, 32)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	return fmt.Sprintf("%s$%d$%s$%s", passwordScheme, passwordIterations, enc.EncodeToString(salt), enc.EncodeToString(dk)), nil
}

// VerifyPassword 校验口令与哈希串，常数时间比较。
func VerifyPassword(hash, password string) (bool, error) {
	if len(password) > MaxPasswordLength {
		return false, nil
	}
	parts := strings.Split(hash, "$")
	if len(parts) != 4 || parts[0] != passwordScheme {
		return false, errors.New("unsupported password hash format")
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 100_000 || iter > 10_000_000 {
		return false, errors.New("invalid password hash iterations")
	}
	enc := base64.RawURLEncoding
	salt, err := enc.DecodeString(parts[2])
	if err != nil {
		return false, errors.New("invalid password hash salt")
	}
	want, err := enc.DecodeString(parts[3])
	if err != nil || len(want) != 32 {
		return false, errors.New("invalid password hash")
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
