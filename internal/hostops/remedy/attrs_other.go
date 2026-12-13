//go:build !linux && !darwin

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

package remedy

import (
	"io/fs"
	"os"
)

// keepAttrs 在没有属主与扩展属性概念的平台上什么也不做：修复只在 Linux 上运行（Apply 拒绝别的系统），这里只让
// 包能编译。
func keepAttrs(string, fs.FileInfo, *os.File) error { return nil }
