// SchemaForm：按 JSON Schema 生成表单骨架（总体设计 4.8 表单三层的第一层）。底层是 RJSF v6，封装在包内：
// 属性里不出现 RJSF 的类型，uiSchema 不向插件暴露（RFC 0003 §10.2）。实现按需加载，不进宿主首屏。

import { lazy, Suspense } from 'react';

import { Spinner } from './primitives';

/** JSON Schema（draft-07 子集，与 CRD 的 openAPIV3Schema 相容的部分）。 */
export type JsonSchema = Readonly<Record<string, unknown>>;

export interface SchemaFormProps {
  schema: JsonSchema;
  value: Readonly<Record<string, unknown>>;
  onChange: (value: Record<string, unknown>) => void;
  /** 提交且客户端校验通过时调用。客户端校验只是提示，正式校验以 server-side dry-run 为准。 */
  onSubmit?: (value: Record<string, unknown>) => void;
  submitLabel?: string;
  /** 为真时在每次修改后校验。 */
  liveValidate?: boolean;
}

const Impl = lazy(() => import('../lazy/schema-form-impl'));

export function SchemaForm(props: SchemaFormProps) {
  return (
    <Suspense fallback={<Spinner label="…" />}>
      <Impl {...props} />
    </Suspense>
  );
}
