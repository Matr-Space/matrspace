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
 * @matrspace/sdk：插件面向的入口，运行时由宿主作为单例提供（总体设计 4.8；RFC 0003 §9.2、§9.3）。
 * 内置页面与扩展使用同一套 SDK；类型随 npm 包发布，不在运行时拉取。
 *
 * 尚未提供、待设计定稿后补上的部分：
 * - TODO(RFC 0003 §9.6)：路由原语 Link、useNavigate、useParams、useSearch。插件不直接导入路由库，
 *   SDK 的原语基于宿主内部的路由库实现；宿主内部用哪个路由库待验证 7。
 * - TODO(RFC 0003 §9.2)：共享模块清单 shared-modules.json（模块、版本范围、是否单例、弃用与别名），
 *   供构建预设 @matrspace/plugin-build 生成插件的 Module Federation 配置。
 * - TODO(RFC 0003 §9.3)：认证上下文、通知与确认对话框、访问检查的辅助函数（只决定显示与否）。
 * - TODO(总体设计 4.8、RFC 0003 §9.3)：总体设计 4.8 把 UI 组件列为 SDK 的一部分，RFC 0003 §9.3 把它们
 *   放在单独共享的 @matrspace/ui；暂按 RFC，SDK 不重导出 ui，待评审确认。
 */

export { PLUGIN_API_VERSION } from './version';

export {
  platformScope,
  ScopeProvider,
  useScope,
  type ClusterScope,
  type PlatformScope,
  type ProjectEnvironment,
  type ProjectScope,
  type Scope,
  type ScopeContextValue,
  type ScopeKind,
  type ScopeProviderProps,
  type WorkspaceScope,
} from './scope';

export {
  ApiClientProvider,
  createApiClient,
  podsPath,
  resourcePath,
  useApiClient,
  type ApiClient,
  type ApiClientProviderProps,
  type PodListOptions,
  type ResourceRef,
} from './api/client';
export {
  ApiError,
  createHttpClient,
  CSRF_COOKIE_NAME,
  CSRF_HEADER_NAME,
  type HttpClient,
  type HttpClientOptions,
  type RequestOptions,
} from './api/http';
export { gatewayPaths } from './api/paths';
// 只导出 Kubernetes 的通用类型与核心类型的最小子集；平台资源的类型由 CRD 的 OpenAPI 生成后再进入 SDK
// （TODO(总体设计 4.1“契约”；RFC 0003 §9.3)，见 api/types.ts）。
export type {
  Condition,
  KubeObject,
  ListMeta,
  ListOptions,
  ObjectList,
  ObjectMeta,
  Pod,
  PodList,
  Status,
} from './api/types';

export {
  createExtensionRegistry,
  ExtensionRegistryProvider,
  useContributions,
  useExtensionRegistry,
  type ExtensionRegistry,
  type ExtensionRegistryProviderProps,
} from './extensions/registry';
export {
  AI_CONTEXT_MAX_BYTES,
  contributionTypes,
  type AccessCheck,
  type AIContextProviderContribution,
  type AIContextRequest,
  type ColumnRendererContribution,
  type ColumnRendererProps,
  type ComponentLoader,
  type Contribution,
  type ContributionOf,
  type ContributionType,
  type CreateFormStepContribution,
  type CreateFormStepProps,
  type NavContribution,
  type OverviewCardContribution,
  type OverviewCardProps,
  type PluginManifest,
  type PluginManifestContribution,
  type ResourceActionContribution,
  type ResourceActionProps,
  type ResourceTabContribution,
  type ResourceTabProps,
  type ResourceTarget,
  type RouteComponentProps,
  type RouteContribution,
  type SettingsPageContribution,
  type SettingsPageProps,
} from './extensions/types';

export {
  createI18n,
  defaultLocale,
  I18nProvider,
  isLocale,
  supportedLocales,
  useI18n,
  type CreateI18nOptions,
  type I18n,
  type I18nProviderProps,
  type Locale,
  type MessageCatalog,
  type Messages,
  type TranslateParams,
} from './i18n';

// 以下为验证 7 的原型补充（不在脚手架里）。
export {
  Link,
  matchPluginPath,
  NotFoundProvider,
  PluginRouteBaseProvider,
  PluginRoutes,
  RouterAdapterProvider,
  useNavigate,
  useParams,
  usePathname,
  usePluginRouteBase,
  useSearch,
  type LinkProps,
  type NavigateFn,
  type NavigateOptions,
  type PluginRouteBaseProviderProps,
  type PluginRouteDef,
  type PluginRoutesProps,
  type RouterAdapter,
  type RouterAdapterProviderProps,
} from './router';

/**
 * 本模块实例的随机标识。宿主与插件各读一次并比较，用来核对插件拿到的是宿主的单例（RFC 0003 §9.2）。
 */
export const sdkInstanceId: string = Math.random().toString(36).slice(2);

/**
 * 副本标记（RFC 0003 §9.2，验证 7 复核后补）：本包的代码被打进某个产物时，下面这个字符串一定留在产物里——
 * 入口文件列在 package.json 的 sideEffects 里，摇树不会跳过它，压缩器也不会删掉有副作用的语句。
 * 控制器在插件的 JS 产物里找它，判断插件是否带了自己的副本（不依赖可能被摇树去掉的函数或报错文字）。
 * 运行时同时计数：同一页面里本包被求值了几次，宿主可以据此发现插件带进来的第二份。
 */
const copies = ((globalThis as { __MATR_MODULE_COPIES__?: Record<string, number> }).__MATR_MODULE_COPIES__ ??= {});
copies['matr-module-copy:@matrspace/sdk'] = (copies['matr-module-copy:@matrspace/sdk'] ?? 0) + 1;
