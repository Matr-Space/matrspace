import * as monaco from 'monaco-editor/editor';
import 'monaco-editor/features/register.all';
import 'monaco-editor/languages/definitions/yaml/register';
import { configureMonacoYaml, type MonacoYaml } from 'monaco-yaml';
import { useEffect, useId, useRef } from 'react';

import type { YamlEditorMarker, YamlEditorProps } from '../components/yaml-editor';

// Worker 一律是同源的独立文件（构建时由 new Worker(new URL(...)) 产出）。不设 getWorker 时 Monaco 会退回到
// blob: URL 的 worker，在 script-src 'self' 下被拦（worker-src 未设时回落到 script-src）。
const env = {
  getWorker(_moduleId: string, label: string): Worker {
    switch (label) {
      case 'yaml':
        return new Worker(new URL('monaco-yaml/yaml.worker', import.meta.url));
      default:
        return new Worker(new URL('monaco-editor/editor/editor.worker', import.meta.url));
    }
  },
};
(globalThis as { MonacoEnvironment?: unknown }).MonacoEnvironment = env;

let yaml: MonacoYaml | undefined;
const schemasByModel = new Map<string, { fileMatch: string[]; schema: object; uri: string }>();

function updateSchemas() {
  yaml ??= configureMonacoYaml(monaco, { enableSchemaRequest: false, schemas: [] });
  void yaml.update({ enableSchemaRequest: false, validate: true, completion: true, hover: true, schemas: [...schemasByModel.values()] });
}

function prefersDark(): boolean {
  const attr = document.documentElement.dataset.theme;
  if (attr === 'dark') return true;
  if (attr === 'light') return false;
  return window.matchMedia('(prefers-color-scheme: dark)').matches;
}

const severityOf = (s: monaco.MarkerSeverity): YamlEditorMarker['severity'] =>
  s === monaco.MarkerSeverity.Error ? 'error' : s === monaco.MarkerSeverity.Warning ? 'warning' : 'info';

export default function YamlEditorImpl({
  value,
  onChange,
  schema,
  height = 320,
  readOnly = false,
  onMarkers,
  'aria-label': ariaLabel,
}: YamlEditorProps) {
  const container = useRef<HTMLDivElement>(null);
  const editorRef = useRef<monaco.editor.IStandaloneCodeEditor | null>(null);
  const id = useId().replace(/[^a-zA-Z0-9]/g, '');
  const onChangeRef = useRef(onChange);
  const onMarkersRef = useRef(onMarkers);
  onChangeRef.current = onChange;
  onMarkersRef.current = onMarkers;

  useEffect(() => {
    const el = container.current;
    if (el === null) return;
    const uri = monaco.Uri.parse(`file:///matr/${id}.yaml`);
    const model = monaco.editor.createModel(value, 'yaml', uri);
    if (schema !== undefined) {
      schemasByModel.set(uri.toString(), { fileMatch: [uri.toString()], schema, uri: `inmemory://schema/${id}` });
    }
    updateSchemas();
    const editor = monaco.editor.create(el, {
      model,
      readOnly,
      automaticLayout: true,
      minimap: { enabled: false },
      scrollBeyondLastLine: false,
      fontSize: 13,
      theme: prefersDark() ? 'vs-dark' : 'vs',
      ariaLabel,
    });
    editorRef.current = editor;
    const sub = model.onDidChangeContent(() => {
      onChangeRef.current?.(model.getValue());
    });
    const markerSub = monaco.editor.onDidChangeMarkers((uris) => {
      if (!uris.some((u) => u.toString() === uri.toString())) return;
      const markers = monaco.editor.getModelMarkers({ resource: uri }).map((m) => ({
        message: m.message,
        line: m.startLineNumber,
        severity: severityOf(m.severity),
      }));
      el.dataset.markerCount = String(markers.length);
      onMarkersRef.current?.(markers);
    });
    el.dataset.ready = 'true';
    return () => {
      sub.dispose();
      markerSub.dispose();
      editor.dispose();
      model.dispose();
      schemasByModel.delete(uri.toString());
      editorRef.current = null;
    };
    // 只在挂载时创建编辑器；value 的后续变化由下面的 effect 同步。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id]);

  useEffect(() => {
    const model = editorRef.current?.getModel();
    if (model !== null && model !== undefined && model.getValue() !== value) {
      model.setValue(value);
    }
  }, [value]);

  return <div ref={container} data-yaml-editor style={{ height }} className="w-full overflow-hidden rounded-md border border-border" />;
}
