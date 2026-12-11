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

// Package trust 给出编进二进制的发布根公钥（总体设计 4.10；实现规格 supplychain §3.1、§3.3）。
//
// 根公钥是 roots/ 目录里的 *.pub，用 go:embed 编进 matrctl 与 matr-hostagent；校验发布版本清单与
// SHA256SUMS 只信它们，不信被校验的包里带的任何公钥。钥匙没有有效期：已镜像的发布版本永远可以校验
// （设计 4.10“供应链不可撤回”）。
//
// 开发构建可以另加根（--dev-trust-root / MATRCTL_DEV_TRUST_ROOT），只有用
//
//	-ldflags "-X matrspace.com/matrspace/internal/supplychain/trust.devTrustRootsAllowed=true"
//
// 构建的二进制接受；发布构建不带这一项，build.sh 核对 version 输出里的 devTrustRootsAllowed 为 false。
//
// 引用本包的二进制在 version 输出里多出 trustRoots（各根的指纹）与 devTrustRootsAllowed 两项。
package trust

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"embed"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"matrspace.com/matrspace/internal/supplychain/sigverify"
	"matrspace.com/matrspace/internal/version"
)

// DevTrustRootEnv 是开发构建里追加根公钥的环境变量（逗号分隔的 PEM 文件路径），与 --dev-trust-root 等价。
const DevTrustRootEnv = "MATRCTL_DEV_TRUST_ROOT"

// devTrustRootsAllowed 由开发构建的 -ldflags -X 设为 "true"。-X 只对以字符串常量初始化的 string 变量生效。
var devTrustRootsAllowed = ""

//go:embed roots
var rootsFS embed.FS

// ErrDevRootsNotAllowed 表示给了开发根公钥，但这个二进制不是开发构建。
var ErrDevRootsNotAllowed = errors.New("trust: dev trust roots are only accepted by development builds")

// PublicKey 是一把根公钥。
type PublicKey struct {
	// ID 是钥匙标识：内置根是文件名去掉 .pub（如 matrspace-root-2026），开发根是 dev:<文件名>。
	ID string
	// Key 是 ECDSA P-256 公钥。
	Key crypto.PublicKey
	// Fingerprint 是 sha256:<SPKI DER 的 SHA-256 十六进制>。
	Fingerprint string
	// Dev 表示它来自 --dev-trust-root，调用方每次使用都要告警。
	Dev bool
}

var embedded = sync.OnceValues(func() ([]PublicKey, error) { return loadRoots(rootsFS, "roots") })

func init() {
	version.RegisterTrust(func() version.TrustInfo {
		info := version.TrustInfo{DevRootsAllowed: DevTrustRootsAllowed()}
		roots, err := Roots()
		if err != nil {
			info.Error = err.Error()
		}
		for _, r := range roots {
			info.Roots = append(info.Roots, r.Fingerprint)
		}
		return info
	})
}

// Roots 返回编进二进制的根公钥，按标识排序。没有内置根（密钥仪式之前）时为空，发布验签因此一律失败。
func Roots() ([]PublicKey, error) {
	roots, err := embedded()
	return append([]PublicKey(nil), roots...), err
}

// DevTrustRootsAllowed 表示这个二进制是否接受开发根公钥。
func DevTrustRootsAllowed() bool { return devTrustRootsAllowed == "true" }

// WithDevRoots 返回内置根公钥加上 paths 里的开发根公钥（PEM 文件），按指纹去重。paths 为空时就是 Roots()；
// 非空而这个二进制不是开发构建时返回 ErrDevRootsNotAllowed。
func WithDevRoots(paths ...string) ([]PublicKey, error) {
	roots, err := Roots()
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return roots, nil
	}
	if !DevTrustRootsAllowed() {
		return nil, ErrDevRootsNotAllowed
	}
	seen := map[string]bool{}
	for _, r := range roots {
		seen[r.Fingerprint] = true
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("trust: read dev trust root: %w", err)
		}
		k, err := ParsePublicKeyPEM("dev:"+filepath.Base(p), b)
		if err != nil {
			return nil, err
		}
		if seen[k.Fingerprint] {
			continue
		}
		seen[k.Fingerprint] = true
		k.Dev = true
		roots = append(roots, k)
	}
	return roots, nil
}

// DevRootPathsFromEnv 读取 MATRCTL_DEV_TRUST_ROOT 里逗号分隔的路径。
func DevRootPathsFromEnv() []string {
	var out []string
	for _, p := range strings.Split(os.Getenv(DevTrustRootEnv), ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Material 把根公钥转成验签材料：每把钥匙不限有效期（发布验签永不过期，实现规格 supplychain §3.5）。
func Material(roots []PublicKey) sigverify.Material {
	var m sigverify.Material
	for _, r := range roots {
		m.Keys = append(m.Keys, sigverify.Key{ID: r.ID, PublicKey: r.Key})
	}
	return m
}

// Fingerprint 返回公钥的指纹 sha256:<hex>，与 openssl pkey -pubin -outform DER | sha256sum 的结果相同
// （RFC 0002 §4.3 “钉住的指纹”用的同一定义）。
func Fingerprint(pub crypto.PublicKey) (string, error) {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return "", fmt.Errorf("trust: marshal public key: %w", err)
	}
	sum := sha256.Sum256(der)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// ParsePublicKeyPEM 解析一把 PEM 格式（PUBLIC KEY）的 ECDSA P-256 公钥。
func ParsePublicKeyPEM(id string, b []byte) (PublicKey, error) {
	blk, rest := pem.Decode(b)
	if blk == nil || blk.Type != "PUBLIC KEY" {
		return PublicKey{}, fmt.Errorf("trust: %s: no PUBLIC KEY PEM block", id)
	}
	if extra, _ := pem.Decode(rest); extra != nil {
		return PublicKey{}, fmt.Errorf("trust: %s: more than one PEM block", id)
	}
	pub, err := x509.ParsePKIXPublicKey(blk.Bytes)
	if err != nil {
		return PublicKey{}, fmt.Errorf("trust: %s: %w", id, err)
	}
	// 只接受 P-256：签名与验签两端、cosign 与 openssl 的互通都按这一种验证过（决定 SC-1）。
	ec, ok := pub.(*ecdsa.PublicKey)
	if !ok || ec.Curve != elliptic.P256() {
		return PublicKey{}, fmt.Errorf("trust: %s: root keys must be ECDSA P-256, got %T", id, pub)
	}
	fp, err := Fingerprint(pub)
	if err != nil {
		return PublicKey{}, err
	}
	return PublicKey{ID: id, Key: pub, Fingerprint: fp}, nil
}

// loadRoots 读取 fsys 里 dir 下的 *.pub。
func loadRoots(fsys fs.FS, dir string) ([]PublicKey, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("trust: read embedded roots: %w", err)
	}
	var out []PublicKey
	seen := map[string]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".pub") {
			continue
		}
		b, err := fs.ReadFile(fsys, path.Join(dir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("trust: read embedded root %s: %w", e.Name(), err)
		}
		k, err := ParsePublicKeyPEM(strings.TrimSuffix(e.Name(), ".pub"), b)
		if err != nil {
			return nil, err
		}
		if other, dup := seen[k.Fingerprint]; dup {
			return nil, fmt.Errorf("trust: embedded roots %s and %s are the same key", other, k.ID)
		}
		seen[k.Fingerprint] = k.ID
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
