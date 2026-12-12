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

package manifest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/opencontainers/go-digest"
	"golang.org/x/mod/semver"
)

// DefaultStateFile 是 hub 主机上防降级的状态文件（实现规格 supplychain §5.5）。主机 agent 把同样的字段
// 记在自己的状态文件里（RFC 0004 §5.8）。
const DefaultStateFile = "/var/lib/matrspace/release-state.json"

// maxStateBytes 是状态文件的上限；正常的内容不到 200 字节。
const maxStateBytes = 64 << 10

// ErrDowngrade 表示要接受的版本低于本机接受过的最高版本（总体设计 4.10；决定 K-103）。只有本机 root 显式
// --allow-downgrade 才放行；hub 下发不了降级（RFC 0004 §7.3 第 3 步）。
var ErrDowngrade = errors.New("manifest: downgrade refused")

// CheckDowngrade 按语义化版本比较 candidate 与本机接受过的最高版本 highest（golang.org/x/mod/semver，
// 预发布低于正式版本）：不低于 highest 即通过，相等是重装；highest 为空表示本机没有记录（alpha.1 装的
// 主机没有状态文件），一律通过。低于时返回包着 ErrDowngrade 的错误。版本号写错（不是完整的 vX.Y.Z、带
// 构建元数据）时报错而不是放行：构建元数据不参与比较，两个只差元数据的版本会被当成同一个。
//
// 比较只靠版本号，所以构建与候选的命名不能排在下一个要发的版本之上（决定 K-69）：v0.3.0-dev.0 排在
// v0.3.0-beta.1 之上，装过它之后 beta.1 会被拒绝。Validate 因此只接受 alpha、beta、rc 加数字的预发布。
func CheckDowngrade(highest, candidate string) error {
	if !canonicalSemver(candidate) {
		return fmt.Errorf("manifest: %q is not a valid version", candidate)
	}
	if highest == "" {
		return nil
	}
	if !canonicalSemver(highest) {
		return fmt.Errorf("manifest: the recorded highest version %q is not a valid version", highest)
	}
	if semver.Compare(candidate, highest) < 0 {
		return fmt.Errorf("%w: %s is lower than the highest accepted version %s (an explicit local --allow-downgrade is required)", ErrDowngrade, candidate, highest)
	}
	return nil
}

func canonicalSemver(v string) bool { return semver.IsValid(v) && semver.Canonical(v) == v }

// State 是防降级的状态：本机接受过的最高版本与那个版本清单的 digest。
type State struct {
	// HighestVersion 是接受过的最高版本；为空表示没有记录。
	HighestVersion string `json:"highestVersion"`
	// ManifestDigest 是 HighestVersion 那份版本清单的 digest。
	ManifestDigest digest.Digest `json:"manifestDigest"`
	// AcceptedAt 是接受它的时刻（UTC，整秒）。
	AcceptedAt time.Time `json:"acceptedAt"`
}

// Accept 检查并记下接受版本 version（清单 digest 为 manifestDigest），返回新的状态。
//   - 不低于最高版本：最高版本与 digest 改成这一个（相等时是重装，digest 也以这一次为准）。
//   - 低于最高版本：没有 allowDowngrade 时返回 ErrDowngrade；有时放行，但状态不变。最高版本只升不降：
//     管理员为回避某个版本的问题装回旧版本之后，介于两者之间、早已被取代的版本照样要显式放行。
func (s State) Accept(version string, manifestDigest digest.Digest, allowDowngrade bool, now time.Time) (State, error) {
	if err := manifestDigest.Validate(); err != nil || manifestDigest.Algorithm() != digest.SHA256 {
		return s, fmt.Errorf("manifest: %q is not a sha256 digest", manifestDigest)
	}
	if err := CheckDowngrade(s.HighestVersion, version); err != nil {
		if errors.Is(err, ErrDowngrade) && allowDowngrade {
			return s, nil
		}
		return s, err
	}
	return State{HighestVersion: version, ManifestDigest: manifestDigest, AcceptedAt: now.UTC().Truncate(time.Second)}, nil
}

// ReadState 读状态文件。文件不存在时返回零值与 nil（没有记录）。内容损坏、是符号链接、或组与其他用户可写
// 时报错，不当作没有记录：否则改坏这个文件就绕过了防降级。
func ReadState(path string) (State, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return State{}, nil
	}
	if err != nil {
		return State{}, fmt.Errorf("manifest: state file: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return State{}, fmt.Errorf("manifest: state file %s is not a regular file", path)
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return State{}, fmt.Errorf("manifest: state file %s is writable by group or others (mode %v)", path, fi.Mode().Perm())
	}
	f, err := os.Open(path)
	if err != nil {
		return State{}, fmt.Errorf("manifest: state file: %w", err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxStateBytes+1))
	if err != nil {
		return State{}, fmt.Errorf("manifest: read state file: %w", err)
	}
	if len(b) > maxStateBytes {
		return State{}, fmt.Errorf("manifest: state file %s is over %d bytes", path, maxStateBytes)
	}
	var s State
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return State{}, fmt.Errorf("manifest: state file %s is corrupt: %w", path, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return State{}, fmt.Errorf("manifest: state file %s is corrupt: trailing data", path)
	}
	if s.HighestVersion != "" {
		if !canonicalSemver(s.HighestVersion) {
			return State{}, fmt.Errorf("manifest: state file %s is corrupt: version %q", path, s.HighestVersion)
		}
		if !digestRE.MatchString(string(s.ManifestDigest)) {
			return State{}, fmt.Errorf("manifest: state file %s is corrupt: digest %q", path, s.ManifestDigest)
		}
	}
	return s, nil
}

// WriteState 原子地写状态文件（同目录临时文件、fsync、rename、fsync 目录），权限 0600。
func WriteState(path string, s State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("manifest: state directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("manifest: write state file: %w", err)
	}
	name := tmp.Name()
	defer func() {
		if name != "" {
			_ = os.Remove(name)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("manifest: write state file: %w", err)
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("manifest: write state file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("manifest: write state file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("manifest: write state file: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("manifest: write state file: %w", err)
	}
	name = ""
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
