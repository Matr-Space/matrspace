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

package hostops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strings"
)

// cgroup 版本的取值。
const (
	CgroupV2      = "v2"
	CgroupV1      = "v1"
	CgroupHybrid  = "v1+v2 (hybrid)"
	CgroupUnknown = "unknown"
)

// SystemInfo 是只读取得的主机事实。
type SystemInfo struct {
	// KernelVersion 是内核版本，取自 /proc/sys/kernel/osrelease。
	KernelVersion string
	// CgroupVersion 是 cgroup 的挂载形态：v2、v1、混合或未知。
	CgroupVersion string
}

// ProbeSystem 从以根目录为起点的文件系统里读取内核版本与 cgroup 版本，只读。fsys 通常是
// os.DirFS("/")；测试里可以换成 fstest.MapFS。
//
// cgroup 的判断：/sys/fs/cgroup/cgroup.controllers 存在即 cgroup v2 统一层级；否则
// /sys/fs/cgroup/unified/cgroup.controllers 存在即混合模式；否则 /sys/fs/cgroup 是目录即 v1。
func ProbeSystem(fsys fs.FS) (SystemInfo, error) {
	raw, err := fs.ReadFile(fsys, "proc/sys/kernel/osrelease")
	if err != nil {
		return SystemInfo{}, fmt.Errorf("read kernel version: %w", err)
	}
	info := SystemInfo{KernelVersion: strings.TrimSpace(string(raw)), CgroupVersion: CgroupUnknown}

	switch {
	case exists(fsys, "sys/fs/cgroup/cgroup.controllers"):
		info.CgroupVersion = CgroupV2
	case exists(fsys, "sys/fs/cgroup/unified/cgroup.controllers"):
		info.CgroupVersion = CgroupHybrid
	case isDir(fsys, "sys/fs/cgroup"):
		info.CgroupVersion = CgroupV1
	}
	return info, nil
}

func exists(fsys fs.FS, name string) bool {
	_, err := fs.Stat(fsys, name)
	return err == nil
}

func isDir(fsys fs.FS, name string) bool {
	st, err := fs.Stat(fsys, name)
	return err == nil && st.IsDir()
}

// SystemInfoCheck 是一项只读检查的示例：打印本机的 cgroup 版本与内核版本，不做判定。
//
// TODO(RFC 0004 §6.2)：判定表里的内核版本下限、是否要求 cgroup v2，以及按发行版的支持矩阵
// （总体设计 7.2），按 RFC 0004 定稿的判定表实现时把结果从 Info 改为 Pass、Warn 或 Fail。
type SystemInfoCheck struct {
	// FS 是根文件系统；为空时用 os.DirFS("/")。
	FS fs.FS
	// GOOS 是当前操作系统；为空时取 runtime.GOOS。测试里可以改。
	GOOS string
}

var _ Check = SystemInfoCheck{}

// Name 实现 Check。
func (SystemInfoCheck) Name() string { return "system-info" }

// Run 实现 Check。不是 Linux 时返回 Unsupported 并说明原因，不报错。
func (c SystemInfoCheck) Run(_ context.Context) Result {
	goos := c.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	res := Result{Name: c.Name()}
	if goos != "linux" {
		res.Status = StatusUnsupported
		res.Message = fmt.Sprintf("主机预检只支持 Linux（主机 agent 运行在自建集群的 Linux 主机上，总体设计 3.2、7.2）；"+
			"当前系统是 %s/%s，跳过 cgroup 与内核版本检查", goos, runtime.GOARCH)
		return res
	}

	fsys := c.FS
	if fsys == nil {
		fsys = os.DirFS("/")
	}
	info, err := ProbeSystem(fsys)
	if err != nil {
		res.Status = StatusWarn
		res.Message = "无法读取本机信息：" + err.Error()
		if errors.Is(err, fs.ErrPermission) {
			res.Message += "（权限不足）"
		}
		return res
	}
	res.Status = StatusInfo
	res.Message = fmt.Sprintf("内核 %s，cgroup %s", info.KernelVersion, info.CgroupVersion)
	res.Details = map[string]string{
		"kernelVersion": info.KernelVersion,
		"cgroupVersion": info.CgroupVersion,
	}
	return res
}
