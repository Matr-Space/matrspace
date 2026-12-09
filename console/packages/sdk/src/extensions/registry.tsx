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

import type { Contribution, ContributionOf, ContributionType } from './types';

/**
 * 扩展点登记表。内置页面与扩展用同一套登记接口（总体设计 4.8）。
 *
 * TODO(RFC 0003 §9.4、§9.6)：插件的登记项由宿主读 plugin.json 生成；showIf 的求值、
 * 路由的运行时注册与停用后移除，随插件加载器一起实现（路由判定标准见 RFC 0003 §9.6）。
 */
export interface ExtensionRegistry {
  /** 登记一项，返回撤销函数。同一扩展点内 id 重复时抛错。 */
  register(contribution: Contribution): () => void;
  /** 按登记顺序列出某类扩展点的全部登记项。 */
  list<T extends ContributionType>(type: T): readonly ContributionOf<T>[];
}

/** 创建一个内存里的登记表。只做登记与查询；除 id 重复外不做任何校验。 */
export function createExtensionRegistry(): ExtensionRegistry {
  const entries = new Map<ContributionType, Contribution[]>();

  return {
    register(contribution) {
      const list = entries.get(contribution.type) ?? [];
      if (list.some((existing) => existing.id === contribution.id)) {
        throw new Error(`contribution "${contribution.id}" is already registered for "${contribution.type}"`);
      }
      list.push(contribution);
      entries.set(contribution.type, list);
      return () => {
        const current = entries.get(contribution.type);
        if (current === undefined) {
          return;
        }
        const index = current.indexOf(contribution);
        if (index >= 0) {
          current.splice(index, 1);
        }
      };
    },
    list<T extends ContributionType>(type: T) {
      // Map 按 type 分桶，桶里只放同一 type 的登记项，所以这里的收窄成立。
      return [...(entries.get(type) ?? [])] as ContributionOf<T>[];
    },
  };
}

const ExtensionRegistryContext = createContext<ExtensionRegistry | null>(null);

export interface ExtensionRegistryProviderProps {
  registry: ExtensionRegistry;
  children?: ReactNode;
}

/** 由宿主提供登记表。 */
export function ExtensionRegistryProvider({ registry, children }: ExtensionRegistryProviderProps) {
  return <ExtensionRegistryContext value={registry}>{children}</ExtensionRegistryContext>;
}

/** 读取登记表。必须在 ExtensionRegistryProvider 之内调用。 */
export function useExtensionRegistry(): ExtensionRegistry {
  const registry = useContext(ExtensionRegistryContext);
  if (registry === null) {
    throw new Error('useExtensionRegistry must be used within an ExtensionRegistryProvider');
  }
  return registry;
}

/**
 * 读取某类扩展点的登记项。
 * TODO(RFC 0003 §9.6)：登记表变化时（插件启用、停用）通知订阅方重新渲染，随插件加载器实现。
 */
export function useContributions<T extends ContributionType>(type: T): readonly ContributionOf<T>[] {
  return useExtensionRegistry().list(type);
}
