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

import { useApiClient, useI18n, type KubeObject, type ObjectRef } from '@matrspace/sdk';
import { Button, Callout, Stack, TextArea } from '@matrspace/ui';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';

import { kindKey, objectKey } from '../../api/queries';
import { ErrorView } from '../../components/error-view';
import { isConflict } from '../../components/errors';
import { ManifestParseError, parseSingleObject, toYaml } from '../../resources/manifest';
import { maskSecret } from '../../resources/secret';

export interface YamlTabProps {
  objectRef: ObjectRef;
  object: KubeObject;
  /** 重新读取对象（冲突后“重新加载”）；返回最新的对象。 */
  reload: () => Promise<KubeObject | undefined>;
  /** 显示“编辑”：调用方按访问检查（update）与资源能力决定。 */
  canEdit: boolean;
  /** 敏感数据（Secret）：值默认遮住。 */
  sensitive?: boolean;
}

/**
 * YAML 页签：默认只读查看；“编辑”后可以改，保存时 PUT 完整对象（带 resourceVersion），
 * 冲突（409）时提示重新加载。Secret 的值默认遮住，“显示”之后才能编辑。
 */
export function YamlTab({ objectRef, object, reload, canEdit, sensitive = false }: YamlTabProps) {
  const { t } = useI18n();
  const client = useApiClient();
  const queryClient = useQueryClient();
  const [editing, setEditing] = useState(false);
  const [text, setText] = useState('');
  const [revealed, setRevealed] = useState(!sensitive);

  const shown = revealed ? object : maskSecret(object);
  const mutation = useMutation({
    mutationFn: (value: string) => {
      const parsed = parseSingleObject(value);
      if (!parsed.ok) {
        return Promise.reject(new ManifestParseError(parsed.error));
      }
      return client.resources.update(objectRef, parsed.value);
    },
    onSuccess: async (updated) => {
      queryClient.setQueryData(objectKey(objectRef), updated);
      setEditing(false);
      await queryClient.invalidateQueries({ queryKey: kindKey(objectRef) });
    },
  });

  const parseError = mutation.error instanceof ManifestParseError ? mutation.error.detail : undefined;

  if (!editing) {
    return (
      <Stack gap={3}>
        <div className="flex flex-wrap items-center gap-2">
          {canEdit && (
            <Button
              disabled={!revealed}
              onClick={() => {
                setText(toYaml(object));
                mutation.reset();
                setEditing(true);
              }}
            >
              {t('shell.yaml.edit')}
            </Button>
          )}
          {sensitive && (
            <Button
              variant="ghost"
              onClick={() => {
                setRevealed(!revealed);
              }}
            >
              {revealed ? t('shell.secret.hideAll') : t('shell.secret.showAll')}
            </Button>
          )}
          {sensitive && !revealed && <span className="text-sm text-fg-muted">{t('shell.secret.editHint')}</span>}
        </div>
        <pre
          aria-label={t('shell.detail.yaml')}
          className="max-h-[70vh] overflow-auto rounded-md border border-border bg-surface p-3 font-mono text-sm leading-5"
        >
          {toYaml(shown)}
        </pre>
      </Stack>
    );
  }

  return (
    <Stack gap={3}>
      <div className="flex flex-wrap items-center gap-2">
        <Button
          variant="primary"
          disabled={mutation.isPending}
          onClick={() => {
            mutation.mutate(text);
          }}
        >
          {mutation.isPending ? t('shell.action.working') : t('shell.action.save')}
        </Button>
        <Button
          onClick={() => {
            setEditing(false);
            mutation.reset();
          }}
        >
          {t('shell.action.cancel')}
        </Button>
        <span className="text-sm text-fg-muted">{t('shell.yaml.editHint')}</span>
      </div>
      {parseError !== undefined && <Callout tone="danger" title={t(parseError.key, parseError.params)} />}
      {mutation.error !== null && isConflict(mutation.error) && (
        <Callout
          tone="warning"
          title={t('shell.yaml.conflict')}
          actions={
            <Button
              size="sm"
              onClick={() => {
                void reload().then((fresh) => {
                  if (fresh !== undefined) {
                    setText(toYaml(fresh));
                    mutation.reset();
                  }
                });
              }}
            >
              {t('shell.yaml.reload')}
            </Button>
          }
        >
          {t('shell.yaml.conflictHint')}
        </Callout>
      )}
      {mutation.error !== null && parseError === undefined && !isConflict(mutation.error) && (
        <ErrorView error={mutation.error} cluster={objectRef.cluster !== undefined} />
      )}
      <TextArea label={t('shell.detail.yaml')} labelHidden value={text} rows={28} onChange={setText} />
    </Stack>
  );
}
