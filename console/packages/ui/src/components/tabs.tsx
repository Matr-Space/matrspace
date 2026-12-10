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

import type { ReactNode } from 'react';
import { Tabs as Base } from 'radix-ui';

/** 页签组。受控（value 与 onValueChange）或不受控（defaultValue）。 */
export interface TabsProps {
  value?: string;
  defaultValue?: string;
  onValueChange?: (value: string) => void;
  children?: ReactNode;
}

export function Tabs({ value, defaultValue, onValueChange, children }: TabsProps) {
  return (
    <Base.Root value={value} defaultValue={defaultValue} onValueChange={onValueChange} className="flex flex-col gap-4">
      {children}
    </Base.Root>
  );
}

export interface TabListProps {
  'aria-label'?: string;
  children?: ReactNode;
}

export function TabList({ 'aria-label': ariaLabel, children }: TabListProps) {
  return (
    <Base.List aria-label={ariaLabel} className="flex flex-wrap gap-1 border-b border-border">
      {children}
    </Base.List>
  );
}

export interface TabProps {
  value: string;
  disabled?: boolean;
  children?: ReactNode;
}

export function Tab({ value, disabled, children }: TabProps) {
  return (
    <Base.Trigger
      value={value}
      disabled={disabled}
      className={
        '-mb-px cursor-pointer border-b-2 border-transparent px-3 py-2 text-md text-fg-muted ' +
        'hover:text-fg focus-visible:outline-2 focus-visible:outline-focus-ring ' +
        'data-[state=active]:border-primary data-[state=active]:font-medium data-[state=active]:text-fg ' +
        'disabled:cursor-not-allowed disabled:opacity-50'
      }
    >
      {children}
    </Base.Trigger>
  );
}

export interface TabPanelProps {
  value: string;
  children?: ReactNode;
}

export function TabPanel({ value, children }: TabPanelProps) {
  return (
    <Base.Content value={value} className="min-w-0 focus-visible:outline-2 focus-visible:outline-focus-ring">
      {children}
    </Base.Content>
  );
}
