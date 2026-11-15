// 验证 7 原型补的布局原语与基础组件。类名必须完整写在源码里，宿主的 Tailwind 才能扫描到。
// 组件一律不接受 className 与 style（RFC 0003 §9.7 第一条路：插件不能改宿主组件的内部样式）。

import { useId, type ReactNode } from 'react';

import { cx } from '../internal/cx';

export type GridColumns = 1 | 2 | 3 | 4;
export type GridGap = 2 | 3 | 4 | 6;

const gridColumns: Record<GridColumns, string> = {
  1: 'grid-cols-1',
  2: 'grid-cols-1 md:grid-cols-2',
  3: 'grid-cols-1 md:grid-cols-2 xl:grid-cols-3',
  4: 'grid-cols-1 sm:grid-cols-2 xl:grid-cols-4',
};

const gridGap: Record<GridGap, string> = { 2: 'gap-2', 3: 'gap-3', 4: 'gap-4', 6: 'gap-6' };

export interface GridProps {
  /** 宽屏下的列数；窄屏按断点递减到一列。 */
  columns?: GridColumns;
  gap?: GridGap;
  children?: ReactNode;
  'aria-label'?: string;
}

/** 布局原语 Grid：等宽列的网格，随视口宽度递减列数。 */
export function Grid({ columns = 3, gap = 4, children, 'aria-label': ariaLabel }: GridProps) {
  return (
    <div aria-label={ariaLabel} className={cx('grid', gridColumns[columns], gridGap[gap])}>
      {children}
    </div>
  );
}

export interface CardProps {
  title?: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  footer?: ReactNode;
  /** 为真时内容区不留内边距（例如放一张表格）。 */
  flush?: boolean;
  children?: ReactNode;
}

export function Card({ title, description, actions, footer, flush = false, children }: CardProps) {
  const titleId = useId();
  return (
    <section
      aria-labelledby={title === undefined ? undefined : titleId}
      className="flex min-w-0 flex-col rounded-lg border border-border bg-surface shadow-sm"
    >
      {(title !== undefined || actions !== undefined) && (
        <header className="flex items-start justify-between gap-3 border-b border-border px-4 py-3">
          <div className="flex min-w-0 flex-col gap-0.5">
            {title !== undefined && (
              <h2 id={titleId} className="text-lg font-semibold text-fg">
                {title}
              </h2>
            )}
            {description !== undefined && <p className="text-sm text-fg-muted">{description}</p>}
          </div>
          {actions !== undefined && <div className="flex shrink-0 items-center gap-2">{actions}</div>}
        </header>
      )}
      <div className={flush ? 'min-w-0' : 'min-w-0 p-4'}>{children}</div>
      {footer !== undefined && <footer className="border-t border-border px-4 py-3 text-sm">{footer}</footer>}
    </section>
  );
}

export type Tone = 'neutral' | 'info' | 'success' | 'warning' | 'danger';

const badgeTone: Record<Tone, string> = {
  neutral: 'border-border bg-bg text-fg-muted',
  info: 'border-primary/30 bg-primary/10 text-primary',
  success: 'border-success/30 bg-success/10 text-success',
  warning: 'border-warning/30 bg-warning/10 text-warning',
  danger: 'border-danger/30 bg-danger/10 text-danger',
};

export interface BadgeProps {
  tone?: Tone;
  children?: ReactNode;
}

export function Badge({ tone = 'neutral', children }: BadgeProps) {
  return (
    <span
      data-tone={tone}
      className={cx(
        'inline-flex items-center rounded-sm border px-1.5 py-0.5 text-sm font-medium whitespace-nowrap',
        badgeTone[tone],
      )}
    >
      {children}
    </span>
  );
}

export type TextSize = 'sm' | 'md' | 'lg' | 'xl';
export type TextTone = 'default' | 'muted' | 'danger' | 'success';

const textSize: Record<TextSize, string> = { sm: 'text-sm', md: 'text-md', lg: 'text-lg', xl: 'text-xl' };
const textTone: Record<TextTone, string> = {
  default: 'text-fg',
  muted: 'text-fg-muted',
  danger: 'text-danger',
  success: 'text-success',
};

export interface TextProps {
  size?: TextSize;
  tone?: TextTone;
  weight?: 'normal' | 'medium' | 'semibold';
  mono?: boolean;
  as?: 'span' | 'p' | 'div' | 'strong';
  /** 为真时单行截断。 */
  truncate?: boolean;
  children?: ReactNode;
}

export function Text({
  size = 'md',
  tone = 'default',
  weight = 'normal',
  mono = false,
  as: Element = 'span',
  truncate = false,
  children,
}: TextProps) {
  return (
    <Element
      className={cx(
        textSize[size],
        textTone[tone],
        weight === 'medium' && 'font-medium',
        weight === 'semibold' && 'font-semibold',
        mono && 'font-mono',
        truncate && 'truncate',
      )}
    >
      {children}
    </Element>
  );
}

export interface NoticeProps {
  tone?: Tone;
  title?: ReactNode;
  children?: ReactNode;
}

const noticeTone: Record<Tone, string> = {
  neutral: 'border-border bg-surface',
  info: 'border-primary/30 bg-primary/5',
  success: 'border-success/30 bg-success/5',
  warning: 'border-warning/30 bg-warning/5',
  danger: 'border-danger/30 bg-danger/5',
};

export function Notice({ tone = 'neutral', title, children }: NoticeProps) {
  return (
    <div
      role={tone === 'danger' ? 'alert' : 'note'}
      className={cx('flex flex-col gap-1 rounded-md border px-3 py-2 text-sm text-fg', noticeTone[tone])}
    >
      {title !== undefined && <strong className="font-semibold">{title}</strong>}
      <div className="text-fg-muted">{children}</div>
    </div>
  );
}

export interface DescriptionItem {
  term: ReactNode;
  description: ReactNode;
}

export interface DescriptionListProps {
  items: readonly DescriptionItem[];
  /** 宽屏下分几列。 */
  columns?: 1 | 2;
}

export function DescriptionList({ items, columns = 2 }: DescriptionListProps) {
  return (
    <dl className={cx('grid gap-x-6 gap-y-3', columns === 2 ? 'grid-cols-1 md:grid-cols-2' : 'grid-cols-1')}>
      {items.map((item, i) => (
        <div key={i} className="flex min-w-0 flex-col gap-0.5">
          <dt className="text-sm text-fg-muted">{item.term}</dt>
          <dd className="min-w-0 text-md break-words text-fg">{item.description}</dd>
        </div>
      ))}
    </dl>
  );
}

export interface StepsProps {
  steps: readonly { id: string; title: ReactNode }[];
  /** 当前步骤的下标。 */
  current: number;
}

/** 多步表单的步骤条。 */
export function Steps({ steps, current }: StepsProps) {
  return (
    <ol className="flex flex-wrap items-center gap-2">
      {steps.map((step, i) => {
        const state = i < current ? 'done' : i === current ? 'current' : 'todo';
        return (
          <li key={step.id} data-state={state} className="flex items-center gap-2">
            <span
              className={cx(
                'inline-flex size-6 items-center justify-center rounded-full border text-sm font-semibold',
                state === 'current' && 'border-primary bg-primary text-primary-fg',
                state === 'done' && 'border-primary text-primary',
                state === 'todo' && 'border-border text-fg-muted',
              )}
            >
              {i + 1}
            </span>
            <span className={cx('text-md', state === 'current' ? 'font-medium text-fg' : 'text-fg-muted')}>
              {step.title}
            </span>
            {i < steps.length - 1 && <span aria-hidden className="mx-1 h-px w-6 bg-border" />}
          </li>
        );
      })}
    </ol>
  );
}

export interface SpinnerProps {
  label: string;
}

export function Spinner({ label }: SpinnerProps) {
  return (
    <span role="status" className="inline-flex items-center gap-2 text-sm text-fg-muted">
      <span aria-hidden className="size-3 animate-pulse rounded-full bg-primary/60" />
      {label}
    </span>
  );
}
