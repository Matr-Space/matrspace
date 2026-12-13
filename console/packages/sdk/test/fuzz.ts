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
 * 解析不受信任的 JSON（成员集群的 Table、API 发现）的模糊测试用的生成器：确定性的伪随机数，失败时按种子复现。
 * 两种输入：从词表里拼出的任意 JSON 值；把合法文档的任意位置换成任意值、删掉或加上键与元素的变体
 * （后者走得进解析的深处，前者多半在第一层就被拒绝）。生成的值都经 JSON 往返，与 response.json() 的结果同形
 * （例如键 __proto__ 是普通的自有属性）。
 */

/** 确定性的伪随机数（mulberry32）。 */
export function rng(seed: number): () => number {
  let a = seed;
  return () => {
    a |= 0;
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

type Json = Record<string, unknown>;

function isRecord(value: unknown): value is Json {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

/** 像 JSON.parse 那样设自有属性（直接赋值 __proto__ 会改原型）。 */
function define(object: Json, key: string, value: unknown): void {
  Object.defineProperty(object, key, { value, enumerable: true, writable: true, configurable: true });
}

const NUMBERS = [0, 1, -1, 2, 0.5, 1e21, -2147483649, Number.MAX_SAFE_INTEGER];

export interface Fuzzer {
  random: () => number;
  /** 任意 JSON 值；depth 是嵌套的最大层数。 */
  value: (depth?: number) => unknown;
  /** 合法文档的随机变体。 */
  mutate: (document: unknown) => unknown;
}

/**
 * strings、keys 是词表：放解析器认识的 kind、字段名与典型的值，让随机值有机会命中各个分支。
 */
export function fuzzer(seed: number, strings: readonly string[], keys: readonly string[]): Fuzzer {
  const random = rng(seed);
  const pick = <T>(list: readonly T[]): T => list[Math.floor(random() * list.length)] as T;

  const value = (depth = 3): unknown => {
    const r = random();
    if (r < 0.1) {
      return null;
    }
    if (r < 0.2) {
      return random() < 0.5;
    }
    if (r < 0.35) {
      return pick(NUMBERS);
    }
    if (r < 0.6 || depth <= 0) {
      return pick(strings);
    }
    if (r < 0.8) {
      return Array.from({ length: Math.floor(random() * 4) }, () => value(depth - 1));
    }
    const object: Json = {};
    for (let i = Math.floor(random() * 5); i > 0; i -= 1) {
      define(object, pick(keys), value(depth - 1));
    }
    return object;
  };

  const mutateNode = (node: unknown): unknown => {
    if (random() < 0.08) {
      return value(2);
    }
    if (Array.isArray(node)) {
      const items = node.map(mutateNode);
      if (items.length > 0 && random() < 0.1) {
        items.splice(Math.floor(random() * items.length), 1);
      }
      if (random() < 0.1) {
        items.splice(Math.floor(random() * (items.length + 1)), 0, value(2));
      }
      return items;
    }
    if (isRecord(node)) {
      const object: Json = {};
      for (const [key, child] of Object.entries(node)) {
        if (random() >= 0.06) {
          define(object, key, mutateNode(child));
        }
      }
      if (random() < 0.1) {
        define(object, pick(keys), value(2));
      }
      return object;
    }
    return node;
  };

  // 生成的值从不是 undefined（顶层与各层都是 JSON 值），JSON.stringify 总有结果。
  const roundTrip = (v: unknown): unknown => JSON.parse(JSON.stringify(v)) as unknown;

  return {
    random,
    value: (depth) => roundTrip(value(depth)),
    mutate: (document) => roundTrip(mutateNode(document)),
  };
}
