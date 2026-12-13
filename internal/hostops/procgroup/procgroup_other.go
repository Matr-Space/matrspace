//go:build !unix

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

import "os/exec"

// Apply 在没有进程组的平台上什么都不做：exec.CommandContext 照旧只杀直接的进程。主机 agent 只在 Linux 上运行，
// 这个文件只为让共用的包能在别的平台上编译。
func Apply(cmd *exec.Cmd) {}
