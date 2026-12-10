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

import { useI18n } from '@matrspace/sdk';

import { formatAbsoluteTime, formatRelativeTime } from '../lib/time';
import { useNow } from './now';

/** 相对时间（“5 分钟前”），悬停显示完整时间；时间缺失显示“—”。 */
export function RelativeTime({ iso }: { iso: string | undefined }) {
  const { locale } = useI18n();
  const now = useNow();
  const text = formatRelativeTime(iso, now, locale);
  if (text === undefined || iso === undefined) {
    return <span className="text-fg-muted">—</span>;
  }
  return (
    <time dateTime={iso} title={formatAbsoluteTime(iso, locale)} className="whitespace-nowrap">
      {text}
    </time>
  );
}
