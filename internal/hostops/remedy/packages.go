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

package remedy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"matrspace.com/matrspace/internal/hostops"
	"matrspace.com/matrspace/internal/hostops/preflight"
)

// 包格式。
const (
	FormatDeb = "deb"
	FormatRPM = "rpm"
)

// binaryPackages 是 S-01 的宿主二进制所在的包（lifecycle §9.5 的表）：Ubuntu 24.04 与 Debian 13 一列，
// Rocky 9 与 Alma 9 一列。losetup、mount、cp 是 kubeadm 要的（实际上总在系统里）；iptables 与 ip、tc 是
// 平台重置时要的（决定 L-16）。这几个包要进 osrepo 的包列表（X1-10 追加到 P2.11 的列表里）。
var binaryPackages = map[string]map[string][]string{
	"iptables": {FormatDeb: {"iptables"}, FormatRPM: {"iptables-nft"}},
	"ip":       {FormatDeb: {"iproute2"}, FormatRPM: {"iproute"}},
	"tc":       {FormatDeb: {"iproute2"}, FormatRPM: {"iproute", "iproute-tc"}},
	"losetup":  {FormatDeb: {"mount"}, FormatRPM: {"util-linux"}},
	"mount":    {FormatDeb: {"mount"}, FormatRPM: {"util-linux"}},
	"cp":       {FormatDeb: {"coreutils"}, FormatRPM: {"coreutils"}},
}

// fixPackages 是其余修复要的包。
var fixPackages = map[string]map[string][]string{
	FixC02: {FormatRPM: {"container-selinux"}},
	FixT01: {FormatDeb: {"chrony"}, FormatRPM: {"chrony"}},
}

// PackageFormat 返回发行版用的包格式；不认的发行版返回空串。
func PackageFormat(o hostops.OSRelease) string {
	switch {
	case o.IsDebian():
		return FormatDeb
	case o.IsEL():
		return FormatRPM
	}
	return ""
}

// PackagesForBinaries 返回提供这些宿主二进制的包（去重、排序）。
func PackagesForBinaries(format string, binaries []string) ([]string, error) {
	var out []string
	for _, b := range binaries {
		pkgs, ok := binaryPackages[b][format]
		if !ok {
			return nil, fmt.Errorf("no %s package is known to provide %s", format, b)
		}
		for _, p := range pkgs {
			if !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	slices.Sort(out)
	return out, nil
}

// PackagesForFix 返回修复 fix 要装的包（S-01 以外）。
func PackagesForFix(format, fix string) []string {
	return slices.Clone(fixPackages[fix][format])
}

// AllPackages 返回某种格式下修复可能装的全部包（排序）：离线软件源的包列表至少要含这些（X1-10）。
func AllPackages(format string) []string {
	seen := map[string]bool{}
	for _, m := range []map[string]map[string][]string{binaryPackages, fixPackages} {
		for _, byFormat := range m {
			for _, p := range byFormat[format] {
				seen[p] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// installed 报告包是否已装。
func installed(ctx context.Context, pe *preflight.Env, format, pkg string) (bool, error) {
	switch format {
	case FormatRPM:
		out, err := pe.Exec.Run(ctx, "rpm", "-q", pkg)
		if err == nil {
			return true, nil
		}
		if strings.Contains(string(out), "is not installed") {
			return false, nil
		}
		return false, fmt.Errorf("rpm -q %s: %w", pkg, err)
	case FormatDeb:
		out, err := pe.Exec.Run(ctx, "dpkg-query", "-W", "-f=${Status}", pkg)
		s := strings.TrimSpace(string(out))
		if err == nil {
			return strings.HasSuffix(s, " installed"), nil
		}
		if strings.Contains(s, "no packages found") || strings.Contains(s, "not installed") {
			return false, nil
		}
		return false, fmt.Errorf("dpkg-query %s: %w", pkg, err)
	}
	return false, fmt.Errorf("unknown package format %q", format)
}

// installPackages 从离线软件源装还没装的包：先登记（OSPackage），再装，再核对。临时的源配置写在 TempDir
// 下的新目录里，只启用这一个源，用完删掉；不碰系统的源配置。返回装了的包。
func installPackages(ctx context.Context, e *Env, pe *preflight.Env, format string, pkgs []string) ([]string, error) {
	var need []string
	for _, p := range pkgs {
		ok, err := installed(ctx, pe, format, p)
		if err != nil {
			return nil, err
		}
		if !ok {
			need = append(need, p)
		}
	}
	if len(need) == 0 {
		return nil, nil
	}
	src := e.Packages
	if src == nil {
		return nil, fmt.Errorf("packages %s are needed but no osrepo package source was given", strings.Join(need, ", "))
	}
	if src.Format != format {
		return nil, fmt.Errorf("osrepo %s is %s, this host needs %s packages", src.Name, src.Format, format)
	}
	if err := checkRepoConfig(src); err != nil {
		return nil, err
	}
	for _, p := range need {
		if err := e.register(KindPackage, p, CategoryOSPackage, ""); err != nil {
			return nil, err
		}
	}
	base := e.TempDir
	if base == "" {
		base = os.TempDir()
	}
	tmp, err := os.MkdirTemp(base, "matr-osrepo-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	switch format {
	case FormatRPM:
		if err := os.WriteFile(filepath.Join(tmp, "matrspace-osrepo.repo"), src.Config, 0o600); err != nil {
			return nil, err
		}
		args := append([]string{"-y", "--disablerepo=*", "--enablerepo=matrspace-osrepo", "--setopt=reposdir=" + tmp,
			"--setopt=install_weak_deps=False", "install"}, need...)
		if _, err := run(ctx, pe, "dnf", args...); err != nil {
			return nil, err
		}
	case FormatDeb:
		list := filepath.Join(tmp, "sources.list")
		if err := os.WriteFile(list, src.Config, 0o600); err != nil {
			return nil, err
		}
		opts := []string{"-o", "Dir::Etc::sourcelist=" + list, "-o", "Dir::Etc::sourceparts=-", "-o", "APT::Get::List-Cleanup=0"}
		if _, err := run(ctx, pe, "env", append([]string{"DEBIAN_FRONTEND=noninteractive", "apt-get"}, append(opts, "update")...)...); err != nil {
			return nil, err
		}
		args := append([]string{"DEBIAN_FRONTEND=noninteractive", "apt-get"}, opts...)
		args = append(args, "install", "-y", "--no-install-recommends")
		if _, err := run(ctx, pe, "env", append(args, need...)...); err != nil {
			return nil, err
		}
	}
	for _, p := range need {
		ok, err := installed(ctx, pe, format, p)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("package %s is still not installed after installing from %s", p, src.Name)
		}
	}
	return need, nil
}

// checkRepoConfig 拒绝关掉签名校验的源配置：离线软件源强制签名校验（总体设计 4.10；O-04）。源配置由
// supplychain/stage 生成，这里是第二道核对。
func checkRepoConfig(src *PackageSource) error {
	c := strings.ToLower(string(src.Config))
	switch src.Format {
	case FormatRPM:
		section, sections, gpg := "", 0, 0
		for l := range strings.SplitSeq(c, "\n") {
			t := strings.TrimSpace(l)
			if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
				section = t
				sections++
				continue
			}
			k, v, ok := strings.Cut(t, "=")
			if !ok || strings.TrimSpace(k) != "gpgcheck" {
				continue
			}
			if strings.TrimSpace(v) != "1" {
				return errors.New("osrepo source configuration disables gpgcheck")
			}
			gpg++
		}
		if section != "[matrspace-osrepo]" || sections != 1 || gpg != 1 {
			return errors.New("osrepo source configuration must define only matrspace-osrepo, with gpgcheck=1")
		}
	case FormatDeb:
		for l := range strings.SplitSeq(strings.TrimSpace(c), "\n") {
			if !strings.HasPrefix(l, "deb [") || !strings.Contains(l, "signed-by=") || strings.Contains(l, "trusted=yes") ||
				!strings.Contains(l, "] file:") {
				return errors.New("osrepo source lines must be local file: sources with signed-by and without trusted=yes")
			}
		}
	default:
		return fmt.Errorf("unknown package format %q", src.Format)
	}
	return nil
}

func fixBinaries(ctx context.Context, e *Env, pe *preflight.Env) ([]string, error) {
	o, err := osRelease(pe)
	if err != nil {
		return nil, err
	}
	format := PackageFormat(o)
	missing, err := preflight.MissingBinaries(pe)
	if err != nil {
		return nil, err
	}
	pkgs, err := PackagesForBinaries(format, missing)
	if err != nil {
		return nil, err
	}
	got, err := installPackages(ctx, e, pe, format, pkgs)
	return prefix("package ", got), err
}

func fixContainerSELinux(ctx context.Context, e *Env, pe *preflight.Env) ([]string, error) {
	got, err := installPackages(ctx, e, pe, FormatRPM, PackagesForFix(FormatRPM, FixC02))
	return prefix("package ", got), err
}

func prefix(p string, items []string) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, p+it)
	}
	return out
}
