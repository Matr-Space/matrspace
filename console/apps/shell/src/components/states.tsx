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
import type { ReactNode } from 'react';

/** 加载中。 */
export function Loading() {
  const { t } = useI18n();
  return (
    <p role="status" className="py-4 text-md text-fg-muted">
      {t('shell.state.loading')}
    </p>
  );
}

/** 空列表：说明加可选的操作。 */
export function Empty({ children, action }: { children: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-3 rounded-lg border border-dashed border-border bg-surface px-4 py-10 text-center">
      <p className="text-md text-fg-muted">{children}</p>
      {action}
    </div>
  );
}
