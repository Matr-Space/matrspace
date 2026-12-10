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
 * 日志页签的行缓冲：follow 时不断追加，只保留最近的若干行，避免长时间跟随把页面撑爆。
 */

/** 日志页签至多保留的行数。 */
export const MAX_LOG_LINES = 5000;

/** 把新的一批行接到末尾，超过上限时丢掉最早的行。返回新数组与累计丢掉的行数。 */
export function appendLines(
  previous: { lines: readonly string[]; dropped: number },
  batch: readonly string[],
  max: number = MAX_LOG_LINES,
): { lines: string[]; dropped: number } {
  const merged = [...previous.lines, ...batch];
  const overflow = Math.max(0, merged.length - max);
  return { lines: overflow === 0 ? merged : merged.slice(overflow), dropped: previous.dropped + overflow };
}

/** 解析 tailLines 输入：正整数才有效，其余返回 undefined（读全部日志）。 */
export function parseTailLines(value: string): number | undefined {
  const trimmed = value.trim();
  if (!/^\d+$/.test(trimmed)) {
    return undefined;
  }
  const n = Number(trimmed);
  return n > 0 ? n : undefined;
}
