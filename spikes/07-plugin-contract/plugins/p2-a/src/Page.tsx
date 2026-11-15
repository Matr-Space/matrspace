// 第二条样式路的示例插件 A：页面布局全用 Tailwind 工具类（插件自己构建），控件用宿主组件。
import { Badge, Button, Page } from '@matrspace/ui';

import { probe } from './probe';
import './styles.css';

probe('p2-a');

const stats = [
  { label: 'Requests', value: '12.4k', delta: '+8%' },
  { label: 'Errors', value: '37', delta: '-12%' },
  { label: 'P95 latency', value: '182 ms', delta: '+3%' },
];

export default function P2APage() {
  return (
    <Page title="插件 A" description="第二条样式路：插件自带 Tailwind 产物（不含全局重置）">
      <div className="flex flex-col gap-6">
        <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
          {stats.map((s) => (
            <div key={s.label} className="rounded-lg border border-border bg-surface p-4 shadow-sm ring-1 ring-primary/10">
              <p className="text-sm text-fg-muted">{s.label}</p>
              <div className="mt-1 flex items-baseline justify-between">
                <span className="text-xl font-semibold text-fg">{s.value}</span>
                <span className="rounded-full bg-success/10 px-2 py-0.5 text-sm text-success">{s.delta}</span>
              </div>
            </div>
          ))}
        </div>
        <div className="overflow-hidden rounded-lg border border-border bg-surface shadow-md">
          <div className="h-2 bg-linear-to-r from-primary to-success" />
          <div className="flex flex-col gap-3 p-4 sm:flex-row sm:items-center sm:justify-between">
            <div className="flex items-center gap-3">
              <span className="inline-flex size-10 items-center justify-center rounded-full bg-primary/10 text-lg font-semibold text-primary transition-transform hover:scale-105">
                A
              </span>
              <div>
                <p className="font-medium text-fg">Pipeline alpha</p>
                <p className="text-sm text-fg-muted">last run 5 minutes ago</p>
              </div>
            </div>
            <div className="flex items-center gap-2">
              <Badge tone="success">passing</Badge>
              <Button variant="primary">Run</Button>
            </div>
          </div>
        </div>
      </div>
    </Page>
  );
}
