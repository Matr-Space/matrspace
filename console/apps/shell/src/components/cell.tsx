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
import { Badge } from '@matrspace/ui';

import type { Cell } from '../resources/columns';
import { RelativeTime } from './time';

/** 渲染列定义算出的单元格值。 */
export function CellView({ cell }: { cell: Cell }) {
  const { t } = useI18n();
  if (cell === undefined || cell === '') {
    return <span className="text-fg-muted">—</span>;
  }
  if (typeof cell === 'string' || typeof cell === 'number') {
    return <>{cell}</>;
  }
  if ('time' in cell) {
    return <RelativeTime iso={cell.time} />;
  }
  if ('i18n' in cell) {
    return <span className="text-fg-muted">{t(cell.i18n)}</span>;
  }
  return (
    <Badge tone={cell.tone} title={cell.title}>
      {cell.text}
    </Badge>
  );
}
