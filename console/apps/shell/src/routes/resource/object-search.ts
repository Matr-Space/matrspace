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

function optionalString(value: unknown): string | undefined {
  return typeof value === 'string' && value !== '' ? value : undefined;
}

/**
 * 对象详情页的页签：概要、YAML、日志（Pod）、容器组与版本记录（工作负载，长连接规格 W11）。
 * 页签在查询参数里，容器组里“看日志”的链接能直接打开某个 Pod 的日志页签与容器。
 */
export const objectTabs = ['overview', 'yaml', 'logs', 'pods', 'revisions'] as const;
export type ObjectTab = (typeof objectTabs)[number];

/** 对象详情页的查询参数：页签与容器（日志页签默认选中的容器）。都可省略，省略页签即概要。 */
export interface ObjectSearch {
  tab?: ObjectTab;
  container?: string;
}

function isObjectTab(value: unknown): value is ObjectTab {
  return typeof value === 'string' && (objectTabs as readonly string[]).includes(value);
}

export function validateObjectSearch(search: Record<string, unknown>): ObjectSearch {
  return {
    tab: isObjectTab(search.tab) && search.tab !== 'overview' ? search.tab : undefined,
    container: optionalString(search.container),
  };
}
