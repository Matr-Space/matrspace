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

/*
 * 前端扩展点的类型（总体设计 4.7 的九类；RFC 0003 §9.4 的 type 与关键字段）。
 *
 * 这里只给类型签名，供内置模块在代码里登记、供宿主据 plugin.json 生成登记项。
 * 名称与字段以 RFC 0003 §9.4 定稿文本为准，随实现补齐；九类扩展点的属性契约属于版本化的插件 API（RFC 0003 §9.1）。
 */

import type { ComponentType } from 'react';

import type { KubeObject } from '../api/types';
import type { Scope, ScopeKind } from '../scope';

/** 按需加载的组件。插件的组件只在首次用到时加载（RFC 0003 §9.6 判定标准第 3 项）。 */
export type ComponentLoader<P> = () => Promise<{ default: ComponentType<P> }>;

/** 扩展点作用的资源：API 组与 kind（核心组写空串）。 */
export interface ResourceTarget {
  group: string;
  kind: string;
  /** 只针对某个版本时填写。 */
  version?: string;
}

/**
 * 访问检查的描述，控制台据此决定是否显示某个登记项。
 * 它只是视图，不是授权；授权在每个请求上由网关与 apiserver 裁决（RFC 0003 §9.4）。
 * TODO(实现，RFC 0003 §9.4，决定 H-8)：取 SelfSubjectAccessReview 的 resourceAttributes 子集；没写 namespace、
 * cluster 时取扩展点上下文里的；求值方式随 D 线阶段二的扩展前端运行时写定。
 */
export interface AccessCheck {
  verb: string;
  group: string;
  resource: string;
  namespace?: string;
  cluster?: string;
}

interface ContributionBase {
  /** 登记项的标识，在同一扩展点内唯一。 */
  id: string;
  showIf?: AccessCheck;
}

/** 导航菜单（四种作用域）。 */
export interface NavContribution extends ContributionBase {
  type: 'nav';
  scope: ScopeKind;
  /** i18n 键。 */
  title: string;
  path: string;
  order?: number;
}

export interface RouteComponentProps {
  scope: Scope;
  params: Readonly<Record<string, string>>;
}

/** 路由页面。 */
export interface RouteContribution extends ContributionBase {
  type: 'route';
  scope: ScopeKind;
  path: string;
  component: ComponentLoader<RouteComponentProps>;
}

export interface ResourceTabProps {
  object: KubeObject;
  cluster: string;
  scope: Scope;
}

/** 资源详情页签。 */
export interface ResourceTabContribution extends ContributionBase {
  type: 'resourceTab';
  target: ResourceTarget;
  /** i18n 键。 */
  title: string;
  component: ComponentLoader<ResourceTabProps>;
}

export interface ResourceActionProps {
  /** 单个对象的操作只有一项；批量操作为列表。 */
  objects: readonly KubeObject[];
  cluster: string;
  scope: Scope;
  /** 操作结束（完成或取消）时调用。 */
  onDone: () => void;
}

/** 资源操作。执行一律经 SDK 的 API 客户端，以用户身份（RFC 0003 §9.4）。 */
export interface ResourceActionContribution extends ContributionBase {
  type: 'resourceAction';
  target: ResourceTarget;
  /** i18n 键。 */
  title: string;
  bulk?: boolean;
  component: ComponentLoader<ResourceActionProps>;
}

export interface ColumnRendererProps {
  /** 列定义（ColumnSet）里该列按 jsonPath 取到的值。 */
  value: unknown;
  object: KubeObject;
}

/** 列表列：被 ColumnSet 的 render: component 引用（RFC 0003 §10.3）。 */
export interface ColumnRendererContribution extends ContributionBase {
  type: 'columnRenderer';
  component: ComponentLoader<ColumnRendererProps>;
}

export interface OverviewCardProps {
  scope: Scope;
}

/** 概览卡片。 */
export interface OverviewCardContribution extends ContributionBase {
  type: 'overviewCard';
  scope: ScopeKind;
  size?: 'small' | 'medium' | 'large';
  component: ComponentLoader<OverviewCardProps>;
}

export interface CreateFormStepProps {
  /** 表单以完整对象为状态，未渲染的字段原样保留（总体设计 4.8）。 */
  object: KubeObject;
  onChange: (next: KubeObject) => void;
}

/** 创建表单步骤。校验以 server-side dry-run 为准（总体设计 4.8）。 */
export interface CreateFormStepContribution extends ContributionBase {
  type: 'createFormStep';
  target: ResourceTarget;
  /** i18n 键。 */
  title: string;
  /** 插入位置：在某个步骤之前或之后；都不填时追加到末尾。 */
  position?: { before?: string; after?: string };
  component: ComponentLoader<CreateFormStepProps>;
}

export interface SettingsPageProps {
  scope: Scope;
}

/** 设置页。 */
export interface SettingsPageContribution extends ContributionBase {
  type: 'settingsPage';
  scope: ScopeKind;
  /** i18n 键。 */
  title: string;
  component: ComponentLoader<SettingsPageProps>;
}

/** AI 上下文提供者返回的数据至多 16 KiB（RFC 0003 §9.4）。 */
export const AI_CONTEXT_MAX_BYTES = 16 * 1024;

export interface AIContextRequest {
  scope: Scope;
  object?: KubeObject;
  cluster?: string;
}

/**
 * AI 上下文提供者：只对受信插件开放。返回的结构化数据先在侧栏展示给用户，再随对话发给助手；
 * 助手按不可信数据处理（总体设计 4.9 A；RFC 0003 §9.4）。
 * TODO(RFC 0003 §9.4、总体设计 4.9)：大小上限的强制点与展示方式随助手侧栏定。
 */
export interface AIContextProviderContribution extends ContributionBase {
  type: 'aiContextProvider';
  /** 针对某类资源，或者针对某个页面路径，二选一。 */
  target?: ResourceTarget;
  page?: string;
  provide: (request: AIContextRequest) => Promise<unknown>;
}

/** 九类扩展点的登记项。 */
export type Contribution =
  | NavContribution
  | RouteContribution
  | ResourceTabContribution
  | ResourceActionContribution
  | ColumnRendererContribution
  | OverviewCardContribution
  | CreateFormStepContribution
  | SettingsPageContribution
  | AIContextProviderContribution;

export type ContributionType = Contribution['type'];

/** 按扩展点种类取登记项的类型。 */
export type ContributionOf<T extends ContributionType> = Extract<Contribution, { type: T }>;

/** 全部扩展点种类，顺序同总体设计 4.7。 */
export const contributionTypes = [
  'nav',
  'route',
  'resourceTab',
  'resourceAction',
  'columnRenderer',
  'overviewCard',
  'createFormStep',
  'settingsPage',
  'aiContextProvider',
] as const satisfies readonly ContributionType[];

/**
 * ui 子制品根目录的 plugin.json（RFC 0003 §9.4）。宿主只读它就能画出导航，组件按需加载。
 * 其中 component 是 Module Federation 清单里暴露的模块名，由宿主解析成 ComponentLoader。
 * TODO(RFC 0003 §9.4、§9.5)：清单的完整格式、files 摘要的核对与运行时加载随插件加载器定。
 */
export interface PluginManifest {
  name: string;
  /** 插件兼容的插件 API 范围，例如 ">=0.6.0 <0.7.0"。 */
  pluginAPI: string;
  /** Module Federation 清单的相对路径。 */
  remote: string;
  contributions: readonly PluginManifestContribution[];
  files: readonly { path: string; sha256: string }[];
}

/** plugin.json 里的登记项：component 是字符串形式的模块名，其余字段同代码登记。 */
export type PluginManifestContribution = {
  [T in ContributionType]: Omit<ContributionOf<T>, 'component' | 'provide'> & { component?: string };
}[ContributionType];
