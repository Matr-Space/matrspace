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

package v1alpha1

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// 授权服务器状态对象（matr-identity 里的 Revocation、OAuthAuthorizationCode、OAuthPKCEChallenge）的对象名
// 由内容的哈希算出，不由调用方取名：同一内容只能有一个对象，“直接创建，已存在即判重”的原子语义靠 etcd
// 的对象名唯一性（RFC 0001 §8.2、§8.3）。对象名与标签里都不出现令牌、码或挑战本身。

// nameHashLen 是对象名里哈希的十六进制位数（160 位）。
const nameHashLen = 40

// labelHashLen 是标签值里哈希的十六进制位数（64 位）：只用于列出与筛选，碰撞只多列出对象。
const labelHashLen = 16

func hexSHA256(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(h[:])
}

// RevocationName 返回撤销条目的对象名：<小写类型>-<sha256(subject) 的前 40 位十六进制>。同一主体重复
// 撤销得到同一个名字，创建返回 AlreadyExists 即视为成功。
func RevocationName(t RevocationType, subject string) string {
	return strings.ToLower(string(t)) + "-" + hexSHA256(subject)[:nameHashLen]
}

// OAuthAuthorizationCodeName 返回授权码的对象名：c-<sha256(码签名) 的前 40 位十六进制>。signature 是授权
// 库给的码签名，不是码本身。
func OAuthAuthorizationCodeName(signature string) string {
	return "c-" + hexSHA256(signature)[:nameHashLen]
}

// OAuthPKCEChallengeName 返回 PKCE 重用记录的对象名：p-<sha256(clientID + "\n" + codeChallenge) 的前 40 位
// 十六进制>。
func OAuthPKCEChallengeName(clientID, codeChallenge string) string {
	return "p-" + hexSHA256(clientID, codeChallenge)[:nameHashLen]
}

// OAuthLabelValue 返回 LabelOAuthUser、LabelOAuthClient、LabelOAuthCode 的标签值：sha256(v) 的前 16 位
// 十六进制。
func OAuthLabelValue(v string) string {
	return hexSHA256(v)[:labelHashLen]
}
