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

import { createContext, useContext, type ReactNode } from 'react';

/**
 * 作用域的种类：控制台的三种视角（平台管理、集群运维、租户/应用）由作用域上下文切换
 * （总体设计 4.8），导航与扩展点按这四种作用域登记（总体设计 4.7；RFC 0003 §9.4）。
 */
export type ScopeKind = 'platform' | 'cluster' | 'workspace' | 'project';

export interface PlatformScope {
  kind: 'platform';
}

export interface ClusterScope {
  kind: 'cluster';
  /** 平台 Cluster 的名字（cluster.matrspace.com）。 */
  cluster: string;
}

export interface WorkspaceScope {
  kind: 'workspace';
  workspace: string;
}

/** 项目的一个环境：（集群, 命名空间）（总体设计 4.3）。 */
export interface ProjectEnvironment {
  cluster: string;
  namespace: string;
}

export interface ProjectScope {
  kind: 'project';
  workspace: string;
  project: string;
  /**
   * 当前选中的环境。Project 可以绑定 1..N 个环境（总体设计 4.3）。
   * TODO(RFC 0001)：项目与环境的字段名随 tenant 组的类型定稿后对齐。
   */
  environment?: ProjectEnvironment;
}

export type Scope = PlatformScope | ClusterScope | WorkspaceScope | ProjectScope;

/** 平台作用域的常量，供外壳与测试使用。 */
export const platformScope: PlatformScope = { kind: 'platform' };

export interface ScopeContextValue {
  /** 当前作用域。 */
  scope: Scope;
  /**
   * 当前扩展在当前集群的已装版本；插件据此对旧版本的成员集群侧组件降级展示
   * （总体设计 4.7 规则 2；RFC 0003 §5.6）。内置页面与不涉及集群的作用域下为 undefined。
   * TODO(RFC 0003 §5.3、RFC 0002 §6.3)：取值来自 Installation 的逐集群状态，接入方式随实现写定。
   */
  installedVersion?: string;
}

const ScopeContext = createContext<ScopeContextValue | null>(null);

export interface ScopeProviderProps {
  value: ScopeContextValue;
  children?: ReactNode;
}

/** 由宿主在每个页面外层提供作用域；插件只读取，不自行提供。 */
export function ScopeProvider({ value, children }: ScopeProviderProps) {
  return <ScopeContext value={value}>{children}</ScopeContext>;
}

/** 读取当前作用域上下文。必须在 ScopeProvider 之内调用。 */
export function useScope(): ScopeContextValue {
  const value = useContext(ScopeContext);
  if (value === null) {
    throw new Error('useScope must be used within a ScopeProvider');
  }
  return value;
}
