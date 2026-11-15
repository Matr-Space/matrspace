// RJSF 的校验器，底层用 @cfworker/json-schema（解释执行，不用 eval 与 new Function）。
//
// RJSF 自带的 @rjsf/validator-ajv8 在运行时把 schema 编译成代码（ajv 的 compile 调用 new Function），
// 在 script-src 'self'、不放开 'unsafe-eval' 的 CSP 下不能用（验证 7）。ajv 的预编译只适用于构建时已知的 schema，
// 而通用资源浏览器的 schema 来自运行时的 CRD，所以换成解释执行的校验器。
//
// 客户端校验只是提示：正式校验以 apiserver 的 server-side dry-run 为准（总体设计 4.8）。

import { Validator, type OutputUnit } from '@cfworker/json-schema';
import {
  createErrorHandler,
  ErrorSchemaBuilder,
  toErrorList,
  unwrapErrorHandler,
  validationDataMerge,
  type CustomValidator,
  type ErrorTransformer,
  type FormContextType,
  type RJSFSchema,
  type RJSFValidationError,
  type StrictRJSFSchema,
  type UiSchema,
  type ValidationData,
  type ValidatorType,
} from '@rjsf/utils';

// 只把叶子关键字报成字段错误；这些是“组合”关键字，cfworker 会为它们各报一条汇总错误。
const containerKeywords = new Set([
  'properties',
  'items',
  'prefixItems',
  'additionalProperties',
  'patternProperties',
  'allOf',
  'anyOf',
  'oneOf',
  '$ref',
  'if',
  'then',
  'else',
  'dependentSchemas',
  'unevaluatedProperties',
  'unevaluatedItems',
  'contains',
  'propertyNames',
  'not',
]);

function pointerToPath(instanceLocation: string): string[] {
  const p = instanceLocation.replace(/^#/, '');
  if (p === '' || p === '/') {
    return [];
  }
  return p
    .split('/')
    .slice(1)
    .map((s) => s.replace(/~1/g, '/').replace(/~0/g, '~'));
}

function toProperty(path: string[]): string {
  return path.map((s) => (/^[A-Za-z_$][\w$]*$/.test(s) ? `.${s}` : `['${s}']`)).join('');
}

function withRootDefinitions(schema: object, rootSchema: object): object {
  // RJSF 传来的子 schema 里的 $ref 指向根 schema 的 definitions / $defs；把它们挂到子 schema 上即可解析。
  const root = rootSchema as { definitions?: unknown; $defs?: unknown };
  return { ...schema, definitions: root.definitions, $defs: root.$defs };
}

export class CspSafeValidator<T = unknown, S extends StrictRJSFSchema = RJSFSchema, // eslint-disable-next-line @typescript-eslint/no-explicit-any
  F extends FormContextType = any>
  implements ValidatorType<T, S, F>
{
  private run(schema: object, data: unknown): OutputUnit[] {
    const validator = new Validator(schema as never, '7', false);
    return validator.validate(data).errors;
  }

  rawValidation<Result = unknown>(schema: S, formData?: T): { errors?: Result[]; validationError?: Error } {
    try {
      return { errors: this.run(schema, formData) as Result[] };
    } catch (e) {
      return { validationError: e as Error };
    }
  }

  isValid(schema: S, formData: T | undefined, rootSchema: S): boolean {
    try {
      return this.run(withRootDefinitions(schema, rootSchema), formData).length === 0;
    } catch {
      return false;
    }
  }

  validateFormData(
    formData: T | undefined,
    schema: S,
    customValidate?: CustomValidator<T, S, F>,
    transformErrors?: ErrorTransformer<T, S, F>,
    uiSchema?: UiSchema<T, S, F>,
  ): ValidationData<T> {
    let units: OutputUnit[];
    try {
      units = this.run(schema, formData);
    } catch (e) {
      const message = `schema error: ${(e as Error).message}`;
      return { errors: [{ stack: message, message }], errorSchema: { __errors: [message] } as never };
    }
    let errors: RJSFValidationError[] = units
      .filter((u) => !containerKeywords.has(u.keyword))
      .map((u) => {
        const path = pointerToPath(u.instanceLocation);
        const property = toProperty(path);
        const message = u.error.replace(/^Instance\s+/, '');
        return { name: u.keyword, message, property, schemaPath: u.keywordLocation, stack: `${property} ${message}`.trim() };
      });
    if (transformErrors !== undefined) {
      errors = transformErrors(errors, uiSchema);
    }
    const builder = new ErrorSchemaBuilder<T>();
    for (const err of errors) {
      const path = (err.property ?? '')
        .replace(/\['([^']*)'\]/g, '.$1')
        .split('.')
        .filter((s) => s.length > 0);
      builder.addErrors(err.message ?? err.stack, path.length > 0 ? path : undefined);
    }
    let result: ValidationData<T> = { errors, errorSchema: builder.ErrorSchema };
    if (customValidate !== undefined) {
      const handler = customValidate(formData, createErrorHandler<T>(formData as T), uiSchema);
      const userErrorSchema = unwrapErrorHandler<T>(handler);
      result = validationDataMerge<T>(result, userErrorSchema);
      result.errors = toErrorList<T>(result.errorSchema);
    }
    return result;
  }
}
