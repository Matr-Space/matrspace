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

import type { Locale } from '@matrspace/sdk';

/*
 * 时间的显示：列表与详情里的“多久以前”（相对时间）与 Job 的耗时。
 * 相对时间用 Intl.RelativeTimeFormat，中英文由运行时的 ICU 数据给出，不进消息表。
 */

const units: readonly [Intl.RelativeTimeFormatUnit, number][] = [
  ['year', 365 * 24 * 3600],
  ['month', 30 * 24 * 3600],
  ['day', 24 * 3600],
  ['hour', 3600],
  ['minute', 60],
  ['second', 1],
];

/** 把时间差（秒，过去为正）换成最大的整单位：例如 150 秒是 2 分钟。不足 5 秒（含时钟偏差造成的负数）算作“现在”。 */
export function relativeParts(secondsAgo: number): { value: number; unit: Intl.RelativeTimeFormatUnit } {
  if (secondsAgo < 5) {
    return { value: 0, unit: 'second' };
  }
  for (const [unit, size] of units) {
    if (secondsAgo >= size) {
      return { value: Math.floor(secondsAgo / size), unit };
    }
  }
  return { value: 0, unit: 'second' };
}

const formatters = new Map<Locale, Intl.RelativeTimeFormat>();

function formatter(locale: Locale): Intl.RelativeTimeFormat {
  let f = formatters.get(locale);
  if (f === undefined) {
    f = new Intl.RelativeTimeFormat(locale, { numeric: 'auto' });
    formatters.set(locale, f);
  }
  return f;
}

/** “5 分钟前”“3 hours ago”。时间缺失或无法解析时返回 undefined。 */
export function formatRelativeTime(iso: string | undefined, now: number, locale: Locale): string | undefined {
  if (iso === undefined || iso === '') {
    return undefined;
  }
  const time = Date.parse(iso);
  if (Number.isNaN(time)) {
    return undefined;
  }
  const { value, unit } = relativeParts(Math.floor((now - time) / 1000));
  return formatter(locale).format(-value, unit);
}

/** 完整的本地时间，用作相对时间的悬停提示。 */
export function formatAbsoluteTime(iso: string | undefined, locale: Locale): string | undefined {
  if (iso === undefined || iso === '') {
    return undefined;
  }
  const time = Date.parse(iso);
  return Number.isNaN(time) ? undefined : new Date(time).toLocaleString(locale);
}

/** 耗时，与 kubectl 的写法一致：45s、3m12s、2h5m、3d4h。负数按 0 处理。 */
export function formatDuration(totalSeconds: number): string {
  const s = Math.max(0, Math.floor(totalSeconds));
  if (s < 60) {
    return `${s}s`;
  }
  if (s < 3600) {
    const rest = s % 60;
    return rest === 0 ? `${Math.floor(s / 60)}m` : `${Math.floor(s / 60)}m${rest}s`;
  }
  if (s < 24 * 3600) {
    const rest = Math.floor((s % 3600) / 60);
    return rest === 0 ? `${Math.floor(s / 3600)}h` : `${Math.floor(s / 3600)}h${rest}m`;
  }
  const rest = Math.floor((s % (24 * 3600)) / 3600);
  return rest === 0 ? `${Math.floor(s / 86400)}d` : `${Math.floor(s / 86400)}d${rest}h`;
}
