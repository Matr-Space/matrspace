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

package mirror

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/oci"
)

// 包的范围（--packages）。
const (
	// ScopePresent 是在端点里（Push：在某个源里）至少有一个制品的包；这些包的其余制品缺了算失败。
	ScopePresent = "present"
	// ScopeAll 是清单里的全部包：“全部制品”意味着缺一个包也算失败（出口标准第 5 条）。
	ScopeAll = "all"
	// ScopeList 是点名的包。
	ScopeList = "list"
)

var (
	// ErrNoManifest 表示端点里没有版本清单（或没有所要的版本）。
	ErrNoManifest = errors.New("mirror: no release manifest")
	// ErrVersionAmbiguous 表示端点里有多个版本，要用 --version 指明。
	ErrVersionAmbiguous = errors.New("mirror: more than one version; choose one with --version")
	// ErrDifferentBuilds 表示几个源里同一版本的清单 digest 不同：包来自不同的构建。
	ErrDifferentBuilds = errors.New("mirror: packages from different builds")
	// ErrUnknownPackage 表示点名的包不在清单里。
	ErrUnknownPackage = errors.New("mirror: unknown package")
	// ErrIncomplete 表示范围内的包缺了制品（复制之前就发现）。
	ErrIncomplete = errors.New("mirror: packages are incomplete")
	// ErrPushFailed 表示有制品没有复制成功（清单因此没有复制）。
	ErrPushFailed = errors.New("mirror: push failed")
	// ErrVerifyFailed 表示有制品没有通过核对。
	ErrVerifyFailed = errors.New("mirror: verification failed")
)

// Selection 是 --packages 的取值。
type Selection struct {
	Mode  string
	Names []string
}

// ParsePackages 解析 --packages：present、all，或逗号分隔的包名。
func ParsePackages(s string) (Selection, error) {
	switch s = strings.TrimSpace(s); s {
	case ScopePresent, ScopeAll:
		return Selection{Mode: s}, nil
	case "":
		return Selection{}, errors.New("mirror: empty --packages")
	}
	var names []string
	for n := range strings.SplitSeq(s, ",") {
		n = strings.TrimSpace(n)
		if n == "" {
			return Selection{}, fmt.Errorf("mirror: empty package name in %q", s)
		}
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	return Selection{Mode: ScopeList, Names: names}, nil
}

func (s Selection) String() string {
	if s.Mode == ScopeList {
		return strings.Join(s.Names, ",")
	}
	return s.Mode
}

// selectPackages 按范围选出包。present 时 has(包) 报告包里是否至少有一个制品在场。
func selectPackages(ctx context.Context, m *manifest.Manifest, sel Selection, def string, has func(context.Context, string) (bool, error)) ([]string, error) {
	mode := sel.Mode
	if mode == "" {
		mode = def
	}
	var out []string
	switch mode {
	case ScopeAll:
		for _, p := range m.Packages {
			out = append(out, p.Name)
		}
	case ScopeList:
		for _, n := range sel.Names {
			if _, ok := m.FindPackage(n); !ok {
				return nil, fmt.Errorf("%w: %s is not in the release manifest of %s", ErrUnknownPackage, n, m.Version)
			}
			out = append(out, n)
		}
	case ScopePresent:
		for _, p := range m.Packages {
			ok, err := has(ctx, p.Name)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, p.Name)
			}
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("%w: no package of %s is present", ErrIncomplete, m.Version)
		}
	default:
		return nil, fmt.Errorf("mirror: unknown package scope %q", mode)
	}
	return out, nil
}

// exists 判断制品 a 在端点 ep 里（按 digest）。仓库或制品不存在都算不在；别的错误原样返回。
func exists(ctx context.Context, ep oci.Endpoint, a manifest.Artifact) (bool, error) {
	repo, err := ep.Repo(a.Repository)
	if err != nil {
		return false, err
	}
	ok, err := repo.Exists(ctx, a.Descriptor())
	if err != nil {
		if Reason(err) == ReasonMissing {
			return false, nil
		}
		return false, fmt.Errorf("mirror: check %s in %s: %w", a.Name, ep.RepoRef(a.Repository), err)
	}
	return ok, nil
}
