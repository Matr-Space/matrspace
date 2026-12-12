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

import { useApiClient, useI18n, type KubeObject } from '@matrspace/sdk';
import { Badge, Button, Callout, Dialog, Select, Stack, TextArea } from '@matrspace/ui';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';

import { clusterKey, discoveryQuery } from '../../api/queries';
import { isEnvironmentNamespace } from '../../api/tenant';
import { ErrorView } from '../../components/error-view';
import {
  isUnknownKind,
  manifestTemplates,
  ManifestParseError,
  planManifests,
  templateNames,
  type TargetContext,
  type TemplateName,
} from '../../resources/manifest';
import { namespaceOptions } from './namespaces';

/** 一个对象的创建结果。 */
interface CreateResult {
  display: string;
  error?: unknown;
}

export interface CreateFromYamlDialogProps {
  onClose: () => void;
  cluster: string;
  /** 默认的模板。 */
  template?: TemplateName;
  /** 初始的 YAML（通用资源浏览器给某类资源的骨架）；给出时不显示模板选择。 */
  initialText?: string;
  /** 对象没写命名空间时用的命名空间（列表页当前的筛选）。 */
  defaultNamespace?: string;
  namespaces: readonly KubeObject[] | undefined;
}

/**
 * “从 YAML 创建”：多文档 YAML（--- 分隔），先解析并把每个对象映射到集合路径，全部通过才逐个 POST。
 * 映射表里没有的 kind 读一次这个集群的 API 发现再映射（CRD，长连接规格 W13）。
 * 某个对象失败不影响其后的对象（与 kubectl create -f 一致），结果逐个列出。
 * 对话框只在打开时挂载，关闭即丢弃状态。
 */
export function CreateFromYamlDialog({ onClose, cluster, template, initialText, defaultNamespace, namespaces }: CreateFromYamlDialogProps) {
  const { t } = useI18n();
  const client = useApiClient();
  const queryClient = useQueryClient();
  const firstEnv = namespaces?.find((ns) => isEnvironmentNamespace(ns.metadata.labels))?.metadata.name;
  const [templateName, setTemplateName] = useState<TemplateName>(template ?? 'Deployment');
  const [text, setText] = useState<string>(initialText ?? manifestTemplates[templateName]);
  const [namespace, setNamespace] = useState(defaultNamespace ?? firstEnv ?? '');
  const [results, setResults] = useState<CreateResult[] | null>(null);

  const mutation = useMutation({
    mutationFn: async () => {
      const context: TargetContext = { cluster, defaultNamespace: namespace === '' ? undefined : namespace };
      let plan = planManifests(text, context);
      if (!plan.ok && isUnknownKind(plan.error)) {
        // 读不到发现时保留“不支持的类型”这个错误。
        const discovered = await queryClient.query(discoveryQuery(client, cluster)).catch(() => undefined);
        if (discovered !== undefined) {
          plan = planManifests(text, { ...context, discovered });
        }
      }
      if (!plan.ok) {
        throw new ManifestParseError(plan.error);
      }
      const done: CreateResult[] = [];
      for (const { object, target } of plan.value) {
        try {
          await client.resources.create(target.ref, object);
          done.push({ display: target.display });
        } catch (error) {
          done.push({ display: target.display, error });
        }
        setResults([...done]);
      }
      return done;
    },
    onMutate: () => {
      setResults(null);
    },
    onSettled: async () => {
      // 创建可能涉及多种资源，整个集群的资源缓存一起失效。
      await queryClient.invalidateQueries({ queryKey: clusterKey(cluster) });
    },
  });

  const allDone = results !== null && results.length > 0 && results.every((r) => r.error === undefined) && !mutation.isPending;
  const parseError = mutation.error instanceof ManifestParseError ? mutation.error.detail : undefined;

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) {
          onClose();
        }
      }}
      size="lg"
      title={t('shell.create.title')}
      description={t('shell.create.description')}
      footer={
        allDone ? (
          <Button variant="primary" onClick={onClose}>
            {t('shell.action.done')}
          </Button>
        ) : (
          <>
            <Button onClick={onClose}>{t('shell.action.cancel')}</Button>
            <Button
              variant="primary"
              disabled={mutation.isPending}
              onClick={() => {
                mutation.mutate();
              }}
            >
              {mutation.isPending ? t('shell.action.working') : t('shell.action.create')}
            </Button>
          </>
        )
      }
    >
      <Stack gap={3}>
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          {initialText === undefined && (
            <Select
              label={t('shell.create.template')}
              value={templateName}
              options={templateNames.map((name) => ({ value: name, label: name }))}
              onChange={(value) => {
                const next = value as TemplateName;
                setTemplateName(next);
                setText(manifestTemplates[next]);
              }}
            />
          )}
          <Select
            label={t('shell.create.namespace')}
            hint={t('shell.create.namespaceHint')}
            value={namespace}
            options={namespaceOptions(t, namespaces, namespace, t('shell.create.namespaceFromYaml'))}
            onChange={setNamespace}
          />
        </div>
        <TextArea
          label={t('shell.create.yaml')}
          value={text}
          rows={18}
          onChange={setText}
          hint={t('shell.create.yamlHint')}
        />
        {parseError !== undefined && <Callout tone="danger" title={t(parseError.key, parseError.params)} />}
        {mutation.error !== null && parseError === undefined && <ErrorView error={mutation.error} cluster />}
        {results !== null && results.length > 0 && (
          <ul className="flex flex-col gap-2" aria-label={t('shell.create.results')}>
            {results.map((result, index) => (
              // 同一份清单里可能有同名对象（第二个会失败），用下标作键。
              <li key={index} className="flex flex-col gap-1">
                <span className="flex items-center gap-2">
                  <Badge tone={result.error === undefined ? 'success' : 'danger'}>
                    {result.error === undefined ? t('shell.create.created') : t('shell.create.failed')}
                  </Badge>
                  <span className="font-mono text-sm">{result.display}</span>
                </span>
                {result.error !== undefined && <ErrorView error={result.error} cluster />}
              </li>
            ))}
          </ul>
        )}
      </Stack>
    </Dialog>
  );
}
