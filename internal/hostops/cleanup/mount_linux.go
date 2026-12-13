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

//go:build linux

package cleanup

import (
	"fmt"
	"syscall"
)

// umountNoFollow 是 umount2(2) 的 UMOUNT_NOFOLLOW（include/linux/fs.h，自 Linux 2.6.34）：target 的最后
// 一段是符号链接时不跟随。syscall 包没有这个常量。
const umountNoFollow = 0x8

func unmount(target string, detach bool) error {
	flags := umountNoFollow
	if detach {
		flags |= syscall.MNT_DETACH
	}
	if err := syscall.Unmount(target, flags); err != nil {
		return fmt.Errorf("unmount %s: %w", target, err)
	}
	return nil
}
