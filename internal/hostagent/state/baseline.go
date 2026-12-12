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

package state

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"
)

// SystemBaseline 是入网时记录的系统基线（RFC 0004 §5.8、§6.2 S-06）：systemd 单元名与已加载的内核
// 模块名。S-06 要“列出差异”，所以存名字本身而不只是摘要；Digest 让 hub 侧不必传整份清单也能比对。
type SystemBaseline struct {
	// Units 是 systemd 单元名，排序、去重。
	Units []string `json:"units"`
	// Modules 是已加载的内核模块名，排序、去重。
	Modules []string `json:"modules"`
	// Digest 是 sha256:<hex>，按 BaselineDigest 由 Units 与 Modules 算出。
	Digest string `json:"digest"`
	// RecordedAt 是记录时间（UTC）。
	RecordedAt time.Time `json:"recordedAt"`
}

var (
	// systemd 单元名：名字加类型后缀；@ 用于模板实例，\x2d 之类的转义写成 \ 加字符。
	unitNameRE = regexp.MustCompile(`^[A-Za-z0-9:_.\\@-]{1,250}\.(service|socket|device|mount|automount|swap|target|path|timer|slice|scope)$`)
	// 内核模块名（/proc/modules 第一列）。
	moduleNameRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// NewSystemBaseline 由当前的单元与模块清单建立基线：校验名字、排序、去重并算出摘要。
func NewSystemBaseline(units, modules []string, now time.Time) (*SystemBaseline, error) {
	b := &SystemBaseline{Units: normalize(units), Modules: normalize(modules), RecordedAt: now.UTC()}
	b.Digest = BaselineDigest(b.Units, b.Modules)
	if err := b.validate(); err != nil {
		return nil, fmt.Errorf("%w: baseline: %w", ErrInvalid, err)
	}
	return b, nil
}

// BaselineDigest 是单元与模块清单的摘要：两者已排序、去重时，对 {"units":[…],"modules":[…]} 的
// JSON 编码取 SHA-256。
func BaselineDigest(units, modules []string) string {
	b, err := json.Marshal(struct {
		Units   []string `json:"units"`
		Modules []string `json:"modules"`
	}{nonNil(units), nonNil(modules)})
	if err != nil {
		// 字符串切片的编码不会失败。
		panic(err)
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Added 返回相对基线新增的单元与模块（各自排序）。S-06 再从中去掉安装清单登记过的部分。
func (b *SystemBaseline) Added(units, modules []string) (newUnits, newModules []string) {
	return added(b.Units, units), added(b.Modules, modules)
}

func added(base, cur []string) []string {
	var out []string
	for _, n := range normalize(cur) {
		if _, found := slices.BinarySearch(base, n); !found {
			out = append(out, n)
		}
	}
	return out
}

func normalize(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (b *SystemBaseline) validate() error {
	var errs []error
	for _, l := range []struct {
		name string
		list []string
	}{{"units", b.Units}, {"modules", b.Modules}} {
		name, list := l.name, l.list
		if len(list) > maxBaselineEntries {
			errs = append(errs, fmt.Errorf("%s: %d entries, at most %d", name, len(list), maxBaselineEntries))
		}
		if !slices.IsSorted(list) || len(slices.Compact(slices.Clone(list))) != len(list) {
			errs = append(errs, fmt.Errorf("%s are not sorted and unique", name))
		}
	}
	for _, u := range b.Units {
		if !unitNameRE.MatchString(u) {
			errs = append(errs, fmt.Errorf("unit %q", u))
		}
	}
	for _, m := range b.Modules {
		if !moduleNameRE.MatchString(m) {
			errs = append(errs, fmt.Errorf("module %q", m))
		}
	}
	if b.Digest != BaselineDigest(b.Units, b.Modules) {
		errs = append(errs, errors.New("digest does not match the lists"))
	}
	if b.RecordedAt.IsZero() {
		errs = append(errs, errors.New("recordedAt is zero"))
	}
	return errors.Join(errs...)
}
