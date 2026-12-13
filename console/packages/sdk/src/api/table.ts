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

import type { ListMeta, ObjectMeta } from './types';

/*
 * Table 形式的列表（通用资源浏览器，长连接规格 W13；总体设计 4.8 路径 (a)）：列表请求带
 * Accept: application/json;as=Table;v=v1;g=meta.k8s.io，kube-apiserver 按资源自己的打印列（内置资源的
 * printers、CRD 的 additionalPrinterColumns）返回 meta.k8s.io/v1 Table，任意资源第一天就有列表。
 * 服务端不支持 Table 时按 Accept 里的 application/json;q=0.9 回落到普通列表，这里转成只有名字与创建时间的表。
 *
 * 响应来自成员集群，按不受信任的输入解析：整体形状不对时抛 TableFormatError；列定义与行的元数据只取有类型的
 * 字段（列定义的个数与输入相同，单元格按下标对应）；单元格原样保留（由界面转成文字，不当作 HTML）。
 */

export const TABLE_ACCEPT = 'application/json;as=Table;v=v1;g=meta.k8s.io,application/json;q=0.9';

/** meta.k8s.io/v1 TableColumnDefinition。 */
export interface ResourceTableColumn {
  name: string;
  /** OpenAPI 的类型：string、integer、number、boolean、date 等。 */
  type: string;
  /** 例如 name（名字列）、date-time。 */
  format: string;
  description: string;
  /** 0 是默认显示的列，越大越次要（kubectl get -o wide 才显示）。 */
  priority: number;
}

/** meta.k8s.io/v1 TableRow；object 默认是 PartialObjectMetadata。 */
export interface ResourceTableRow {
  cells: unknown[];
  object?: { kind?: string; apiVersion?: string; metadata: ObjectMeta };
}

/** meta.k8s.io/v1 Table。 */
export interface ResourceTable {
  kind: 'Table';
  apiVersion: string;
  metadata: ListMeta;
  columnDefinitions: ResourceTableColumn[];
  rows: ResourceTableRow[];
}

/** 分页与筛选。limit 默认 100。 */
export interface TableOptions {
  limit?: number;
  continue?: string;
  labelSelector?: string;
}

export class TableFormatError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'TableFormatError';
  }
}

type Json = Record<string, unknown>;

function isRecord(value: unknown): value is Json {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function str(value: unknown): string {
  return typeof value === 'string' ? value : '';
}

function listMeta(value: unknown): ListMeta {
  if (!isRecord(value)) {
    return {};
  }
  return {
    resourceVersion: typeof value.resourceVersion === 'string' ? value.resourceVersion : undefined,
    continue: typeof value.continue === 'string' && value.continue !== '' ? value.continue : undefined,
    remainingItemCount: typeof value.remainingItemCount === 'number' ? value.remainingItemCount : undefined,
  };
}

/** 值都是字符串的对象（标签、注解）拷一份；不是时为 undefined。 */
function stringMap(value: unknown): Record<string, string> | undefined {
  if (!isRecord(value)) {
    return undefined;
  }
  const entries = Object.entries(value);
  return entries.every(([, v]) => typeof v === 'string') ? (Object.fromEntries(entries) as Record<string, string>) : undefined;
}

/**
 * 行里的对象元数据：只拷有类型的字段，name 必须是字符串，其余类型不对的丢掉。元数据会直接进界面（名字链接、
 * 命名空间链接、行键）；成员集群上的聚合 API 返回 namespace: {} 这类值时，原样透传会让 React 渲染对象而整页报错。
 */
function objectMeta(value: unknown): ObjectMeta | undefined {
  if (!isRecord(value) || typeof value.name !== 'string') {
    return undefined;
  }
  const meta: ObjectMeta = { name: value.name };
  for (const key of ['namespace', 'uid', 'resourceVersion', 'creationTimestamp'] as const) {
    const field = value[key];
    if (typeof field === 'string') {
      meta[key] = field;
    }
  }
  const labels = stringMap(value.labels);
  if (labels !== undefined) {
    meta.labels = labels;
  }
  const annotations = stringMap(value.annotations);
  if (annotations !== undefined) {
    meta.annotations = annotations;
  }
  return meta;
}

/** 形状不对的列定义换成占位（不显示的空列），不能丢掉：单元格按下标对应列，丢一列后面的就全错位了。 */
const PLACEHOLDER_COLUMN: ResourceTableColumn = { name: '', type: '', format: '', description: '', priority: 1 };

function columnDefinition(value: unknown): ResourceTableColumn {
  if (!isRecord(value)) {
    return { ...PLACEHOLDER_COLUMN };
  }
  return {
    name: str(value.name),
    type: str(value.type),
    format: str(value.format),
    description: str(value.description),
    priority: typeof value.priority === 'number' ? value.priority : 0,
  };
}

/** 普通列表回落成的表：名字与创建时间（与 kube-apiserver 的默认表格转换一致）。 */
function fromList(document: Json, items: unknown[]): ResourceTable {
  const rows: ResourceTableRow[] = [];
  for (const item of items) {
    const metadata = isRecord(item) ? objectMeta(item.metadata) : undefined;
    if (metadata !== undefined) {
      rows.push({ cells: [metadata.name, metadata.creationTimestamp ?? ''], object: { metadata } });
    }
  }
  return {
    kind: 'Table',
    apiVersion: 'meta.k8s.io/v1',
    metadata: listMeta(document.metadata),
    columnDefinitions: [
      { name: 'Name', type: 'string', format: 'name', description: '', priority: 0 },
      { name: 'Created At', type: 'date', format: '', description: '', priority: 0 },
    ],
    rows,
  };
}

/** 把列表响应解析成 Table：Table 原样（校验形状），普通列表转成两列的表。 */
export function toResourceTable(document: unknown): ResourceTable {
  if (!isRecord(document)) {
    throw new TableFormatError('response is not an object');
  }
  if (document.kind !== 'Table') {
    if (Array.isArray(document.items)) {
      return fromList(document, document.items);
    }
    throw new TableFormatError(`unexpected kind ${JSON.stringify(document.kind)}`);
  }
  if (!Array.isArray(document.columnDefinitions) || !(Array.isArray(document.rows) || document.rows === null || document.rows === undefined)) {
    throw new TableFormatError('Table needs columnDefinitions and rows');
  }
  const columnDefinitions = document.columnDefinitions.map(columnDefinition);
  const rows: ResourceTableRow[] = [];
  for (const row of Array.isArray(document.rows) ? document.rows : []) {
    if (!isRecord(row) || !Array.isArray(row.cells)) {
      throw new TableFormatError('each Table row needs cells');
    }
    const metadata = isRecord(row.object) ? objectMeta(row.object.metadata) : undefined;
    rows.push({
      cells: row.cells,
      object:
        metadata === undefined
          ? undefined
          : {
              kind: isRecord(row.object) ? str(row.object.kind) : undefined,
              apiVersion: isRecord(row.object) ? str(row.object.apiVersion) : undefined,
              metadata,
            },
    });
  }
  return { kind: 'Table', apiVersion: str(document.apiVersion), metadata: listMeta(document.metadata), columnDefinitions, rows };
}
