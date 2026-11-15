// 页签：底座是 Radix Tabs，封装在包内，不向外暴露底座的 API（总体设计 4.8）。

import { Tabs as RadixTabs } from 'radix-ui';
import type { ReactNode } from 'react';

export interface TabItem {
  value: string;
  label: ReactNode;
  content: ReactNode;
}

export interface TabsProps {
  items: readonly TabItem[];
  defaultValue?: string;
  value?: string;
  onValueChange?: (value: string) => void;
  'aria-label'?: string;
}

export function Tabs({ items, defaultValue, value, onValueChange, 'aria-label': ariaLabel }: TabsProps) {
  return (
    <RadixTabs.Root
      defaultValue={defaultValue ?? items[0]?.value}
      value={value}
      onValueChange={onValueChange}
      className="flex flex-col gap-4"
    >
      <RadixTabs.List aria-label={ariaLabel} className="flex gap-1 overflow-x-auto border-b border-border">
        {items.map((item) => (
          <RadixTabs.Trigger
            key={item.value}
            value={item.value}
            className={
              '-mb-px cursor-pointer border-b-2 border-transparent px-3 py-2 text-md whitespace-nowrap text-fg-muted ' +
              'hover:text-fg data-[state=active]:border-primary data-[state=active]:font-medium ' +
              'data-[state=active]:text-fg focus-visible:outline-2 focus-visible:outline-focus-ring'
            }
          >
            {item.label}
          </RadixTabs.Trigger>
        ))}
      </RadixTabs.List>
      {items.map((item) => (
        <RadixTabs.Content key={item.value} value={item.value} className="min-w-0 outline-none">
          {item.content}
        </RadixTabs.Content>
      ))}
    </RadixTabs.Root>
  );
}
