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

package registry

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// BcryptCost 是 htpasswd 里 bcrypt 的代价（实现规格 supplychain §10；风险 12：zot 每个请求都比对一次，代价
// 越高大批推送越慢）。
const BcryptCost = 10

const (
	// generatedPasswordBytes 是生成口令的随机字节数：32 字节，base64url 编码后 43 个字符。
	generatedPasswordBytes = 32
	// minPasswordLen 与 maxPasswordLen 是接受的口令长度；bcrypt 只看前 72 个字节，更长的口令会被
	// golang.org/x/crypto/bcrypt 拒绝。
	minPasswordLen = 16
	maxPasswordLen = 72
)

var (
	// usernameRE 是仓库用户名：小写字母开头，htpasswd 的分隔符 : 与空白都不允许。
	usernameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	// passwordRE 是接受的口令字符：可见的 ASCII，没有空白与冒号（口令文件按行读，docker 的 config.json 与
	// 各种 --password-file 也都按一行处理）。
	passwordRE = regexp.MustCompile(`^[!-9;-~]+$`)
)

// Credential 是一个仓库用户。
type Credential struct {
	Username string
	Password string
}

// GeneratePassword 生成一个随机口令（32 字节随机数的 base64url，无填充）。
func GeneratePassword() (string, error) {
	b := make([]byte, generatedPasswordBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// CheckPassword 校验口令的格式。
func CheckPassword(p string) error {
	if len(p) < minPasswordLen || len(p) > maxPasswordLen {
		return fmt.Errorf("password length %d out of range (%d..%d)", len(p), minPasswordLen, maxPasswordLen)
	}
	if !passwordRE.MatchString(p) {
		return errors.New("password must be printable ASCII without spaces or colons")
	}
	return nil
}

// Htpasswd 渲染 htpasswd：每个用户一行 <用户名>:<bcrypt 哈希>，按给定顺序。
func Htpasswd(creds []Credential) ([]byte, error) {
	return renderHtpasswd(creds, nil)
}

// renderHtpasswd 同 Htpasswd，但 existing 里某个用户的哈希仍能验过它的口令时沿用那一行：bcrypt 每次加的盐
// 不同，重新哈希会让文件每次都变，安装时就会无谓地重启仓库。
func renderHtpasswd(creds []Credential, existing []byte) ([]byte, error) {
	if len(creds) == 0 {
		return nil, errors.New("htpasswd: no users")
	}
	old := ParseHtpasswd(existing)
	seen := map[string]bool{}
	var buf bytes.Buffer
	for _, c := range creds {
		if !usernameRE.MatchString(c.Username) {
			return nil, fmt.Errorf("htpasswd: invalid username %q", c.Username)
		}
		if seen[c.Username] {
			return nil, fmt.Errorf("htpasswd: duplicate user %q", c.Username)
		}
		seen[c.Username] = true
		if err := CheckPassword(c.Password); err != nil {
			return nil, fmt.Errorf("htpasswd: user %s: %w", c.Username, err)
		}
		hash, ok := old[c.Username]
		if !ok || !strings.HasPrefix(hash, "$2") || bcrypt.CompareHashAndPassword([]byte(hash), []byte(c.Password)) != nil {
			h, err := bcrypt.GenerateFromPassword([]byte(c.Password), BcryptCost)
			if err != nil {
				return nil, fmt.Errorf("htpasswd: user %s: %w", c.Username, err)
			}
			hash = string(h)
		}
		buf.WriteString(c.Username + ":" + hash + "\n")
	}
	return buf.Bytes(), nil
}

// ParseHtpasswd 读出 htpasswd 里的 用户名 → 哈希。与 zot 一样按行、按第一个冒号切分，没有冒号的行忽略。
func ParseHtpasswd(data []byte) map[string]string {
	out := map[string]string{}
	for line := range strings.Lines(string(data)) {
		line = strings.TrimRight(line, "\r\n")
		if user, hash, ok := strings.Cut(line, ":"); ok {
			out[user] = hash
		}
	}
	return out
}

// VerifyHtpasswd 判断 htpasswd 里 username 的 bcrypt 哈希能否验过 password（zot 的 htpasswd 认证做的同一件事）。
func VerifyHtpasswd(data []byte, username, password string) bool {
	hash, ok := ParseHtpasswd(data)[username]
	if !ok || !strings.HasPrefix(hash, "$2") {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}
