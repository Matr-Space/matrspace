// 宿主页面 3：多步创建表单。第一步 SchemaForm（RJSF + 解释执行的校验器），第二步 YAML（Monaco + monaco-yaml），第三步确认。
import { Button, Card, Notice, Page, Stack, Steps, YamlEditor, type YamlEditorMarker } from '@matrspace/ui';
import { SchemaForm } from '@matrspace/ui';
import { useState } from 'react';

import { gadgetSchema } from '../data';

function toYaml(v: Record<string, unknown>): string {
  const m = (v.metadata ?? {}) as Record<string, unknown>;
  const s = (v.spec ?? {}) as Record<string, unknown>;
  const lines = ['apiVersion: demo.example.io/v1', 'kind: Gadget', 'metadata:'];
  for (const [k, x] of Object.entries(m)) lines.push(`  ${k}: ${String(x)}`);
  lines.push('spec:');
  for (const [k, x] of Object.entries(s)) lines.push(`  ${k}: ${String(x)}`);
  return lines.join('\n') + '\n';
}

export function GadgetCreatePage() {
  const [step, setStep] = useState(0);
  const [value, setValue] = useState<Record<string, unknown>>({ metadata: { name: '', namespace: 'default' }, spec: { size: 'small', replicas: 1 } });
  const [yaml, setYaml] = useState('');
  const [markers, setMarkers] = useState<readonly YamlEditorMarker[]>([]);
  return (
    <Page title="创建 Gadget" description="多步创建表单（schema 骨架 → YAML → 确认）">
      <Stack gap={4}>
        <Steps
          current={step}
          steps={[
            { id: 'form', title: '基本信息' },
            { id: 'yaml', title: 'YAML' },
            { id: 'review', title: '确认' },
          ]}
        />
        <Card>
          {step === 0 && (
            <div data-testid="create-step-form">
              <SchemaForm
                schema={gadgetSchema}
                value={value}
                onChange={setValue}
                submitLabel="下一步"
                onSubmit={(v) => {
                  setYaml(toYaml(v));
                  setStep(1);
                }}
              />
            </div>
          )}
          {step === 1 && (
            <Stack gap={3}>
              <YamlEditor value={yaml} onChange={setYaml} schema={gadgetSchema} onMarkers={setMarkers} height={260} aria-label="gadget yaml" />
              <div data-testid="create-yaml-markers">{markers.map((m) => `${m.line}: ${m.message}`).join('\n')}</div>
              <Stack direction="row" gap={2}>
                <Button onClick={() => { setStep(0); }}>上一步</Button>
                <Button variant="primary" onClick={() => { setStep(2); }}>下一步</Button>
              </Stack>
            </Stack>
          )}
          {step === 2 && (
            <Notice tone="success" title="确认">
              提交时以 server-side dry-run 的结果为准（原型不提交）。
            </Notice>
          )}
        </Card>
      </Stack>
    </Page>
  );
}
