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
	"path"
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

// OSRepoRoot 是离线软件源解出的目录的上级（supplychain §9.4：baseurl=file:///var/lib/matrspace/osrepo/<id>）。
const OSRepoRoot = "/var/lib/matrspace/osrepo"

// rpmRepoKeys 是 .repo 里允许出现的键。用白名单而不是只查 gpgcheck：dnf 有别的写法能换掉源或信任（mirrorlist、
// metalink 换源，dnf5 的 pkg_gpgcheck 是 gpgcheck 的别名，gpgkey 指向源里的钥匙时 dnf -y 会自动导入，等于
// 制品给自己作保）。
var rpmRepoKeys = []string{"name", "baseurl", "enabled", "gpgcheck", "repo_gpgcheck", "gpgkey", "metadata_expire", "skip_if_unavailable"}

// debSourceOptions 是 deb 源行 [ ] 里允许的选项。trusted、allow-insecure、allow-weak、
// allow-downgrade-to-insecure 都会放宽 apt 的签名校验，不在其中。
var debSourceOptions = []string{"signed-by", "check-valid-until", "arch"}

// checkRepoConfig 按 supplychain §9.4 的形状核对源配置：离线软件源强制签名校验（总体设计 4.10；O-04），而且
// 只能用厂商的钥匙校验、只能从解出的目录装。源配置由 supplychain/stage 生成，这里是第二道核对。
func checkRepoConfig(src *PackageSource) error {
	if d := src.RepoDir; !strings.HasPrefix(d, "/") || path.Clean(d) != d || path.Dir(d) != OSRepoRoot {
		return fmt.Errorf("osrepo directory %q is not a directory directly under %s", d, OSRepoRoot)
	}
	k := src.VendorKeyring
	if !strings.HasPrefix(k, "/") || path.Clean(k) != k || k == "/" {
		return fmt.Errorf("vendor keyring %q is not a clean absolute path", k)
	}
	if k == OSRepoRoot || strings.HasPrefix(k, OSRepoRoot+"/") {
		return fmt.Errorf("vendor keyring %s is inside the extracted osrepo; the artifact cannot vouch for itself", k)
	}
	switch src.Format {
	case FormatRPM:
		return checkRPMRepo(string(src.Config), src.RepoDir, k)
	case FormatDeb:
		return checkDebSources(string(src.Config), src.RepoDir, k)
	}
	return fmt.Errorf("unknown package format %q", src.Format)
}

func checkRPMRepo(config, repoDir, keyring string) error {
	section := ""
	sections := 0
	vals := map[string]string{}
	for l := range strings.SplitSeq(config, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";"):
			continue
		case strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]"):
			section = t
			sections++
			continue
		}
		key, v, ok := strings.Cut(t, "=")
		if !ok {
			return fmt.Errorf("osrepo source configuration has a line that is not key=value: %q", t)
		}
		key, v = strings.ToLower(strings.TrimSpace(key)), strings.TrimSpace(v)
		switch {
		case section == "":
			return errors.New("osrepo source configuration has options before the [matrspace-osrepo] section")
		case key == "mirrorlist" || key == "metalink":
			return fmt.Errorf("osrepo source configuration sets %s; only the local baseurl is allowed", key)
		case !slices.Contains(rpmRepoKeys, key):
			return fmt.Errorf("osrepo source configuration sets %s, which is not allowed", key)
		}
		if _, dup := vals[key]; dup {
			return fmt.Errorf("osrepo source configuration sets %s more than once", key)
		}
		vals[key] = v
	}
	switch {
	case section != "[matrspace-osrepo]" || sections != 1:
		return errors.New("osrepo source configuration must define only matrspace-osrepo")
	case vals["gpgcheck"] != "1":
		return errors.New("osrepo source configuration must set gpgcheck=1")
	case strings.TrimSuffix(vals["baseurl"], "/") != "file://"+repoDir:
		return fmt.Errorf("osrepo source configuration must set baseurl=file://%s, not %q", repoDir, vals["baseurl"])
	case vals["gpgkey"] != "file://"+keyring:
		return fmt.Errorf("osrepo source configuration must set gpgkey=file://%s (the vendor key), not %q", keyring, vals["gpgkey"])
	}
	if r, ok := vals["repo_gpgcheck"]; ok && r != "0" && r != "1" {
		return fmt.Errorf("osrepo source configuration has repo_gpgcheck=%q", r)
	}
	return nil
}

func checkDebSources(config, repoDir, keyring string) error {
	n := 0
	for l := range strings.SplitSeq(config, "\n") {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		n++
		rest, ok := strings.CutPrefix(t, "deb ")
		if !ok {
			return fmt.Errorf("osrepo source line is not a deb line: %q", t)
		}
		rest = strings.TrimSpace(rest)
		if !strings.HasPrefix(rest, "[") {
			return fmt.Errorf("osrepo source line has no [signed-by=…] options: %q", t)
		}
		opts, rest, ok := strings.Cut(rest[1:], "]")
		if !ok {
			return fmt.Errorf("osrepo source line has an unclosed [ ]: %q", t)
		}
		signedBy := ""
		for _, o := range strings.Fields(opts) {
			key, v, ok := strings.Cut(o, "=")
			if !ok || !slices.Contains(debSourceOptions, key) {
				return fmt.Errorf("osrepo source line has option %q, which is not allowed", o)
			}
			if key == "signed-by" {
				if signedBy != "" {
					return errors.New("osrepo source line sets signed-by more than once")
				}
				signedBy = v
			}
		}
		if signedBy != keyring {
			return fmt.Errorf("osrepo source line must be signed-by=%s (the vendor keyring), not %q", keyring, signedBy)
		}
		f := strings.Fields(rest)
		if len(f) < 2 {
			return fmt.Errorf("osrepo source line has no suite: %q", t)
		}
		if u := strings.TrimSuffix(f[0], "/"); u != "file:"+repoDir && u != "file://"+repoDir {
			return fmt.Errorf("osrepo source line must use file:%s, not %q", repoDir, f[0])
		}
		if len(f) == 2 && !strings.HasSuffix(f[1], "/") {
			return fmt.Errorf("osrepo source line has no components: %q", t)
		}
	}
	if n == 0 {
		return errors.New("osrepo source configuration has no deb lines")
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
