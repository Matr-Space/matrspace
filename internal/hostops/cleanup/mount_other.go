//go:build !linux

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
	"fmt"

	"golang.org/x/sys/unix"
)

// 主机 agent 只在 Linux 上运行；别的系统上编译本包是为了开发机上跑测试（测试用假的 Mounter）。
func unmount(target string, _ bool) error {
	return fmt.Errorf("unmount %s: only supported on Linux", target)
}

// mountIdentity 在开发机上只比设备号（没有挂载 ID）。
func mountIdentity(fd int) (mountID, error) {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return mountID{}, err
	}
	return mountID{dev: uint64(st.Dev)}, nil
}
