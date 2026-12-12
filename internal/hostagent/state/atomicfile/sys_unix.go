//go:build unix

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

package atomicfile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

// oNoFollow 让打开符号链接直接失败：agent 的文件都在 root 独占的目录里，出现链接本身就不正常。
const oNoFollow = syscall.O_NOFOLLOW

// oDirectory 让打开非目录直接失败（ENOTDIR），不会在命名管道之类的文件上阻塞。
const oDirectory = syscall.O_DIRECTORY

func isSymlinkErr(path string, err error) bool {
	if !errors.Is(err, syscall.ELOOP) {
		return false
	}
	st, lerr := os.Lstat(path)
	return lerr == nil && st.Mode()&fs.ModeSymlink != 0
}

func flock(f *os.File, exclusive bool) error {
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
	for {
		err := syscall.Flock(int(f.Fd()), how)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}

func checkOwner(st fs.FileInfo) error {
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("no ownership information")
	}
	if euid := os.Geteuid(); int(sys.Uid) != euid {
		return fmt.Errorf("owned by uid %d, expected %d", sys.Uid, euid)
	}
	return nil
}
