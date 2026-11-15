// 第二条样式路的示例插件 B：另一组 Tailwind 工具类，与 A 各自构建。
import { Button, Page } from '@matrspace/ui';

import { probe } from './probe';
import './styles.css';

probe('p2-b');

const items = [
  { name: 'ingest', owner: 'team-a', tags: ['etl', 'daily'] },
  { name: 'reports', owner: 'team-b', tags: ['bi'] },
  { name: 'archive', owner: 'team-c', tags: ['cold', 'weekly', 's3'] },
];

export default function P2BPage() {
  return (
    <Page title="插件 B" description="第二条样式路：另一个各自构建的 Tailwind 插件">
      <div className="space-y-4">
        <div className="flex flex-wrap gap-2">
          {['all', 'etl', 'bi', 'cold'].map((t, i) => (
            <span
              key={t}
              className={
                i === 0
                  ? 'rounded-full bg-primary px-3 py-1 text-sm text-primary-fg shadow-sm'
                  : 'rounded-full border border-border bg-surface px-3 py-1 text-sm text-fg-muted'
              }
            >
              {t}
            </span>
          ))}
        </div>
        <ul className="divide-y divide-border rounded-lg border border-border bg-surface">
          {items.map((it) => (
            <li key={it.name} className="grid grid-cols-2 items-center gap-2 px-4 py-3 md:grid-cols-4">
              <span className="font-medium text-fg">{it.name}</span>
              <span className="text-sm text-fg-muted">{it.owner}</span>
              <span className="flex gap-1 md:col-span-2 md:justify-end">
                {it.tags.map((tag) => (
                  <span key={tag} className="rounded-sm bg-bg px-1.5 py-0.5 font-mono text-sm text-fg-muted ring-1 ring-border">
                    {tag}
                  </span>
                ))}
              </span>
            </li>
          ))}
        </ul>
        <div className="flex justify-end gap-2">
          <Button>Cancel</Button>
          <Button variant="primary">Save</Button>
        </div>
      </div>
    </Page>
  );
}
