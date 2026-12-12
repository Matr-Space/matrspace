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
 * 模拟网关的三种 PATCH（长连接规格 W11）：
 * - application/merge-patch+json：RFC 7386；
 * - application/json-patch+json：RFC 6902（add、remove、replace、move、copy、test），路径为 RFC 6901 的 JSON Pointer；
 * - application/strategic-merge-patch+json：只做近似——按 merge patch 合并，遇到带 "$patch": "replace" 的对象
 *   整体替换（StatefulSet、DaemonSet 回滚用的正是这种补丁）。真正的策略合并补丁按字段的 patchMergeKey 合并列表
 *   （例如 containers 按 name），模拟网关不做，列表一律整体替换。
 * 补丁出错时抛 PatchError，由模拟网关转成 422（与 kube-apiserver 一致）。
 */

export class PatchError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'PatchError';
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

/** RFC 7386 的 JSON merge patch。 */
export function mergePatch(target: unknown, patch: unknown): unknown {
  if (!isRecord(patch)) {
    return structuredClone(patch);
  }
  const result: Record<string, unknown> = isRecord(target) ? { ...target } : {};
  for (const [key, value] of Object.entries(patch)) {
    if (value === null) {
      // eslint-disable-next-line @typescript-eslint/no-dynamic-delete -- merge patch 的 null 表示删除该键
      delete result[key];
    } else {
      result[key] = mergePatch(result[key], value);
    }
  }
  return result;
}

/** 策略合并补丁的近似：merge patch，带 "$patch": "replace" 的对象整体替换（去掉这个指令本身）。 */
export function strategicMergePatch(target: unknown, patch: unknown): unknown {
  if (!isRecord(patch)) {
    return structuredClone(patch);
  }
  if (patch.$patch === 'replace') {
    const { $patch: _directive, ...rest } = patch;
    return structuredClone(rest);
  }
  if (patch.$patch !== undefined) {
    throw new PatchError(`unsupported $patch directive ${JSON.stringify(patch.$patch)} in mock gateway`);
  }
  const result: Record<string, unknown> = isRecord(target) ? { ...target } : {};
  for (const [key, value] of Object.entries(patch)) {
    if (value === null) {
      // eslint-disable-next-line @typescript-eslint/no-dynamic-delete -- 与 merge patch 一样，null 表示删除该键
      delete result[key];
    } else {
      result[key] = strategicMergePatch(result[key], value);
    }
  }
  return result;
}

/** RFC 6901：把 JSON Pointer 拆成各段（~1 → /，~0 → ~）。 */
export function parsePointer(pointer: string): string[] {
  if (pointer === '') {
    return [];
  }
  if (!pointer.startsWith('/')) {
    throw new PatchError(`invalid JSON pointer ${JSON.stringify(pointer)}`);
  }
  return pointer
    .slice(1)
    .split('/')
    .map((segment) => segment.replaceAll('~1', '/').replaceAll('~0', '~'));
}

function arrayIndex(segment: string, length: number, allowEnd: boolean): number {
  if (allowEnd && segment === '-') {
    return length;
  }
  if (!/^(0|[1-9][0-9]*)$/.test(segment)) {
    throw new PatchError(`invalid array index ${JSON.stringify(segment)}`);
  }
  const index = Number(segment);
  if (index > length || (!allowEnd && index === length)) {
    throw new PatchError(`array index ${index} out of bounds`);
  }
  return index;
}

/** 取父容器与最后一段；路径不存在时抛错。 */
function locate(document: unknown, segments: readonly string[]): { parent: unknown; last: string } {
  if (segments.length === 0) {
    throw new PatchError('the root document cannot be the target of this operation');
  }
  let node = document;
  for (const segment of segments.slice(0, -1)) {
    if (Array.isArray(node)) {
      node = node[arrayIndex(segment, node.length, false)];
    } else if (isRecord(node) && Object.prototype.hasOwnProperty.call(node, segment)) {
      node = node[segment];
    } else {
      throw new PatchError(`path /${segments.join('/')} does not exist`);
    }
  }
  return { parent: node, last: segments.at(-1) ?? '' };
}

function getAt(document: unknown, segments: readonly string[]): unknown {
  let node = document;
  for (const segment of segments) {
    if (Array.isArray(node)) {
      node = node[arrayIndex(segment, node.length, false)];
    } else if (isRecord(node) && Object.prototype.hasOwnProperty.call(node, segment)) {
      node = node[segment];
    } else {
      throw new PatchError(`path /${segments.join('/')} does not exist`);
    }
  }
  return node;
}

function addAt(document: unknown, segments: readonly string[], value: unknown): unknown {
  if (segments.length === 0) {
    return structuredClone(value);
  }
  const { parent, last } = locate(document, segments);
  if (Array.isArray(parent)) {
    parent.splice(arrayIndex(last, parent.length, true), 0, structuredClone(value));
  } else if (isRecord(parent)) {
    parent[last] = structuredClone(value);
  } else {
    throw new PatchError(`path /${segments.join('/')} does not exist`);
  }
  return document;
}

function removeAt(document: unknown, segments: readonly string[]): unknown {
  const { parent, last } = locate(document, segments);
  if (Array.isArray(parent)) {
    parent.splice(arrayIndex(last, parent.length, false), 1);
  } else if (isRecord(parent) && Object.prototype.hasOwnProperty.call(parent, last)) {
    // eslint-disable-next-line @typescript-eslint/no-dynamic-delete -- JSON 补丁的 remove
    delete parent[last];
  } else {
    throw new PatchError(`path /${segments.join('/')} does not exist`);
  }
  return document;
}

function deepEqual(a: unknown, b: unknown): boolean {
  return JSON.stringify(canonical(a)) === JSON.stringify(canonical(b));
}

function canonical(value: unknown): unknown {
  if (Array.isArray(value)) {
    return value.map(canonical);
  }
  if (isRecord(value)) {
    return Object.fromEntries(
      Object.keys(value)
        .sort()
        .map((key) => [key, canonical(value[key])]),
    );
  }
  return value;
}

/** RFC 6902 的 JSON patch；不改动传入的文档。 */
export function applyJsonPatch(document: unknown, patch: unknown): unknown {
  if (!Array.isArray(patch)) {
    throw new PatchError('a JSON patch must be an array of operations');
  }
  let result = structuredClone(document);
  for (const operation of patch) {
    if (!isRecord(operation) || typeof operation.op !== 'string' || typeof operation.path !== 'string') {
      throw new PatchError('each JSON patch operation needs "op" and "path"');
    }
    const path = parsePointer(operation.path);
    const needsValue = operation.op === 'add' || operation.op === 'replace' || operation.op === 'test';
    if (needsValue && !Object.prototype.hasOwnProperty.call(operation, 'value')) {
      throw new PatchError(`operation ${operation.op} needs "value"`);
    }
    switch (operation.op) {
      case 'add':
        result = addAt(result, path, operation.value);
        break;
      case 'remove':
        result = removeAt(result, path);
        break;
      case 'replace':
        getAt(result, path);
        result = path.length === 0 ? structuredClone(operation.value) : addAt(removeAt(result, path), path, operation.value);
        break;
      case 'move':
      case 'copy': {
        if (typeof operation.from !== 'string') {
          throw new PatchError(`operation ${operation.op} needs "from"`);
        }
        const from = parsePointer(operation.from);
        if (operation.op === 'move' && path.length > from.length && from.every((segment, i) => path[i] === segment)) {
          throw new PatchError('cannot move a value into one of its children');
        }
        const value = getAt(result, from);
        if (operation.op === 'move') {
          result = removeAt(result, from);
        }
        result = addAt(result, path, value);
        break;
      }
      case 'test':
        if (!deepEqual(getAt(result, path), operation.value)) {
          throw new PatchError(`test operation for path ${operation.path} failed`);
        }
        break;
      default:
        throw new PatchError(`unknown JSON patch operation ${JSON.stringify(operation.op)}`);
    }
  }
  return result;
}
