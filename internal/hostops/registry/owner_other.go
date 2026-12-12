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

package registry

import (
	"errors"
	"fmt"
)

// Owner 实现 System。内置仓库只装在 Linux 主机上；别的平台读不到 Unix 属主，安装在核对目录时就停下。
func (OSSystem) Owner(p string) (uid, gid int, err error) {
	return 0, 0, fmt.Errorf("%s: %w", p, errors.ErrUnsupported)
}
