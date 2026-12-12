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

package atomicfile

import (
	"errors"
	"io/fs"
	"os"
)

// 主机 agent 只在 Linux 上运行；其他系统上本包只为能编译，读写一律报不支持，不假装有锁与属主核对。

const oNoFollow = 0

const oDirectory = 0

func isSymlinkErr(string, error) bool { return false }

func flock(*os.File, bool) error { return errors.ErrUnsupported }

func checkOwner(fs.FileInfo) error { return errors.ErrUnsupported }
