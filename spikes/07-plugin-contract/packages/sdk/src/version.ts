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

/**
 * 宿主实现的插件 API 版本（semver）。
 *
 * - 插件 API 指插件可以依赖的全部宿主行为，作为一个整体带一个版本号；它的主.次等于
 *   @matrspace/sdk 的主.次，@matrspace/ui 同步发布同一个主.次（RFC 0003 §9.1）。单测核对这条对应关系。
 * - 1.0 之前为 0.x，次版本之间允许不兼容变更，须附迁移说明；补丁版本不得有不兼容变更
 *   （总体设计 4.7；RFC 0003 §9.8）。
 *
 * TODO(RFC 0003 §9.8)：插件 API 从 v0.6 起对外，届时为 0.6.x；脚手架阶段先用 0.0.0。
 * TODO(RFC 0003 §9.1)：宿主在运行时怎样宣告这个版本、加载插件前怎样按 plugin.json 的 pluginAPI
 * 范围核对，随插件加载器一起定。
 */
export const PLUGIN_API_VERSION = '0.0.0';
