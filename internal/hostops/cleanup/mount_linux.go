//go:build linux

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

package cleanup

import (
	"errors"
	"fmt"
	"syscall"

	"golang.org/x/sys/unix"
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

// mountIdentity 用 statx(2) 读目录描述符的设备号与挂载 ID（STATX_MNT_ID，Linux 5.8 起；一级系统的内核都
// 更新）。挂载 ID 让同一文件系统的绑定挂载也认得出：kubelet 给 Pod 的本地卷做的绑定挂载与本地卷在同一个
// 设备上，只比设备号认不出。内核不给挂载 ID 时只比设备号。
func mountIdentity(fd int) (mountID, error) {
	var stx unix.Statx_t
	err := unix.Statx(fd, "", unix.AT_EMPTY_PATH|unix.AT_SYMLINK_NOFOLLOW, unix.STATX_TYPE|unix.STATX_MNT_ID, &stx)
	if errors.Is(err, unix.ENOSYS) {
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			return mountID{}, err
		}
		return mountID{dev: st.Dev}, nil
	}
	if err != nil {
		return mountID{}, err
	}
	id := mountID{dev: unix.Mkdev(stx.Dev_major, stx.Dev_minor)}
	if stx.Mask&unix.STATX_MNT_ID != 0 {
		id.mnt, id.hasMnt = stx.Mnt_id, true
	}
	return id, nil
}
