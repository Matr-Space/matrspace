// 表单控件：Field 负责标签、帮助与错误，控件只管输入。

import { createContext, useContext, useId, type ReactNode } from 'react';

import { cx } from '../internal/cx';

interface FieldContextValue {
  id: string;
  describedBy?: string;
  invalid: boolean;
}

const FieldContext = createContext<FieldContextValue | null>(null);

export interface FieldProps {
  label: ReactNode;
  hint?: ReactNode;
  error?: ReactNode;
  required?: boolean;
  children?: ReactNode;
}

export function Field({ label, hint, error, required = false, children }: FieldProps) {
  const id = useId();
  const hintId = `${id}-hint`;
  const invalid = error !== undefined && error !== null && error !== false;
  return (
    <FieldContext value={{ id, describedBy: hint !== undefined || invalid ? hintId : undefined, invalid }}>
      <div className="flex flex-col gap-1">
        <label htmlFor={id} className="text-md font-medium text-fg">
          {label}
          {required && <span className="ml-0.5 text-danger">*</span>}
        </label>
        {children}
        {invalid ? (
          <p id={hintId} className="text-sm text-danger">
            {error}
          </p>
        ) : (
          hint !== undefined && (
            <p id={hintId} className="text-sm text-fg-muted">
              {hint}
            </p>
          )
        )}
      </div>
    </FieldContext>
  );
}

function useField(): FieldContextValue {
  return useContext(FieldContext) ?? { id: '', invalid: false };
}

const control =
  'w-full rounded-md border bg-surface px-2.5 text-md text-fg placeholder:text-fg-muted ' +
  'focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-focus-ring ' +
  'disabled:cursor-not-allowed disabled:opacity-50';

export interface TextInputProps {
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  disabled?: boolean;
  type?: 'text' | 'number' | 'url';
  name?: string;
}

export function TextInput({ value, onChange, placeholder, disabled, type = 'text', name }: TextInputProps) {
  const field = useField();
  return (
    <input
      id={field.id || undefined}
      name={name}
      type={type}
      value={value}
      placeholder={placeholder}
      disabled={disabled}
      aria-invalid={field.invalid || undefined}
      aria-describedby={field.describedBy}
      onChange={(e) => {
        onChange(e.target.value);
      }}
      className={cx(control, 'h-8', field.invalid ? 'border-danger' : 'border-border')}
    />
  );
}

export interface TextareaProps {
  value: string;
  onChange: (value: string) => void;
  rows?: number;
  placeholder?: string;
}

export function Textarea({ value, onChange, rows = 4, placeholder }: TextareaProps) {
  const field = useField();
  return (
    <textarea
      id={field.id || undefined}
      value={value}
      rows={rows}
      placeholder={placeholder}
      aria-invalid={field.invalid || undefined}
      aria-describedby={field.describedBy}
      onChange={(e) => {
        onChange(e.target.value);
      }}
      className={cx(control, 'py-1.5', field.invalid ? 'border-danger' : 'border-border')}
    />
  );
}

export interface SelectOption {
  value: string;
  label: string;
}

export interface SelectProps {
  value: string;
  onChange: (value: string) => void;
  options: readonly SelectOption[];
  disabled?: boolean;
}

export function Select({ value, onChange, options, disabled }: SelectProps) {
  const field = useField();
  return (
    <select
      id={field.id || undefined}
      value={value}
      disabled={disabled}
      aria-invalid={field.invalid || undefined}
      aria-describedby={field.describedBy}
      onChange={(e) => {
        onChange(e.target.value);
      }}
      className={cx(control, 'h-8', field.invalid ? 'border-danger' : 'border-border')}
    >
      {options.map((o) => (
        <option key={o.value} value={o.value}>
          {o.label}
        </option>
      ))}
    </select>
  );
}

export interface CheckboxProps {
  checked: boolean;
  onChange: (checked: boolean) => void;
  label: ReactNode;
}

export function Checkbox({ checked, onChange, label }: CheckboxProps) {
  const id = useId();
  return (
    <div className="flex items-center gap-2">
      <input
        id={id}
        type="checkbox"
        checked={checked}
        onChange={(e) => {
          onChange(e.target.checked);
        }}
        className="size-4 accent-primary"
      />
      <label htmlFor={id} className="text-md text-fg">
        {label}
      </label>
    </div>
  );
}
