// RJSF v6 + 官方校验器 @rjsf/validator-ajv8：ajv 在运行时把 schema 编译成函数（new Function）。
// 这里直接调用校验器，并渲染一个开了 liveValidate 的表单，记录结果或异常。
import Form from '@rjsf/core';
import type { RJSFSchema } from '@rjsf/utils';
import validator from '@rjsf/validator-ajv8';
import { Page, Stack } from '@matrspace/ui';
import { Component, useMemo, type ReactNode } from 'react';

import { gadgetSchema } from '../data';
import { LabResult } from './result';

const bad = { metadata: { name: 'Bad_Name', namespace: 'default' }, spec: { size: 'huge', replicas: 0 } };

class Boundary extends Component<{ children?: ReactNode }, { error: string | null }> {
  override state = { error: null as string | null };
  static getDerivedStateFromError(e: Error) {
    return { error: `${e.name}: ${e.message}` };
  }
  override render() {
    return this.state.error !== null ? <div data-testid="form-crashed">{this.state.error}</div> : this.props.children;
  }
}

export default function RjsfAjv8Lab() {
  const result = useMemo(() => {
    try {
      const r = validator.validateFormData(bad, gadgetSchema as unknown as RJSFSchema);
      return { ok: true, errors: r.errors.map((e) => ({ property: e.property, message: e.message, stack: e.stack })) };
    } catch (e) {
      return { ok: false, exception: `${(e as Error).name}: ${(e as Error).message}` };
    }
  }, []);
  return (
    <Page title="RJSF + validator-ajv8">
      <Stack gap={4}>
        <LabResult value={result} />
        <Boundary>
          <div data-testid="ajv8-form">
            <Form schema={gadgetSchema as unknown as RJSFSchema} formData={bad} validator={validator} liveValidate="onChange" showErrorList="top" />
          </div>
        </Boundary>
      </Stack>
    </Page>
  );
}
