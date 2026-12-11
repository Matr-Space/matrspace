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

// Package version 给出五个二进制共用的构建信息：版本、提交、构建时间；带发布验签的二进制（引用了
// internal/supplychain/trust 的 matrctl、matr-hostagent）另有编进去的信任根指纹（实现规格 supplychain §3.3）。
//
// 构建时用 -ldflags 注入，例如：
//
//	PKG=matrspace.com/matrspace/internal/version
//	go build -ldflags "-X $PKG.gitVersion=v0.3.0 -X $PKG.gitCommit=$(git rev-parse --short HEAD) \
//	    -X $PKG.buildDate=$(date -u +%Y-%m-%dT%H:%M:%SZ)" ./cmd/...
//
// 根 Makefile 的 GO_LDFLAGS 就是这样注入的；这是唯一的注入路径，main 包里不另设版本变量。
//
// 没有注入时：版本是 v0.0.0-dev；提交先取 Go 工具链写进二进制的 vcs.revision（在 git
// 工作树里构建时才有），仍没有就是 unknown；构建时间是 unknown。
package version

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"sync"
)

// Unknown 是取不到的字段的取值，例如没有 git 时的提交。
const Unknown = "unknown"

// DefaultVersion 是没有注入版本时的取值。
const DefaultVersion = "v0.0.0-dev"

// 以下三个变量由 -ldflags "-X matrspace.com/matrspace/internal/version.<名>=<值>" 注入。
// -X 只对未初始化或以字符串常量初始化的 string 变量生效，所以不要改成函数调用的结果。
var (
	gitVersion = DefaultVersion
	gitCommit  = Unknown
	buildDate  = Unknown
)

// Info 是一个二进制的构建信息。
type Info struct {
	// GitVersion 是版本号，如 v0.3.0。
	GitVersion string `json:"gitVersion"`
	// GitCommit 是构建所用的提交；没有 git 时为 unknown。
	GitCommit string `json:"gitCommit"`
	// BuildDate 是构建时间（UTC，RFC 3339）；没有注入时为 unknown。
	BuildDate string `json:"buildDate"`
	// GoVersion 是构建所用的 Go 版本。
	GoVersion string `json:"goVersion"`
	// Platform 是 GOOS/GOARCH。
	Platform string `json:"platform"`
	// TrustRoots 是编进二进制的发布根公钥指纹（sha256:<hex>）。只有带发布验签的二进制有这一项；
	// 没有内置根（密钥仪式之前）时是空列表。
	TrustRoots []string `json:"trustRoots,omitzero"`
	// DevTrustRootsAllowed 表示这个二进制是否接受开发根公钥（--dev-trust-root）。只有带发布验签的
	// 二进制有这一项；发布构建必须为 false，build.sh 核对。
	DevTrustRootsAllowed *bool `json:"devTrustRootsAllowed,omitzero"`
	// TrustRootsError 是内置根公钥解析失败的原因；正常构建里不会出现（单元测试守着）。
	TrustRootsError string `json:"trustRootsError,omitempty"`
}

// TrustInfo 是带发布验签的二进制登记的信任根信息。
type TrustInfo struct {
	// Roots 是内置根公钥的指纹。
	Roots []string
	// DevRootsAllowed 表示接受开发根公钥。
	DevRootsAllowed bool
	// Error 是内置根公钥解析失败的原因。
	Error string
}

var (
	trustMu sync.Mutex
	trustFn func() TrustInfo
)

// RegisterTrust 登记信任根信息的来源，由 internal/supplychain/trust 在 init 里调用：只有链接了它的
// 二进制在版本信息里有信任根，其余二进制的输出不变。
func RegisterTrust(f func() TrustInfo) {
	trustMu.Lock()
	defer trustMu.Unlock()
	trustFn = f
}

func registeredTrust() func() TrustInfo {
	trustMu.Lock()
	defer trustMu.Unlock()
	return trustFn
}

// Get 返回当前二进制的构建信息。
func Get() Info {
	v := gitVersion
	if v == "" {
		v = DefaultVersion
	}

	commit := gitCommit
	if commit == "" || commit == Unknown {
		commit = vcsRevision()
	}

	date := buildDate
	if date == "" {
		date = Unknown
	}

	info := Info{
		GitVersion: v,
		GitCommit:  commit,
		BuildDate:  date,
		GoVersion:  runtime.Version(),
		Platform:   runtime.GOOS + "/" + runtime.GOARCH,
	}
	if f := registeredTrust(); f != nil {
		t := f()
		info.TrustRoots = append([]string{}, t.Roots...)
		info.DevTrustRootsAllowed = &t.DevRootsAllowed
		info.TrustRootsError = t.Error
	}
	return info
}

// String 返回一行便于人读的构建信息。带发布验签的二进制另写信任根个数；接受开发根公钥时醒目标出。
func (i Info) String() string {
	s := fmt.Sprintf("%s (commit %s, built %s, %s, %s)",
		i.GitVersion, i.GitCommit, i.BuildDate, i.GoVersion, i.Platform)
	if i.DevTrustRootsAllowed != nil {
		s += fmt.Sprintf(", %d trust root(s)", len(i.TrustRoots))
		if *i.DevTrustRootsAllowed {
			s += ", DEV TRUST ROOTS ALLOWED"
		}
	}
	return s
}

// Print 返回带二进制名的一行构建信息，供各二进制的 --version 与 version 子命令输出。
func Print(binary string) string {
	return binary + " " + Get().String()
}

// vcsRevision 取 Go 工具链写进二进制的 vcs.revision；没有（不在 git 工作树里构建、或用了
// -buildvcs=false）时返回 Unknown。
func vcsRevision() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return Unknown
	}
	for _, s := range bi.Settings {
		if s.Key == "vcs.revision" && s.Value != "" {
			if len(s.Value) > 12 {
				return s.Value[:12]
			}
			return s.Value
		}
	}
	return Unknown
}
