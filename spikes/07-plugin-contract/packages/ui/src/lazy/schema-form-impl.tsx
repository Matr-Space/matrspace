import Form from '@rjsf/core';
import type { RJSFSchema } from '@rjsf/utils';
import { useMemo } from 'react';

import type { SchemaFormProps } from '../components/schema-form';
import { CspSafeValidator } from '../internal/csp-safe-validator';

const validator = new CspSafeValidator<Record<string, unknown>>();

export default function SchemaFormImpl({ schema, value, onChange, onSubmit, submitLabel, liveValidate }: SchemaFormProps) {
  const rjsfSchema = useMemo(() => schema as RJSFSchema, [schema]);
  return (
    <div className="matr-schema-form flex flex-col gap-3 text-md">
      <Form<Record<string, unknown>>
        schema={rjsfSchema}
        formData={value}
        validator={validator}
        liveValidate={liveValidate === true ? 'onChange' : undefined}
        showErrorList="top"
        // 校验一律由 schema 校验器（及 server-side dry-run）负责，不让浏览器的原生校验拦住提交。
        noHtml5Validate
        onChange={(e) => {
          onChange(e.formData ?? {});
        }}
        onSubmit={(e) => {
          onSubmit?.(e.formData ?? {});
        }}
        uiSchema={{ 'ui:submitButtonOptions': { submitText: submitLabel ?? 'Submit' } }}
      />
    </div>
  );
}
