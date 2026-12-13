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

package procgroup

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// Apply 设置 cmd：在新的进程组里启动（Setpgid），ctx 取消或到期时向整个进程组发 SIGKILL。要在 cmd.Start
// 之前调用；cmd 须由 exec.CommandContext 建出，否则 Cancel 不会被调用。
func Apply(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// 负的 pid 指进程组；Setpgid 之下进程组号等于子进程的 pid。
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			// 整组都已退出：按 os/exec 的约定报 ErrProcessDone，Wait 不把它当成取消失败。
			return os.ErrProcessDone
		}
		return err
	}
}
