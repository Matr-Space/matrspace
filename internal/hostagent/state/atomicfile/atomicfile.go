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

// Package atomicfile 是主机 agent 本地小文件（配置、状态文件、安装清单）的读写原语：
// 原子替换、跨进程互斥、读取时的属主与权限核对。
//
// 为什么要它（RFC 0004 §5.8；实现规格 lifecycle §9.2.2）：
//
//   - 原子替换。状态文件是“只执行一次”与绑定核对的依据，写到一半断电不能留下半个文件，也不能
//     丢掉旧内容。写法是同目录临时文件、写入、fsync、改名、fsync(目录)：改名之前崩溃，读到的是旧
//     内容；改名之后崩溃，读到的是新内容；两种都不会是“损坏”。目录的 fsync 让改名本身落盘。
//   - 跨进程互斥。状态文件除了常驻的 agent，还有本机管理员的命令会改（matr-hostagent allow-downgrade，
//     RFC 0004 §7.3 第 3 步）；两边各自“读、改、写”会丢掉对方的修改。Update 在 <文件>.lock 上取
//     flock 排他锁，在锁内重新读盘、修改、写回，所以每次修改都基于盘上的最新内容。锁文件不删除：
//     删锁文件与别人打开它之间有竞争。flock 按打开的文件描述计，同一进程里两次 Update 也互斥；
//     进程死掉时内核释放锁，崩溃不会留下死锁。
//   - 读取核对。这些文件由 root 写、0600；读到组或其他用户可写、属主不是本进程有效用户、不是普通
//     文件（含符号链接）或超过上限的文件，一律报错，调用方按失败关闭处理。这挡的是“非 root 用户
//     改了 agent 的判定依据”，挡不住本机 root（RFC 0004 §5.9）。
//
// 崩溃点注入（SetHookForTesting）只给测试用：在写入的每一步之前调用钩子，钩子返回错误即模拟进程
// 在那一步死掉（不做任何清理），之后的读取必须得到旧内容或新内容之一。
package atomicfile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
)

// Step 是一次原子写入里的一步，崩溃点注入按它定位。
type Step string

const (
	// StepCreateTemp 在创建临时文件之前。
	StepCreateTemp Step = "create-temp"
	// StepPartialWrite 在临时文件写入一半之后、写完之前：模拟写到一半断电。
	StepPartialWrite Step = "partial-write"
	// StepSyncTemp 在临时文件写完之后、fsync 之前。
	StepSyncTemp Step = "sync-temp"
	// StepRename 在临时文件 fsync 并关闭之后、改名之前。
	StepRename Step = "rename"
	// StepSyncDir 在改名之后、目录 fsync 之前。
	StepSyncDir Step = "sync-dir"
)

// Steps 按发生顺序列出全部步骤，测试逐个注入。
var Steps = []Step{StepCreateTemp, StepPartialWrite, StepSyncTemp, StepRename, StepSyncDir}

// Hook 在 path 的写入走到 step 之前被调用；返回非 nil 即模拟进程在这一步死掉。
type Hook func(path string, step Step) error

var hook atomic.Pointer[Hook]

// SetHookForTesting 设置崩溃点钩子并返回恢复函数。只给测试用；钩子是包级的，用它的测试不能并行。
func SetHookForTesting(h Hook) (restore func()) {
	old := hook.Swap(&h)
	return func() { hook.Store(old) }
}

// errCrashed 包住钩子返回的错误：写入在这一步“死掉”，不做清理。
type errCrashed struct{ err error }

func (e errCrashed) Error() string { return e.err.Error() }
func (e errCrashed) Unwrap() error { return e.err }

func at(path string, step Step) error {
	if h := hook.Load(); h != nil && *h != nil {
		if err := (*h)(path, step); err != nil {
			return errCrashed{err}
		}
	}
	return nil
}

// TempSuffix 是临时文件的后缀。读取不看它；下一次写入先删掉上次崩溃留下的临时文件。
const TempSuffix = ".tmp"

// LockSuffix 是锁文件的后缀。
const LockSuffix = ".lock"

// ErrUnsafeFile 表示文件的类型、属主或权限不像是本 agent 写的。
var ErrUnsafeFile = errors.New("unsafe file")

// ErrTooLarge 表示文件超过调用方给的上限。
var ErrTooLarge = errors.New("file too large")

// Read 读出 path 的全部内容，最多 max 字节。文件不存在时返回的错误满足 errors.Is(err, fs.ErrNotExist)。
// 读之前核对：普通文件（不跟随符号链接）、属主是本进程的有效用户、组与其他用户不可写、大小不超过 max。
// Read 不取锁：改名是原子的，读到的总是某一次完整写入的内容；要“读后改写”用 Update。
func Read(path string, max int64) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|oNoFollow, 0)
	if err != nil {
		if isSymlinkErr(path, err) {
			return nil, fmt.Errorf("%s: %w: symbolic link", path, ErrUnsafeFile)
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if err := checkSafe(path, st); err != nil {
		return nil, err
	}
	if st.Size() > max {
		return nil, fmt.Errorf("%s: %w: %d bytes, limit %d", path, ErrTooLarge, st.Size(), max)
	}
	// 多读一个字节：Stat 之后文件仍可能被 root 改大，按实际读到的长度再判一次。
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("%s: %w: limit %d", path, ErrTooLarge, max)
	}
	return data, nil
}

func checkSafe(path string, st fs.FileInfo) error {
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s: %w: not a regular file (%s)", path, ErrUnsafeFile, st.Mode().Type())
	}
	if st.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s: %w: writable by group or others (%v)", path, ErrUnsafeFile, st.Mode().Perm())
	}
	if err := checkOwner(st); err != nil {
		return fmt.Errorf("%s: %w: %w", path, ErrUnsafeFile, err)
	}
	return nil
}

// OpenFile 与 os.OpenFile 相同，另带 O_NOFOLLOW：agent 的文件都在 root 独占的目录里，路径的最后
// 一段是符号链接本身就不正常，不跟随。
func OpenFile(path string, flag int, perm fs.FileMode) (*os.File, error) {
	return os.OpenFile(path, flag|oNoFollow, perm)
}

// EnsurePrivateDir 创建目录 dir（不存在时，权限 perm，父目录按需创建），核对它是本进程有效用户
// 所有、不是符号链接、组与其他用户不可写的目录，再把它的权限设成 perm。agent 的数据目录（0700）都经
// 它创建或检查。
//
// 已存在的目录比 perm 宽（例如事先建好的 0755 的 id/）时收紧到 perm，而不是照收：函数承诺的是私有
// 目录，实现规格 lifecycle §9.1 要求这些目录 0700。组或其他用户可写的目录不收紧而是报错：那样的
// 目录里可能已经被别人放了东西，收紧权限掩盖不了。核对与改权限经同一个打开的描述符（不跟随符号
// 链接），核对之后路径被换掉也改不到别处。
func EnsurePrivateDir(dir string, perm fs.FileMode) error {
	perm = perm.Perm()
	if err := os.MkdirAll(dir, perm); err != nil {
		return err
	}
	f, err := os.OpenFile(dir, os.O_RDONLY|oNoFollow|oDirectory, 0)
	if err != nil {
		if st, lerr := os.Lstat(dir); lerr == nil && st.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s: %w: symbolic link", dir, ErrUnsafeFile)
		}
		return err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%s: %w: not a directory (%s)", dir, ErrUnsafeFile, st.Mode().Type())
	}
	if st.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s: %w: writable by group or others (%v)", dir, ErrUnsafeFile, st.Mode().Perm())
	}
	if err := checkOwner(st); err != nil {
		return fmt.Errorf("%s: %w: %w", dir, ErrUnsafeFile, err)
	}
	if st.Mode().Perm() != perm {
		if err := f.Chmod(perm); err != nil {
			return fmt.Errorf("%s: set permissions %v: %w", dir, perm, err)
		}
	}
	return nil
}

// Write 原子地把 path 替换为 data（权限 perm），不取锁。调用方自己保证没有并发的写入者；
// 一般用 Update。
func Write(path string, data []byte, perm fs.FileMode) error {
	tmp := path + TempSuffix
	if err := at(path, StepCreateTemp); err != nil {
		return err
	}
	// 上次崩溃留下的临时文件先删掉；O_EXCL 保证这次写的是自己新建的文件，而不是别人预先放好的链接。
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|oNoFollow, perm)
	if err != nil {
		return err
	}
	fail := func(err error) error {
		var c errCrashed
		if errors.As(err, &c) {
			// 模拟进程死掉：不关文件以外的任何清理，临时文件留在原地。
			_ = f.Close()
			return err
		}
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	half := len(data) / 2
	if _, err := f.Write(data[:half]); err != nil {
		return fail(err)
	}
	if err := at(path, StepPartialWrite); err != nil {
		return fail(err)
	}
	if _, err := f.Write(data[half:]); err != nil {
		return fail(err)
	}
	if err := at(path, StepSyncTemp); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := at(path, StepRename); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := at(path, StepSyncDir); err != nil {
		return err
	}
	return SyncDir(filepath.Dir(path))
}

// SyncDir 对目录做 fsync，让目录项的变化（新建、改名、删除）落盘。
func SyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
}

// Lock 在 path+LockSuffix 上取 flock（exclusive 为 true 时排他，否则共享），返回释放函数。
// 锁文件不存在时以 0600 创建。
func Lock(path string, exclusive bool) (unlock func(), err error) {
	f, err := os.OpenFile(path+LockSuffix, os.O_RDWR|os.O_CREATE|oNoFollow, 0o600)
	if err != nil {
		return nil, err
	}
	if err := flock(f, exclusive); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock %s: %w", path+LockSuffix, err)
	}
	return func() {
		// 关闭描述符即释放 flock。
		_ = f.Close()
	}, nil
}

// ErrRead 包住 Update 读取当前内容时的错误（文件不存在除外），调用方据此区分“读不出”与“写不进”。
var ErrRead = errors.New("read current content")

// ErrNoChange 由 Update 的 fn 返回，表示不需要写回；Update 随即返回 nil。
var ErrNoChange = errors.New("no change")

// Update 在 path 的排他锁下读出当前内容（不存在时 cur 为 nil、exists 为 false），交给 fn，
// 再把 fn 的结果原子写回。fn 返回错误时不写，Update 返回该错误（ErrNoChange 时返回 nil）；
// 结果与当前内容逐字节相同时也不写。
func Update(path string, perm fs.FileMode, max int64, fn func(cur []byte, exists bool) ([]byte, error)) error {
	unlock, err := Lock(path, true)
	if err != nil {
		return err
	}
	defer unlock()
	cur, err := Read(path, max)
	exists := true
	if errors.Is(err, fs.ErrNotExist) {
		cur, exists, err = nil, false, nil
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRead, err)
	}
	next, err := fn(cur, exists)
	if errors.Is(err, ErrNoChange) {
		return nil
	}
	if err != nil {
		return err
	}
	if int64(len(next)) > max {
		return fmt.Errorf("%s: %w: new content is %d bytes, limit %d", path, ErrTooLarge, len(next), max)
	}
	if exists && bytes.Equal(cur, next) {
		return nil
	}
	return Write(path, next, perm)
}
