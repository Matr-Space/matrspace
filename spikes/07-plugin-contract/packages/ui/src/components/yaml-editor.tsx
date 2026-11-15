// YamlEditor：带 schema 校验的 YAML 编辑器（总体设计 4.8）。底层是 Monaco + monaco-yaml，封装在包内，按需加载。

import { lazy, Suspense } from 'react';

import { Spinner } from './primitives';
import type { JsonSchema } from './schema-form';

export interface YamlEditorMarker {
  message: string;
  line: number;
  severity: 'error' | 'warning' | 'info';
}

export interface YamlEditorProps {
  value: string;
  onChange?: (value: string) => void;
  /** 用来校验与补全的 JSON Schema。 */
  schema?: JsonSchema;
  /** 编辑器高度（像素）。 */
  height?: number;
  readOnly?: boolean;
  /** 校验结果变化时调用。 */
  onMarkers?: (markers: readonly YamlEditorMarker[]) => void;
  'aria-label'?: string;
}

const Impl = lazy(() => import('../lazy/yaml-editor-impl'));

export function YamlEditor(props: YamlEditorProps) {
  return (
    <Suspense fallback={<Spinner label="…" />}>
      <Impl {...props} />
    </Suspense>
  );
}
