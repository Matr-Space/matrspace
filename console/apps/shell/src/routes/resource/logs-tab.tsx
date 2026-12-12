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

import { useApiClient, useI18n, type Pod } from '@matrspace/sdk';
import { Badge, Button, Checkbox, Select, Stack, TextField } from '@matrspace/ui';
import { useEffect, useRef, useState } from 'react';

import { ErrorView } from '../../components/error-view';
import { appendLines, MAX_LOG_LINES, parseTailLines } from '../../resources/logs';

interface StreamProps {
  cluster: string;
  namespace: string;
  pod: string;
  container: string;
  tailLines: number | undefined;
  follow: boolean;
}

type StreamState = 'loading' | 'streaming' | 'done' | 'error';

/**
 * 读一次日志并显示。参数一变就由父组件换 key 重新挂载：旧的请求在卸载时中止，新的从空白开始。
 * follow 时用 fetch 的 ReadableStream 逐行追加，离开页面时中止。
 */
function LogStream({ cluster, namespace, pod, container, tailLines, follow }: StreamProps) {
  const { t } = useI18n();
  const client = useApiClient();
  const [buffer, setBuffer] = useState<{ lines: string[]; dropped: number }>({ lines: [], dropped: 0 });
  const [state, setState] = useState<StreamState>('loading');
  const [error, setError] = useState<unknown>(null);
  const preRef = useRef<HTMLPreElement>(null);
  const stickRef = useRef(true);

  useEffect(() => {
    const controller = new AbortController();
    client.pods
      .log({ cluster, namespace, name: pod, container, tailLines, follow, signal: controller.signal }, (batch) => {
        setBuffer((previous) => appendLines(previous, batch));
        if (follow) {
          setState('streaming');
        }
      })
      .then(() => {
        if (!controller.signal.aborted) {
          setState('done');
        }
      })
      .catch((e: unknown) => {
        if (!controller.signal.aborted) {
          setError(e);
          setState('error');
        }
      });
    return () => {
      controller.abort();
    };
  }, [client, cluster, namespace, pod, container, tailLines, follow]);

  // 跟随时滚到底部；用户往上翻看时不打扰。
  useEffect(() => {
    const pre = preRef.current;
    if (pre !== null && stickRef.current) {
      pre.scrollTop = pre.scrollHeight;
    }
  }, [buffer]);

  return (
    <Stack gap={2}>
      <div className="flex items-center gap-2 text-sm text-fg-muted" aria-live="polite">
        {state === 'loading' && <span>{t('shell.state.loading')}</span>}
        {state === 'streaming' && <Badge tone="success">{t('shell.logs.following')}</Badge>}
        {state === 'done' && <span>{t('shell.logs.ended', { count: buffer.lines.length })}</span>}
        {buffer.dropped > 0 && <span>{t('shell.logs.truncated', { max: MAX_LOG_LINES })}</span>}
      </div>
      {error !== null && <ErrorView error={error} cluster />}
      <pre
        ref={preRef}
        aria-label={t('shell.logs.output')}
        onScroll={(event) => {
          const el = event.currentTarget;
          stickRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
        }}
        className="h-[60vh] overflow-auto rounded-md border border-border bg-surface p-3 font-mono text-sm leading-5 whitespace-pre"
      >
        {buffer.lines.length === 0 && state !== 'loading' && state !== 'error' ? t('shell.logs.empty') : buffer.lines.join('\n')}
      </pre>
    </Stack>
  );
}

/**
 * 日志页签：选容器、tailLines、follow。initialContainer 来自查询参数（容器组页签的“日志”链接），
 * 不是这个 Pod 的容器时忽略。
 */
export function LogsTab({ cluster, pod, initialContainer }: { cluster: string; pod: Pod; initialContainer?: string }) {
  const { t } = useI18n();
  const containers = [
    ...(pod.spec?.containers ?? []).map((c) => c.name),
    ...(pod.spec?.initContainers ?? []).map((c) => c.name),
  ];
  const [container, setContainer] = useState(
    initialContainer !== undefined && containers.includes(initialContainer) ? initialContainer : (containers[0] ?? ''),
  );
  const [tailInput, setTailInput] = useState('500');
  const [follow, setFollow] = useState(false);
  const [generation, setGeneration] = useState(0);
  const tailLines = parseTailLines(tailInput);

  return (
    <Stack gap={3}>
      <div className="flex flex-wrap items-end gap-3">
        <div className="w-56">
          <Select
            label={t('shell.logs.container')}
            value={container}
            options={containers.map((name) => ({ value: name, label: name }))}
            onChange={setContainer}
          />
        </div>
        <div className="w-32">
          <TextField
            label={t('shell.logs.tailLines')}
            type="number"
            min={1}
            value={tailInput}
            hint={tailLines === undefined ? t('shell.logs.tailAll') : undefined}
            onChange={setTailInput}
          />
        </div>
        <div className="pb-1.5">
          <Checkbox label={t('shell.logs.follow')} checked={follow} onChange={setFollow} />
        </div>
        <div>
          <Button
            onClick={() => {
              setGeneration(generation + 1);
            }}
          >
            {t('shell.logs.reload')}
          </Button>
        </div>
      </div>
      {container === '' ? (
        <p className="text-md text-fg-muted">{t('shell.logs.noContainer')}</p>
      ) : (
        <LogStream
          key={`${container}|${String(tailLines)}|${String(follow)}|${generation}`}
          cluster={cluster}
          namespace={pod.metadata.namespace ?? ''}
          pod={pod.metadata.name}
          container={container}
          tailLines={tailLines}
          follow={follow}
        />
      )}
    </Stack>
  );
}
