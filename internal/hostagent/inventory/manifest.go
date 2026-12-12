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

package inventory

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"matrspace.com/matrspace/internal/hostagent/state/atomicfile"
)

// FileName 是安装清单在 agent 数据目录里的名字。
const FileName = "manifest.json"

// FileMode 是安装清单的权限。
const FileMode = 0o600

// CurrentVersion 是清单格式的版本；读到别的版本按损坏处理。
const CurrentVersion = 1

// 上限：一台主机上平台登记的东西是几百项的量级（二进制、单元、配置片段、镜像），上限给足余量，
// 同时让一个被改大的文件不至于被整个读进内存。
const (
	MaxItems     = 20000
	MaxFileBytes = 8 << 20
)

var (
	// ErrNotFound 表示清单不存在（install 之后被删掉）。另满足 errors.Is(err, fs.ErrNotExist)。
	ErrNotFound = errors.New("install manifest not found")
	// ErrCorrupt 表示清单读不出或违反规则。
	ErrCorrupt = errors.New("install manifest corrupt")
	// ErrExists 表示 Create 时清单已存在。
	ErrExists = errors.New("install manifest already exists")
	// ErrCategoryConflict 表示同一项要登记成另一个类别。
	ErrCategoryConflict = errors.New("item already registered under another category")
	// ErrNestingConflict 表示目录项与它里面的项去留冲突：删目录时会连带删掉本该保留的项。
	ErrNestingConflict = errors.New("item would outlive the registered directory that contains it")
)

// Manifest 是安装清单的内容。Items 按（种类, 路径）排序，每项唯一。
type Manifest struct {
	Version int    `json:"version"`
	Items   []Item `json:"items"`
}

func compareItems(a, b Item) int {
	return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Path, b.Path))
}

func compareKey(it Item, k Key) int {
	return cmp.Or(cmp.Compare(it.Kind, k.Kind), cmp.Compare(it.Path, k.Path))
}

// Validate 核对整份清单：版本、每一项、排序与唯一、目录嵌套的去留。
func (m *Manifest) Validate() error {
	if m.Version != CurrentVersion {
		return fmt.Errorf("version %d, want %d", m.Version, CurrentVersion)
	}
	if len(m.Items) > MaxItems {
		return fmt.Errorf("%d items, at most %d", len(m.Items), MaxItems)
	}
	for i, it := range m.Items {
		if err := it.Validate(); err != nil {
			return err
		}
		if i > 0 && compareItems(m.Items[i-1], it) >= 0 {
			return fmt.Errorf("items are not sorted by (kind, path) or repeat %s %q", it.Kind, it.Path)
		}
	}
	return checkNesting(m.Items)
}

// checkNesting 核对目录项里的路径类项不比目录留得更久（Category.Retention）。
func checkNesting(items []Item) error {
	var dirs []Item
	for _, it := range items {
		if it.Kind == KindDir {
			dirs = append(dirs, it)
		}
	}
	if len(dirs) == 0 {
		return nil
	}
	for _, it := range items {
		if !it.Kind.IsPath() {
			continue
		}
		for _, d := range dirs {
			if d.Path == it.Path || !under(it.Path, d.Path) {
				continue
			}
			if it.Category.Retention() > d.Category.Retention() {
				return fmt.Errorf("%w: %s %q (%s) inside %q (%s)", ErrNestingConflict, it.Kind, it.Path, it.Category, d.Path, d.Category)
			}
		}
	}
	return nil
}

// Lookup 返回（种类, 路径）那一项。
func (m *Manifest) Lookup(kind Kind, path string) (Item, bool) {
	i, found := slices.BinarySearchFunc(m.Items, Key{Kind: kind, Path: path}, compareKey)
	if !found {
		return Item{}, false
	}
	return m.Items[i], true
}

// Select 返回属于给定类别的项（按清单顺序）；不给类别时返回全部。
func (m *Manifest) Select(categories ...Category) []Item {
	var out []Item
	for _, it := range m.Items {
		if len(categories) == 0 || slices.Contains(categories, it.Category) {
			out = append(out, it)
		}
	}
	return out
}

// ErrInvalidPath 表示交给 ManagedPath 的路径不是规范的绝对路径。调用方必须拒绝这样的路径：带 ..、
// 重复的 / 的写法可能绕开比对，落到平台管理的路径上。
var ErrInvalidPath = errors.New("not a clean absolute path")

// Resolver 把一个存在的目录解析成不含符号链接的真实路径，语义同 filepath.EvalSymlinks：目录不存在
// 时返回满足 errors.Is(err, fs.ErrNotExist) 的错误。
type Resolver func(dir string) (string, error)

// RootResolver 返回把路径挂在 root 之下解析的 Resolver，给测试与主机模拟（L-18，对应
// config.Layout.Under）用。root 里的符号链接要写成相对的；解析到 root 之外时报错。
func RootResolver(root string) Resolver {
	return func(dir string) (string, error) {
		realRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			return "", err
		}
		r, err := filepath.EvalSymlinks(filepath.Join(realRoot, dir))
		if err != nil {
			return "", err
		}
		rel, err := filepath.Rel(realRoot, r)
		if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			return "", fmt.Errorf("%s resolves outside %s", dir, root)
		}
		return filepath.Join("/", rel), nil
	}
}

// ManagedPath 返回管着文件系统路径 p 的那一项，按本机的符号链接解析（见 ManagedPathWith）。
func (m *Manifest) ManagedPath(p string) (Item, bool, error) {
	return m.ManagedPathWith(p, filepath.EvalSymlinks)
}

// ManagedPathWith 返回管着文件系统路径 p 的那一项：路径类项与 p 相同、目录项包含 p，或文件与挂载点
// 的模式匹配 p；有多项时取最具体（路径最长）的。agent 自己的数据目录与配置目录不登记（Retire 要保留
// 审计与状态），但同样是平台管理的：它们下面没有更具体的项时，返回一项合成的 Agent 目录项。
//
// 这是安全判断：引导适配器用它拒绝落在平台管理路径上的用户文件（RFC 0004 §5.6 解析契约第 3 条），
// S-03、S-06 用它判断“不是平台写入的”。所以拿不准时不回答“不管”：
//
//   - p 不是规范的绝对路径（带 ..、重复的 /、结尾的 /、相对路径）时返回 ErrInvalidPath，调用方必须
//     拒绝。
//   - 比对之前把 p 与各项的父目录都用 resolve 解析掉符号链接（父目录不存在时解析最长的存在的祖先，
//     其余各段原样接上）。/usr 合并的系统（Ubuntu 24.04、Debian 13、Rocky 9：/lib → usr/lib、
//     /bin → usr/bin）上，/lib/systemd/system/x.service 与登记的 /usr/lib/systemd/system/x.service
//     是同一个文件。最后一段不解析：登记的可能就是符号链接本身（/usr/local/bin/matr-hostagent）。
//   - 解析出错（不存在除外：权限、链接成环、某一段不是目录）时返回错误。
func (m *Manifest) ManagedPathWith(p string, resolve Resolver) (Item, bool, error) {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return Item{}, false, fmt.Errorf("%w: %q", ErrInvalidPath, p)
	}
	c := canonicalizer{resolve: resolve, dirs: map[string]string{}}
	cp, err := c.path(p)
	if err != nil {
		return Item{}, false, err
	}
	var best Item
	found := false
	consider := func(it Item) {
		if !found || len(it.Path) > len(best.Path) {
			best, found = it, true
		}
	}
	for _, it := range m.Items {
		if !it.Kind.IsPath() {
			continue
		}
		ci, err := c.path(it.Path)
		if err != nil {
			return Item{}, false, err
		}
		if covers(it.Kind, ci, cp) {
			consider(it)
		}
	}
	for _, d := range []string{agentDataDir, agentConfigDir} {
		cd, err := c.path(d)
		if err != nil {
			return Item{}, false, err
		}
		if under(cp, cd) {
			consider(Item{Kind: KindDir, Path: d, Category: Agent, Op: OpRef("Install", 0)})
		}
	}
	return best, found, nil
}

// covers 表示（已解析的）登记路径 item 管着 p：相同；目录包含 p；或最后一段是模式而与 p 匹配。
func covers(k Kind, item, p string) bool {
	if base := filepath.Base(item); strings.Contains(base, "*") {
		ok, err := path.Match(base, filepath.Base(p))
		return err == nil && ok && filepath.Dir(item) == filepath.Dir(p)
	}
	return item == p || (k == KindDir && under(p, item))
}

// canonicalizer 解析路径父目录里的符号链接，按目录缓存（一次 ManagedPath 里各项的父目录多有重复）。
type canonicalizer struct {
	resolve Resolver
	dirs    map[string]string
}

// path 返回 p 的父目录解析后接上最后一段的路径。父目录不存在时解析最长的存在的祖先，其余各段原样
// 接上。
func (c *canonicalizer) path(p string) (string, error) {
	if p == "/" {
		return p, nil
	}
	dir, rest := filepath.Dir(p), filepath.Base(p)
	for {
		r, err := c.dir(dir)
		if err == nil {
			return filepath.Join(r, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) || dir == "/" {
			return "", fmt.Errorf("resolve %s: %w", dir, err)
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = filepath.Dir(dir)
	}
}

func (c *canonicalizer) dir(d string) (string, error) {
	if r, ok := c.dirs[d]; ok {
		return r, nil
	}
	r, err := c.resolve(d)
	if err != nil {
		return "", err
	}
	c.dirs[d] = r
	return r, nil
}

// Decode 解析并校验清单的内容（严格解码），失败时返回包着 ErrCorrupt 的错误。
func Decode(data []byte) (*Manifest, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("%w: decode: %w", ErrCorrupt, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: trailing data after the manifest", ErrCorrupt)
	}
	if m.Items == nil {
		m.Items = []Item{}
	}
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCorrupt, err)
	}
	return &m, nil
}

// Encode 返回清单的内容（缩进的 JSON 加换行）。
func Encode(m *Manifest) ([]byte, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Store 读写一个安装清单文件。不缓存内容。
type Store struct {
	path string
}

// NewStore 返回 path 处清单的 Store。
func NewStore(path string) *Store { return &Store{path: path} }

// Path 返回清单的路径。
func (s *Store) Path() string { return s.path }

// Create 建立一份空清单；已存在时返回 ErrExists。只给 matr-hostagent install 用。
func (s *Store) Create() error {
	empty, err := Encode(&Manifest{Version: CurrentVersion, Items: []Item{}})
	if err != nil {
		return err
	}
	err = atomicfile.Update(s.path, FileMode, MaxFileBytes, func(_ []byte, exists bool) ([]byte, error) {
		if exists {
			return nil, fmt.Errorf("%w: %s", ErrExists, s.path)
		}
		return empty, nil
	})
	if errors.Is(err, atomicfile.ErrRead) {
		// 读不出（例如权限不对）也说明那里已经有东西。
		return fmt.Errorf("%w: %w", ErrExists, err)
	}
	return err
}

// Load 读出并校验清单。不存在时返回 ErrNotFound，读不出或违反规则时返回 ErrCorrupt。
func (s *Store) Load() (*Manifest, error) {
	data, err := atomicfile.Read(s.path, MaxFileBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCorrupt, err)
	}
	return Decode(data)
}

// Register 登记一批项，全部成功或全部不登记。已登记的项（种类与路径相同）类别也相同时只更新
// digest 与来源操作（修复与暂存重跑时幂等）；类别不同时返回 ErrCategoryConflict。登记后的清单
// 违反目录嵌套的去留时返回 ErrNestingConflict。
func (s *Store) Register(items ...Item) error {
	for _, it := range items {
		if err := it.Validate(); err != nil {
			return err
		}
	}
	return s.update(func(m *Manifest) error {
		for _, it := range items {
			i, found := slices.BinarySearchFunc(m.Items, it.Key(), compareKey)
			if !found {
				m.Items = slices.Insert(m.Items, i, it)
				continue
			}
			if m.Items[i].Category != it.Category {
				return fmt.Errorf("%w: %s %q is %s, not %s", ErrCategoryConflict, it.Kind, it.Path, m.Items[i].Category, it.Category)
			}
			m.Items[i] = it
		}
		if len(m.Items) > MaxItems {
			return fmt.Errorf("%w: %d items, at most %d", ErrInvalidItem, len(m.Items), MaxItems)
		}
		return checkNesting(m.Items)
	})
}

// Unregister 注销一批项；不在清单里的项忽略（幂等）。
func (s *Store) Unregister(keys ...Key) error {
	return s.update(func(m *Manifest) error {
		for _, k := range keys {
			if i, found := slices.BinarySearchFunc(m.Items, k, compareKey); found {
				m.Items = slices.Delete(m.Items, i, i+1)
			}
		}
		return nil
	})
}

func (s *Store) update(fn func(*Manifest) error) error {
	err := atomicfile.Update(s.path, FileMode, MaxFileBytes, func(cur []byte, exists bool) ([]byte, error) {
		if !exists {
			return nil, fmt.Errorf("%w: %s: %w", ErrNotFound, s.path, fs.ErrNotExist)
		}
		m, err := Decode(cur)
		if err != nil {
			return nil, err
		}
		if err := fn(m); err != nil {
			return nil, err
		}
		return Encode(m)
	})
	if errors.Is(err, atomicfile.ErrRead) {
		return fmt.Errorf("%w: %w", ErrCorrupt, err)
	}
	return err
}
