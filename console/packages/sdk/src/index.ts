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
 * UI 组件、布局原语与设计令牌由 @matrspace/ui 导出，与 SDK 按同一个 主.次 同步发布，SDK 不重导出
 * （RFC 0003 §9.1、§9.3，决定 H-5；总体设计 4.8 已按此改写）。
 *
 * 尚未提供、随实现补上的部分：
 * - TODO(RFC 0003 §9.6)：路由原语 Link、useNavigate、useParams、useSearch。插件不直接导入路由库，
 *   SDK 的原语基于宿主内部的路由库实现；宿主内部是 TanStack Router（RFC 0003 §9.6，已验证 7）。
 * - TODO(RFC 0003 §9.2)：共享模块清单 shared-modules.json（模块、版本范围、是否单例、弃用与别名），
 *   供构建预设 @matrspace/plugin-build 生成插件的 Module Federation 配置。
 * - TODO(RFC 0003 §9.3)：认证上下文、通知与确认对话框；访问检查已有 ApiClient.authorization.review
 *   （SelfSubjectAccessReview，只决定显示与否），基于它的数据钩子随宿主的请求缓存库进入 SDK。
 * - TODO(RFC 0003 §9.3，决定 H-6)：入口加副本标记 matr-module-copy:@matrspace/sdk，并把入口列入
 *   package.json 的 sideEffects（现为 false），供控制器的产物法核对。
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
  objectPath,
  podsPath,
  resourcePath,
  useApiClient,
  type ApiClient,
  type ApiClientProviderProps,
  type DeleteOptions,
  type ObjectRef,
  type PatchOptions,
  type PatchType,
  type PodListOptions,
  type PodLogOptions,
  type ResourceRef,
} from './api/client';
export {
  selfSubjectAccessReview,
  type AccessReviewAttributes,
  type SelfSubjectAccessReview,
} from './api/access';
export {
  DISCOVERY_ACCEPT,
  DiscoveryError,
  parseAggregatedDiscovery,
  parseApiResourceList,
  type ApiResource,
} from './api/discovery';
export {
  TABLE_ACCEPT,
  TableFormatError,
  toResourceTable,
  type ResourceTable,
  type ResourceTableColumn,
  type ResourceTableRow,
  type TableOptions,
} from './api/table';
export {
  ApiError,
  createHttpClient,
  CSRF_COOKIE_NAME,
  CSRF_HEADER_NAME,
  type HttpClient,
  type HttpClientOptions,
  type RequestOptions,
} from './api/http';
export { encodeSegment, gatewayPaths, PathSegmentError } from './api/paths';
// 只导出 Kubernetes 的通用类型与核心类型的最小子集；平台资源的类型由 CRD 的 OpenAPI 生成后再进入 SDK
// （TODO(总体设计 4.1“契约”；RFC 0003 §9.3)，见 api/types.ts）。
export type {
  Condition,
  Container,
  ContainerState,
  ContainerStatus,
  KubeObject,
  ListMeta,
  ListOptions,
  ObjectList,
  ObjectMeta,
  OwnerReference,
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
