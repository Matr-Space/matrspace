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

package gateway

import "flag"

// LongConnOptions 是长连接（exec、attach、端口转发、watch 与日志跟随）的寿命与数量上限
// （RFC 0001 §6.9；RFC 0002 §9.6）。
//
// 目前没有参数：这一组是 v0.3.0 计划 P2.2 的落点（--exec-max-connection-age、
// --stream-max-connection-age、--terminal-idle-timeout、--max-long-connections-per-cluster），
// 它只改本文件。
type LongConnOptions struct{}

func (o *LongConnOptions) setDefaults() {}

func (o *LongConnOptions) bindFlags(*flag.FlagSet) {}

func (o *LongConnOptions) validate() error { return nil }
