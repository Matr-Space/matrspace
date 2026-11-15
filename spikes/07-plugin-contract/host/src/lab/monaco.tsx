// Monaco + monaco-yaml：同源的 worker 文件，带 schema 校验。初始内容含两处违反 schema 的值，记录校验标记。
import { Page, Stack, YamlEditor, type YamlEditorMarker } from '@matrspace/ui';
import { useState } from 'react';

import { gadgetSchema } from '../data';
import { LabResult } from './result';

const initial = `apiVersion: demo.example.io/v1
kind: Gadget
metadata:
  name: demo
spec:
  size: huge
  replicas: 0
`;

export default function MonacoLab() {
  const [markers, setMarkers] = useState<readonly YamlEditorMarker[]>([]);
  const [value, setValue] = useState(initial);
  return (
    <Page title="Monaco + monaco-yaml">
      <Stack gap={4}>
        <YamlEditor value={value} onChange={setValue} schema={gadgetSchema} onMarkers={setMarkers} height={260} aria-label="lab yaml" />
        <LabResult value={{ markers, workers: performance.getEntriesByType('resource').filter((e) => /worker/.test(e.name)).map((e) => new URL(e.name).pathname) }} />
      </Stack>
    </Page>
  );
}
