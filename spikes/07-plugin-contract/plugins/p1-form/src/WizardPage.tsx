// 参照插件 2：多步创建表单（第一条样式路）。步骤 1 用设计系统的表单控件，步骤 2 用 SchemaForm，步骤 3 确认。
import { Button, Card, Checkbox, Field, Notice, Page, SchemaForm, Select, Stack, Steps, TextInput } from '@matrspace/ui';
import { useState } from 'react';

import { probe } from './probe';
import styles from './styles.module.css';

probe('p1-form');

const advancedSchema = {
  type: 'object',
  properties: {
    image: { type: 'string', title: 'Image', minLength: 3 },
    port: { type: 'integer', title: 'Port', minimum: 1, maximum: 65535 },
  },
  required: ['image'],
} as const;

export default function WizardPage() {
  const [step, setStep] = useState(0);
  const [name, setName] = useState('');
  const [tier, setTier] = useState('standard');
  const [ha, setHa] = useState(false);
  const [advanced, setAdvanced] = useState<Record<string, unknown>>({ image: 'registry.example/app:1.0', port: 8080 });
  const nameError = name !== '' && !/^[a-z0-9-]+$/.test(name) ? '只能用小写字母、数字与 -' : undefined;
  return (
    <Page title="创建部件" description="参照插件 2：多步创建表单（第一条样式路，CSS Modules）">
      <Stack gap={4}>
        <Steps
          current={step}
          steps={[
            { id: 'basic', title: '基本信息' },
            { id: 'advanced', title: '高级' },
            { id: 'review', title: '确认' },
          ]}
        />
        <Card>
          <div className={styles.card}>
            <div>
              {step === 0 && (
                <Stack gap={4}>
                  <Field label="名称" required hint="小写字母、数字与 -" error={nameError}>
                    <TextInput value={name} onChange={setName} placeholder="my-widget" />
                  </Field>
                  <Field label="档位">
                    <Select
                      value={tier}
                      onChange={setTier}
                      options={[
                        { value: 'standard', label: '标准' },
                        { value: 'premium', label: '高级' },
                      ]}
                    />
                  </Field>
                  <Checkbox checked={ha} onChange={setHa} label="高可用" />
                  <Stack direction="row" gap={2}>
                    <Button variant="primary" disabled={name === '' || nameError !== undefined} onClick={() => { setStep(1); }}>
                      下一步
                    </Button>
                  </Stack>
                </Stack>
              )}
              {step === 1 && (
                <SchemaForm schema={advancedSchema} value={advanced} onChange={setAdvanced} submitLabel="下一步" onSubmit={() => { setStep(2); }} />
              )}
              {step === 2 && (
                <Stack gap={3}>
                  <Notice tone="success" title="确认">
                    即将创建部件。
                  </Notice>
                  <pre className={styles.summary}>{JSON.stringify({ name, tier, ha, ...advanced }, null, 2)}</pre>
                  <Stack direction="row" gap={2}>
                    <Button onClick={() => { setStep(1); }}>上一步</Button>
                    <Button variant="primary">创建</Button>
                  </Stack>
                </Stack>
              )}
            </div>
            <aside className={styles.aside}>部件是演示用的自定义资源。表单校验只是提示，以 server-side dry-run 为准。</aside>
          </div>
        </Card>
      </Stack>
    </Page>
  );
}
