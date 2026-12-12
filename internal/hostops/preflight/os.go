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

package preflight

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"

	"matrspace.com/matrspace/internal/hostops"
)

// Tier 是总体设计 7.2 支持矩阵里的级别。
type Tier string

// 支持矩阵的级别。
const (
	Tier1       Tier = "tier-1"
	Tier2       Tier = "tier-2"
	BestEffort  Tier = "best-effort"
	Unsupported Tier = "unsupported"
	OutOfMatrix Tier = "out-of-matrix"
)

// ClassifyOS 按总体设计 7.2 的表给发行版定级（x86_64 通用节点）：
//
//	一级：Ubuntu 24.04、Rocky 9、Alma 9、Debian 13
//	二级：Ubuntu 26.04、Rocky / Alma 10、Ubuntu 22.04
//	尽力支持：Debian 12
//	不支持：EL8、Ubuntu 20.04、Debian 11（比它们更老的同一发行版同样不支持）
//	矩阵外：其余（RHEL、Oracle Linux、openEuler、麒麟、CentOS Stream、Ubuntu 的过渡版本等）
//
// EL 系按主版本定级，小版本由 O-02 另判。
func ClassifyOS(o hostops.OSRelease) Tier {
	major := o.Major()
	switch o.ID {
	case "ubuntu":
		switch o.VersionID {
		case "24.04":
			return Tier1
		case "26.04", "22.04":
			return Tier2
		}
		if major >= 0 && major < 22 {
			return Unsupported
		}
		return OutOfMatrix
	case "debian":
		switch {
		case o.VersionID == "13":
			return Tier1
		case o.VersionID == "12":
			return BestEffort
		case major >= 0 && major <= 11:
			return Unsupported
		}
		return OutOfMatrix
	case "rocky", "almalinux":
		switch {
		case major == 9:
			return Tier1
		case major == 10:
			return Tier2
		case major >= 0 && major <= 8:
			return Unsupported
		}
		return OutOfMatrix
	}
	// “EL8 不支持”对整个 EL 系成立（RHEL 8、Oracle Linux 8、CentOS 8），开关 allowOutOfMatrix 也不放宽。
	if o.IsEL() && o.ID != "fedora" && major >= 0 && major <= 8 {
		return Unsupported
	}
	return OutOfMatrix
}

func checkSupportMatrix(_ context.Context, e *Env) Result {
	const id = "O-01"
	o, err := e.osRelease()
	if err != nil {
		return failed(id, err)
	}
	switch t := ClassifyOS(o); t {
	case Tier1, Tier2:
		return pass(id, string(t), "%s is a %s system", o, t)
	case BestEffort:
		return warn(id, string(t), "%s is supported on a best-effort basis (no release gate)", o)
	case Unsupported:
		return reject(id, string(t), "%s is not supported (design 7.2)", o)
	default:
		if e.Params.AllowOutOfMatrix {
			return warn(id, "out-of-matrix-allowed", "%s is outside the support matrix; allowed by the pool's allowOutOfMatrix "+
				"and marked in the support bundle", o)
		}
		return reject(id, string(t), "%s is outside the support matrix; a pool may allow it with spec.preflight.allowOutOfMatrix", o)
	}
}

// testedMinors 是清单里同一发行版、同一主版本的离线软件源的版本（EL 只覆盖受测的小版本，总体设计 7.2）。
func testedMinors(r *ReleaseInfo, o hostops.OSRelease) []string {
	var out []string
	for _, repo := range r.OSRepos {
		v := hostops.OSRelease{VersionID: repo.VersionID}
		if repo.Distro == o.ID && v.Major() == o.Major() && !slices.Contains(out, repo.VersionID) {
			out = append(out, repo.VersionID)
		}
	}
	slices.Sort(out)
	return out
}

func checkELMinor(_ context.Context, e *Env) Result {
	const id = "O-02"
	o, err := e.osRelease()
	if err != nil {
		return failed(id, err)
	}
	if !o.IsEL() {
		return skipped(id, "not-el", "minor versions are tracked for EL only (this is %s)", o)
	}
	if e.Params.Release == nil {
		return skipped(id, "no-release-manifest", "the verified release manifest is not available")
	}
	tested := testedMinors(e.Params.Release, o)
	if slices.Contains(tested, o.VersionID) {
		return pass(id, "tested-minor", "%s is a tested minor version", o)
	}
	if len(tested) == 0 {
		return warn(id, "untested-minor", "%s: the release tests no %s %d minor version", o, o.ID, o.Major())
	}
	return warn(id, "untested-minor", "%s is not a tested minor version (tested: %s)", o, strings.Join(tested, ", "))
}

// hostOSRepo 返回清单里与本机（发行版, 版本）完全一致的离线软件源。
func hostOSRepo(r *ReleaseInfo, o hostops.OSRelease) (OSRepo, bool) {
	if r == nil {
		return OSRepo{}, false
	}
	for _, repo := range r.OSRepos {
		if repo.Distro == o.ID && repo.VersionID == o.VersionID {
			return repo, true
		}
	}
	return OSRepo{}, false
}

// PackagesNeeded 列出要从离线软件源安装包的修复（O-03 的“主机缺依赖”）：S-01 缺的宿主二进制、C-02 缺的
// container-selinux、T-01 按 Site 修复而本机没有 chrony。
func PackagesNeeded(ctx context.Context, e *Env) ([]string, error) {
	return memoize(e, "packages-needed", func() ([]string, error) {
		var out []string
		missing, err := missingBinaries(e)
		if err != nil {
			return nil, err
		}
		if len(missing) > 0 {
			out = append(out, "S-01")
		}
		o, err := e.osRelease()
		if err != nil {
			return nil, err
		}
		if o.IsEL() {
			st, err := ReadSELinux(ctx, e)
			if err != nil {
				return nil, err
			}
			if st.Enabled && !st.ContainerSELinux {
				out = append(out, "C-02")
			}
		}
		if r := checkClockSkew(ctx, e); r.Status == StatusFixable && !hasChrony(e) {
			out = append(out, "T-01")
		}
		return out, nil
	})
}

func checkOSRepo(ctx context.Context, e *Env) Result {
	const id = "O-03"
	o, err := e.osRelease()
	if err != nil {
		return failed(id, err)
	}
	needed, err := PackagesNeeded(ctx, e)
	if err != nil {
		return failed(id, err)
	}
	if len(needed) == 0 {
		return pass(id, "no-packages-needed", "no fix needs packages")
	}
	if e.Params.Release == nil {
		return result(id, StatusError, "no-release-manifest", "fixes %s need packages but the verified release manifest is not available",
			strings.Join(needed, ", "))
	}
	repo, ok := hostOSRepo(e.Params.Release, o)
	if !ok {
		return reject(id, "no-osrepo", "fixes %s need packages but the release has no osrepo for %s; import the osrepo package "+
			"for this system with matrctl", strings.Join(needed, ", "), o)
	}
	return pass(id, "osrepo-available", "%s covers the packages for %s", repo.Name, strings.Join(needed, ", "))
}

// dnf 主配置里关掉签名校验的写法。
var dnfGPGOff = regexp.MustCompile(`(?i)^\s*gpgcheck\s*=\s*(0|false|no|off)\s*$`)

// apt 里关掉签名校验的设置（apt.conf(5) 的扁平写法；嵌套的 { } 写法不识别，在原因里不会被放过：只会漏报）。
var aptInsecure = regexp.MustCompile(`(?i)(APT::Get::AllowUnauthenticated|Acquire::AllowInsecureRepositories|Acquire::AllowDowngradeToInsecureRepositories)\s+"?(1|true|yes|on)"?\s*;`)

func checkPackageSignatures(_ context.Context, e *Env) Result {
	const id = "O-04"
	o, err := e.osRelease()
	if err != nil {
		return failed(id, err)
	}
	repo, ok := hostOSRepo(e.Params.Release, o)
	if !ok {
		return skipped(id, "no-osrepo", "no osrepo in the release for %s", o)
	}
	keyring := strings.TrimPrefix(repo.VendorKeyring, "/")
	if repo.VendorKeyring == "" || !strings.HasPrefix(repo.VendorKeyring, "/") {
		return failed(id, fmt.Errorf("osrepo %s has no absolute vendor keyring path", repo.Name))
	}
	st, err := fs.Stat(e.fsys(), keyring)
	if err != nil || !st.Mode().IsRegular() {
		return reject(id, "vendor-keyring-missing", "vendor key %s for %s is missing; package signatures cannot be verified",
			repo.VendorKeyring, repo.Name)
	}
	switch {
	case o.IsEL():
		off, err := dnfGPGCheckDisabled(e)
		if err != nil {
			return failed(id, err)
		}
		if off {
			return reject(id, "gpgcheck-disabled", "gpgcheck is disabled in /etc/dnf/dnf.conf [main]")
		}
	case o.IsDebian():
		file, err := aptInsecureSetting(e)
		if err != nil {
			return failed(id, err)
		}
		if file != "" {
			return reject(id, "apt-unauthenticated-allowed", "%s allows unauthenticated or insecure repositories", file)
		}
	}
	return pass(id, "signatures-enforced", "packages from %s are verified with %s", repo.Name, repo.VendorKeyring)
}

func dnfGPGCheckDisabled(e *Env) (bool, error) {
	data, err := hostops.ReadFileLimit(e.fsys(), "etc/dnf/dnf.conf", 1<<20)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	section := ""
	for line := range strings.SplitSeq(string(data), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			section = strings.TrimSpace(t[1 : len(t)-1])
			continue
		}
		if section == "main" && dnfGPGOff.MatchString(t) {
			return true, nil
		}
	}
	return false, nil
}

func aptInsecureSetting(e *Env) (string, error) {
	files := []string{"etc/apt/apt.conf"}
	if entries, err := fs.ReadDir(e.fsys(), "etc/apt/apt.conf.d"); err == nil {
		for _, en := range entries {
			if !en.IsDir() {
				files = append(files, "etc/apt/apt.conf.d/"+en.Name())
			}
		}
	}
	for _, f := range files {
		data, err := hostops.ReadFileLimit(e.fsys(), f, 1<<20)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") {
				continue
			}
			if aptInsecure.MatchString(t) {
				return "/" + f, nil
			}
		}
	}
	return "", nil
}

func checkSystemd(_ context.Context, e *Env) Result {
	const id = "O-05"
	data, err := hostops.ReadFileLimit(e.fsys(), "proc/1/comm", 256)
	if err != nil {
		return failed(id, fmt.Errorf("read PID 1 name: %w", err))
	}
	if comm := strings.TrimSpace(string(data)); comm != "systemd" {
		return reject(id, "no-systemd", "PID 1 is %q, not systemd", comm)
	}
	return pass(id, "systemd", "systemd is PID 1")
}
