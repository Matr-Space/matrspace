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
import { Button, Callout } from '@matrspace/ui';

import { describeError } from './errors';

export interface ErrorViewProps {
  error: unknown;
  /** 覆盖默认标题。 */
  title?: string;
  /**
   * 请求经成员集群路径（/clusters/...）时为真：403 附上 hub 只读的说明（契约“hub 集群在成员路径上的权限”）。
   */
  cluster?: boolean;
  onRetry?: () => void;
}

/** 统一的错误展示：按错误种类给出标题与说明，附上服务端的原文，可以重试的给出“重试”。 */
export function ErrorView({ error, title, cluster = false, onRetry }: ErrorViewProps) {
  const { t } = useI18n();
  const described = describeError(error);
  const tone = described.kind === 'forbidden' || described.kind === 'notFound' ? 'warning' : 'danger';
  // 401、403、404 重试也不会变，不给“重试”。
  const retryable =
    onRetry !== undefined && described.kind !== 'unauthorized' && described.kind !== 'forbidden' && described.kind !== 'notFound';
  return (
    <Callout
      tone={tone}
      title={title ?? t(`shell.error.${described.kind}`)}
      actions={
        retryable ? (
          <Button size="sm" onClick={onRetry}>
            {t('shell.action.retry')}
          </Button>
        ) : undefined
      }
    >
      {described.kind === 'forbidden' && cluster && <p>{t('shell.error.forbiddenHubHint')}</p>}
      {described.kind === 'unavailable' && described.retryAfter !== undefined && (
        <p>{t('shell.error.retryAfter', { seconds: described.retryAfter })}</p>
      )}
      {described.kind === 'network' && <p>{t('shell.error.networkHint')}</p>}
      {described.message !== '' && <p className="font-mono text-sm break-all">{described.message}</p>}
    </Callout>
  );
}
