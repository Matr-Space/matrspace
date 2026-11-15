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

// Package e2e 放 kind 多集群端到端测试（hub 加成员集群）。
//
// 设计依据：总体设计 10.2（测试分层：单元、envtest、kind 多集群 e2e、Playwright）。
// 脚手架阶段不写真实用例；装机矩阵 e2e 在虚拟机上运行，不在 kind 里。
package e2e
