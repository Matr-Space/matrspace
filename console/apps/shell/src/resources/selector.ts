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
 * 标签选择器：把工作负载的 spec.selector（metav1.LabelSelector）写成列表请求的 labelSelector 查询参数，
 * 用来列出它的 Pod、ReplicaSet 与 ControllerRevision（长连接规格 W11，kubectl 同样按选择器列）；
 * 另有查询串一侧的解析与匹配，供模拟网关按 labelSelector 过滤，并用于双向核对。
 *
 * 写法与 apimachinery 的 labels.Selector.String() 一致：各项按键排序，In、NotIn 的值排序；
 * 结果不做 URL 编码，由 HTTP 客户端的 URLSearchParams 编码。
 */

export type LabelSelectorOperator = 'In' | 'NotIn' | 'Exists' | 'DoesNotExist';

/** metav1.LabelSelectorRequirement。 */
export interface LabelSelectorRequirement {
  key: string;
  operator: LabelSelectorOperator | (string & {});
  values?: string[];
}

/** metav1.LabelSelector。 */
export interface LabelSelector {
  matchLabels?: Record<string, string>;
  matchExpressions?: LabelSelectorRequirement[];
}

/** 查询串里的一项要求。 */
export type SelectorTerm =
  | { key: string; op: 'eq' | 'ne'; value: string }
  | { key: string; op: 'in' | 'notin'; values: string[] }
  | { key: string; op: 'exists' | 'notexists' };

function termString(term: SelectorTerm): string {
  switch (term.op) {
    case 'eq':
      return `${term.key}=${term.value}`;
    case 'ne':
      return `${term.key}!=${term.value}`;
    case 'in':
      return `${term.key} in (${[...term.values].sort().join(',')})`;
    case 'notin':
      return `${term.key} notin (${[...term.values].sort().join(',')})`;
    case 'exists':
      return term.key;
    case 'notexists':
      return `!${term.key}`;
  }
}

/**
 * LabelSelector → 查询串。与 metav1.LabelSelectorAsSelector 一样拒绝不合法的选择器（返回 undefined）：
 * 未知的运算符、In 与 NotIn 没有值、Exists 与 DoesNotExist 带了值。
 * 空选择器（{}）得到空串，即“全部”；调用方自己决定要不要拿它去列表（工作负载的选择器不允许为空）。
 */
export function labelSelectorString(selector: LabelSelector | undefined): string | undefined {
  if (selector === undefined) {
    return undefined;
  }
  const terms: SelectorTerm[] = Object.entries(selector.matchLabels ?? {}).map(([key, value]) => ({ key, op: 'eq', value }));
  for (const requirement of selector.matchExpressions ?? []) {
    const values = requirement.values ?? [];
    switch (requirement.operator) {
      case 'In':
      case 'NotIn':
        if (values.length === 0) {
          return undefined;
        }
        terms.push({ key: requirement.key, op: requirement.operator === 'In' ? 'in' : 'notin', values });
        break;
      case 'Exists':
      case 'DoesNotExist':
        if (values.length > 0) {
          return undefined;
        }
        terms.push({ key: requirement.key, op: requirement.operator === 'Exists' ? 'exists' : 'notexists' });
        break;
      default:
        return undefined;
    }
  }
  // 按键排序（稳定排序，同一个键的多项保持原有顺序），与 apimachinery 一致。
  return terms
    .map((term, index) => ({ term, index }))
    .sort((a, b) => (a.term.key < b.term.key ? -1 : a.term.key > b.term.key ? 1 : a.index - b.index))
    .map(({ term }) => termString(term))
    .join(',');
}

/** 按 LabelSelector 直接判断标签是否匹配（metav1 的语义；选择器不合法时不匹配）。 */
export function matchesLabelSelector(labels: Readonly<Record<string, string>> | undefined, selector: LabelSelector): boolean {
  const text = labelSelectorString(selector);
  if (text === undefined) {
    return false;
  }
  const own = labels ?? {};
  const has = (key: string) => Object.prototype.hasOwnProperty.call(own, key);
  for (const [key, value] of Object.entries(selector.matchLabels ?? {})) {
    if (!has(key) || own[key] !== value) {
      return false;
    }
  }
  for (const r of selector.matchExpressions ?? []) {
    const values = r.values ?? [];
    const ok =
      r.operator === 'In'
        ? has(r.key) && values.includes(own[r.key] ?? '')
        : r.operator === 'NotIn'
          ? !has(r.key) || !values.includes(own[r.key] ?? '')
          : r.operator === 'Exists'
            ? has(r.key)
            : !has(r.key);
    if (!ok) {
      return false;
    }
  }
  return true;
}

/** 查询串里允许的键与值的字符（标签的键可带 DNS 前缀与 /，值可为空）。 */
const KEY = /^([a-z0-9]([-a-z0-9.]*[a-z0-9])?\/)?[A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?$/;
const VALUE = /^([A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?)?$/;

/** 按顶层逗号拆分（括号里的逗号不拆）。括号不配对时返回 undefined。 */
function splitTopLevel(text: string): string[] | undefined {
  const parts: string[] = [];
  let depth = 0;
  let start = 0;
  for (let i = 0; i < text.length; i += 1) {
    const ch = text[i];
    if (ch === '(') {
      depth += 1;
    } else if (ch === ')') {
      depth -= 1;
      if (depth < 0) {
        return undefined;
      }
    } else if (ch === ',' && depth === 0) {
      parts.push(text.slice(start, i));
      start = i + 1;
    }
  }
  if (depth !== 0) {
    return undefined;
  }
  parts.push(text.slice(start));
  return parts;
}

function parseValues(list: string): string[] | undefined {
  // 空集合不合法（labels.NewRequirement：in、notin 的值不能为空）。
  if (list.trim() === '') {
    return undefined;
  }
  const values = list.split(',').map((v) => v.trim());
  return values.every((v) => VALUE.test(v)) ? values : undefined;
}

function parseTerm(raw: string): SelectorTerm | undefined {
  const text = raw.trim();
  const setMatch = /^(\S+)\s+(in|notin)\s*\((.*)\)$/.exec(text);
  if (setMatch !== null) {
    const [, key = '', op, list = ''] = setMatch;
    const values = parseValues(list);
    if (!KEY.test(key) || values === undefined) {
      return undefined;
    }
    return { key, op: op === 'in' ? 'in' : 'notin', values };
  }
  const cmp = /^([^=!\s]+)\s*(==|!=|=)\s*(\S*)$/.exec(text);
  if (cmp !== null) {
    const [, key = '', op, value = ''] = cmp;
    if (!KEY.test(key) || !VALUE.test(value)) {
      return undefined;
    }
    return { key, op: op === '!=' ? 'ne' : 'eq', value };
  }
  if (text.startsWith('!')) {
    const key = text.slice(1).trim();
    return KEY.test(key) ? { key, op: 'notexists' } : undefined;
  }
  return KEY.test(text) ? { key: text, op: 'exists' } : undefined;
}

/**
 * 解析查询串里的 labelSelector（=、==、!=、in、notin、存在、不存在；不支持 Gt、Lt）。
 * 空串得到空数组（全部）；有任何一项不合法时返回 undefined（kube-apiserver 此时回 400）。
 */
export function parseLabelSelector(text: string): SelectorTerm[] | undefined {
  if (text.trim() === '') {
    return [];
  }
  const parts = splitTopLevel(text);
  if (parts === undefined) {
    return undefined;
  }
  const terms: SelectorTerm[] = [];
  for (const part of parts) {
    const term = parseTerm(part);
    if (term === undefined) {
      return undefined;
    }
    terms.push(term);
  }
  return terms;
}

/** 按解析出的各项判断标签是否匹配（各项同时满足）。 */
export function matchesSelectorTerms(labels: Readonly<Record<string, string>> | undefined, terms: readonly SelectorTerm[]): boolean {
  const own = labels ?? {};
  const has = (key: string) => Object.prototype.hasOwnProperty.call(own, key);
  return terms.every((term) => {
    switch (term.op) {
      case 'eq':
        return has(term.key) && own[term.key] === term.value;
      case 'ne':
        return !has(term.key) || own[term.key] !== term.value;
      case 'in':
        return has(term.key) && term.values.includes(own[term.key] ?? '');
      case 'notin':
        return !has(term.key) || !term.values.includes(own[term.key] ?? '');
      case 'exists':
        return has(term.key);
      case 'notexists':
        return !has(term.key);
    }
  });
}
