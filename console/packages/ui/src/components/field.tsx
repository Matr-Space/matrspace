/*
Copyright 2026 The MatrSpace Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

import { useId, type ReactNode } from 'react';

import { cx } from '../internal/cx';

/*
 * 表单控件：文本框、多行文本、下拉选择、复选框。都是受控组件，onChange 直接给出新值。
 * 标签一律可访问：labelHidden 只在视觉上隐藏，读屏仍能读到。
 */

const controlBase =
  'w-full rounded-md border border-border bg-surface px-2 text-md text-fg ' +
  'placeholder:text-fg-muted focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-focus-ring ' +
  'disabled:cursor-not-allowed disabled:opacity-50 read-only:bg-bg';

interface FieldFrameProps {
  id: string;
  label: ReactNode;
  labelHidden?: boolean;
  hint?: ReactNode;
  error?: ReactNode;
  required?: boolean;
  children: ReactNode;
}

function FieldFrame({ id, label, labelHidden, hint, error, required, children }: FieldFrameProps) {
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <label htmlFor={id} className={cx('text-sm font-medium text-fg', labelHidden === true && 'sr-only')}>
        {label}
        {required === true && <span className="ml-0.5 text-danger">*</span>}
      </label>
      {children}
      {error !== undefined && error !== null && error !== false ? (
        <p id={`${id}-error`} className="text-sm text-danger">
          {error}
        </p>
      ) : (
        hint !== undefined && (
          <p id={`${id}-hint`} className="text-sm text-fg-muted">
            {hint}
          </p>
        )
      )}
    </div>
  );
}

function describedBy(id: string, hint: ReactNode, error: ReactNode): string | undefined {
  if (error !== undefined && error !== null && error !== false) {
    return `${id}-error`;
  }
  return hint === undefined ? undefined : `${id}-hint`;
}

export interface TextFieldProps {
  label: ReactNode;
  value: string;
  onChange: (value: string) => void;
  labelHidden?: boolean;
  name?: string;
  type?: 'text' | 'number' | 'search';
  placeholder?: string;
  hint?: ReactNode;
  /** 校验错误；有值时显示在控件下方并标记 aria-invalid。 */
  error?: ReactNode;
  required?: boolean;
  disabled?: boolean;
  /** 等宽字体（名字、命名空间等标识）。 */
  mono?: boolean;
  min?: number;
  max?: number;
  autoFocus?: boolean;
}

export function TextField({
  label,
  value,
  onChange,
  labelHidden,
  name,
  type = 'text',
  placeholder,
  hint,
  error,
  required,
  disabled,
  mono,
  min,
  max,
  autoFocus,
}: TextFieldProps) {
  const id = useId();
  const invalid = error !== undefined && error !== null && error !== false;
  return (
    <FieldFrame id={id} label={label} labelHidden={labelHidden} hint={hint} error={error} required={required}>
      <input
        id={id}
        name={name}
        type={type}
        value={value}
        placeholder={placeholder}
        required={required}
        disabled={disabled}
        min={min}
        max={max}
        autoFocus={autoFocus}
        aria-invalid={invalid || undefined}
        aria-describedby={describedBy(id, hint, error)}
        onChange={(event) => {
          onChange(event.target.value);
        }}
        className={cx(controlBase, 'h-8', mono === true && 'font-mono', invalid && 'border-danger')}
      />
    </FieldFrame>
  );
}

export interface TextAreaProps {
  label: ReactNode;
  value: string;
  onChange?: (value: string) => void;
  labelHidden?: boolean;
  rows?: number;
  readOnly?: boolean;
  /** 等宽字体，默认 true（YAML、日志）。 */
  mono?: boolean;
  placeholder?: string;
  hint?: ReactNode;
  error?: ReactNode;
}

/** 多行文本。YAML 编辑器就是它：等宽字体、不做拼写检查、不自动纠正。 */
export function TextArea({
  label,
  value,
  onChange,
  labelHidden,
  rows = 20,
  readOnly,
  mono = true,
  placeholder,
  hint,
  error,
}: TextAreaProps) {
  const id = useId();
  const invalid = error !== undefined && error !== null && error !== false;
  return (
    <FieldFrame id={id} label={label} labelHidden={labelHidden} hint={hint} error={error}>
      <textarea
        id={id}
        value={value}
        rows={rows}
        readOnly={readOnly}
        placeholder={placeholder}
        spellCheck={false}
        autoCapitalize="off"
        autoCorrect="off"
        aria-invalid={invalid || undefined}
        aria-describedby={describedBy(id, hint, error)}
        onChange={(event) => {
          onChange?.(event.target.value);
        }}
        className={cx(
          controlBase,
          'resize-y py-2 leading-5 whitespace-pre',
          mono && 'font-mono text-sm',
          invalid && 'border-danger',
        )}
      />
    </FieldFrame>
  );
}

export interface SelectOption {
  value: string;
  label: string;
}

export interface SelectProps {
  label: ReactNode;
  value: string;
  onChange: (value: string) => void;
  options: readonly SelectOption[];
  labelHidden?: boolean;
  disabled?: boolean;
  hint?: ReactNode;
}

/** 下拉选择。用原生 select：可访问、移动端友好，选项多时也不卡。 */
export function Select({ label, value, onChange, options, labelHidden, disabled, hint }: SelectProps) {
  const id = useId();
  return (
    <FieldFrame id={id} label={label} labelHidden={labelHidden} hint={hint}>
      <select
        id={id}
        value={value}
        disabled={disabled}
        aria-describedby={describedBy(id, hint, undefined)}
        onChange={(event) => {
          onChange(event.target.value);
        }}
        className={cx(controlBase, 'h-8 cursor-pointer')}
      >
        {options.map((option) => (
          <option key={option.value} value={option.value}>
            {option.label}
          </option>
        ))}
      </select>
    </FieldFrame>
  );
}

export interface CheckboxProps {
  label: ReactNode;
  checked: boolean;
  onChange: (checked: boolean) => void;
  disabled?: boolean;
}

export function Checkbox({ label, checked, onChange, disabled }: CheckboxProps) {
  const id = useId();
  return (
    <div className="flex items-center gap-2">
      <input
        id={id}
        type="checkbox"
        checked={checked}
        disabled={disabled}
        onChange={(event) => {
          onChange(event.target.checked);
        }}
        className="size-4 cursor-pointer accent-primary"
      />
      <label htmlFor={id} className="cursor-pointer text-md text-fg select-none">
        {label}
      </label>
    </div>
  );
}
