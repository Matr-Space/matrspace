// 设计系统的 SchemaForm：RJSF v6 + 解释执行的校验器（@cfworker/json-schema）。提交非法数据，记录字段错误。
import { Button, Page, SchemaForm, Stack } from '@matrspace/ui';
import { useState } from 'react';

import { gadgetSchema } from '../data';
import { LabResult } from './result';

export default function SchemaFormLab() {
  const [value, setValue] = useState<Record<string, unknown>>({
    metadata: { name: 'Bad_Name', namespace: 'default' },
    spec: { size: 'small', replicas: 0 },
  });
  const [submitted, setSubmitted] = useState<unknown>(null);
  return (
    <Page title="SchemaForm（RJSF + cfworker）">
      <Stack gap={4}>
        <div data-testid="schema-form">
          <SchemaForm schema={gadgetSchema} value={value} onChange={setValue} liveValidate submitLabel="提交" onSubmit={setSubmitted} />
        </div>
        <Button
          onClick={() => {
            setValue({ metadata: { name: 'good-name', namespace: 'default' }, spec: { size: 'small', replicas: 2 } });
          }}
        >
          填入合法值
        </Button>
        <LabResult value={{ value, submitted }} />
      </Stack>
    </Page>
  );
}
