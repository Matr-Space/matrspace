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
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"matrspace.com/matrspace/internal/hostagent/state/atomicfile"
)

// FileName 是状态文件在 agent 数据目录里的名字。
const FileName = "state.json"

// FileMode 是状态文件的权限。
const FileMode = 0o600

// MaxFileBytes 是状态文件的大小上限。正常的状态文件只有几十 KiB（系统基线最大）；超过上限按损坏
// 处理，免得一个被改大的文件让 agent 在每次接纳操作时读进几百 MiB。
const MaxFileBytes = 4 << 20

// ErrStateLost 表示状态文件缺失或损坏：只接受 Preflight，上报 StateLost，等管理员处理（RFC 0004 §5.8）。
var ErrStateLost = errors.New("host agent state lost")

// Store 读写一个状态文件。它不缓存内容：每次 Load 与 Update 都读盘（文件只有几 KiB）。
type Store struct {
	path string
}

// NewStore 返回 path 处状态文件的 Store。
func NewStore(path string) *Store { return &Store{path: path} }

// Path 返回状态文件的路径。
func (s *Store) Path() string { return s.path }

// Load 读出并校验状态文件。缺失或损坏时返回包着 ErrStateLost 的错误（缺失时另满足
// errors.Is(err, fs.ErrNotExist)）。
func (s *Store) Load() (*State, error) {
	data, err := atomicfile.Read(s.path, MaxFileBytes)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStateLost, err)
	}
	return Decode(data)
}

// Decode 解析并校验状态文件的内容：严格解码（未知字段、尾随内容都算损坏），再核对不变量。
// 失败时返回包着 ErrStateLost 的错误。
func Decode(data []byte) (*State, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var st State
	if err := dec.Decode(&st); err != nil {
		return nil, fmt.Errorf("%w: decode: %w", ErrStateLost, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: trailing data after the state object", ErrStateLost)
	}
	if err := st.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStateLost, err)
	}
	return &st, nil
}

// Encode 返回状态文件的内容：缩进的 JSON 加换行，便于本机管理员查看。
func Encode(st *State) ([]byte, error) {
	if err := st.Validate(); err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Init 写入一份全新的状态文件，不论原来有没有、是否损坏。只给 matr-hostagent install 用：它先确认
// 本机还没有身份证书（已入网的主机不能被重新安装覆盖，重新入网走 L-12），再写入安装时的初始状态。
func (s *Store) Init(st *State) error {
	data, err := Encode(st)
	if err != nil {
		return err
	}
	return atomicfile.Update(s.path, FileMode, MaxFileBytes, func([]byte, bool) ([]byte, error) {
		return data, nil
	})
}

// Update 在排他锁下读出状态文件，交给 fn 修改，校验后原子写回，返回写回后的状态。
// 文件缺失或损坏时返回 ErrStateLost，不调用 fn，也不覆盖原文件。fn 返回错误或修改后的状态违反
// 不变量时不写盘，原样返回该错误。fn 拿到的是独立的副本，失败时调用方手里的旧值不受影响。
func (s *Store) Update(fn func(*State) error) (*State, error) {
	var out *State
	err := atomicfile.Update(s.path, FileMode, MaxFileBytes, func(cur []byte, exists bool) ([]byte, error) {
		if !exists {
			return nil, fmt.Errorf("%w: %s does not exist", ErrStateLost, s.path)
		}
		st, err := Decode(cur)
		if err != nil {
			return nil, err
		}
		if err := fn(st); err != nil {
			return nil, err
		}
		next, err := Encode(st)
		if err != nil {
			return nil, err
		}
		out = st
		return next, nil
	})
	if errors.Is(err, atomicfile.ErrRead) {
		return nil, fmt.Errorf("%w: %w", ErrStateLost, err)
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}
