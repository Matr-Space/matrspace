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

package remote

import (
	"io"
	"sync"

	"github.com/rancher/remotedialer"
	"github.com/sirupsen/logrus"
)

var quietOnce sync.Once

// quietLibrary 在第一个会话建立之前关掉 remotedialer 的数据日志与 logrus 输出（多集群规格 C20）：
//
//   - remotedialer 在环境变量 CATTLE_TUNNEL_DATA_DEBUG=true 时打印隧道里的每段数据。内层虽是密文，也不留痕；
//   - logrus 只有 remotedialer 在用，它的日志不带集群身份，本包在会话边界上自己用 logr 记。
//
// 两者都是进程级的全局变量，所以只写一次，且在任何会话的协程读它们之前（sync.Once 保证先后关系）。
// NewServer 与 Connector.Serve 都先调它。
func quietLibrary() {
	quietOnce.Do(func() {
		remotedialer.PrintTunnelData = false
		logrus.SetOutput(io.Discard)
	})
}
