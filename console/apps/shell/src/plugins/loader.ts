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

import { gatewayPaths, type ExtensionRegistry } from '@matrspace/sdk';

/**
 * 控制台加载一个受信插件需要的信息，取自 UIPlugin（RFC 0003 §9.5 的字段表）。
 * TODO(实现，RFC 0003 §9.5，决定 H-8)：已启用、未暂停的 UIPlugin 清单从哪个端点取，是网关与外壳之间的
 * 内核内部约定，随实现写定并写进 API 参考。
 */
export interface EnabledPlugin {
  /** 扩展名。 */
  name: string;
  /** ui 子制品 manifest 的 digest，用在静态资源路径里。 */
  uiDigest: string;
  /** 插件声明的插件 API 范围。 */
  pluginAPI: string;
}

/** 插件静态资源的基路径：/plugins/<扩展名>/<digest>/（RFC 0003 §9.5）。 */
export function pluginBasePath(plugin: EnabledPlugin): string {
  return gatewayPaths.plugin(plugin.name, plugin.uiDigest);
}

/**
 * 加载已启用的受信插件并登记它们的扩展点。脚手架阶段不实现。
 *
 * TODO(RFC 0003 §9.1、§9.4、§9.5、§9.6、§17 验证 7)：
 * - 读 plugin.json，按 pluginAPI 范围核对宿主的 PLUGIN_API_VERSION，不兼容的不加载；
 * - 经 Module Federation 运行时把插件注册为 remote，资源基路径在运行时注入，不写死在产物里；
 * - 把 contributions 里的 component 解析成按需加载的组件并登记，路由在宿主的通配路由下挂载；
 * - 网关返回 503 的插件显示为“暂不可用”，宿主其余部分不受影响。
 */
export function loadPlugins(plugins: readonly EnabledPlugin[], _registry: ExtensionRegistry): Promise<void> {
  if (plugins.length === 0) {
    return Promise.resolve();
  }
  return Promise.reject(new Error('plugin loading is not implemented yet'));
}
