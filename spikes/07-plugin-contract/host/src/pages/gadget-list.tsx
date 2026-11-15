// 宿主页面 1：资源列表。用到 Page、Card、Grid、Field、TextInput、Select、Table、Badge、Button、Text。
import { Badge, Button, Card, Field, Grid, Page, Select, Stack, Table, Text, TextInput, type Tone } from '@matrspace/ui';
import { Link, useNavigate } from '@tanstack/react-router';
import { useState } from 'react';

import { gadgets, type Gadget } from '../data';

const tone: Record<Gadget['phase'], Tone> = { Running: 'success', Pending: 'warning', Failed: 'danger' };

export function GadgetListPage() {
  const [q, setQ] = useState('');
  const [ns, setNs] = useState('all');
  const navigate = useNavigate();
  const rows = gadgets.filter((g) => g.name.includes(q) && (ns === 'all' || g.namespace === ns));
  return (
    <Page
      title="Gadget"
      description="宿主内置的资源列表页"
      actions={
        <Button
          variant="primary"
          onClick={() => {
            void navigate({ to: '/gadgets/new' });
          }}
        >
          创建
        </Button>
      }
    >
      <Stack gap={4}>
        <Grid columns={4}>
          {(['Running', 'Pending', 'Failed'] as const).map((p) => (
            <Card key={p}>
              <Stack gap={1}>
                <Text size="sm" tone="muted">
                  {p}
                </Text>
                <Text size="xl" weight="semibold">
                  {gadgets.filter((g) => g.phase === p).length}
                </Text>
              </Stack>
            </Card>
          ))}
          <Card>
            <Stack gap={1}>
              <Text size="sm" tone="muted">
                Total
              </Text>
              <Text size="xl" weight="semibold">
                {gadgets.length}
              </Text>
            </Stack>
          </Card>
        </Grid>
        <Card title="全部 Gadget" flush>
          <div className="grid grid-cols-1 gap-4 p-4 md:grid-cols-2">
            <Field label="名称" hint="按名称过滤">
              <TextInput value={q} onChange={setQ} placeholder="name" />
            </Field>
            <Field label="命名空间">
              <Select
                value={ns}
                onChange={setNs}
                options={[
                  { value: 'all', label: '全部' },
                  { value: 'default', label: 'default' },
                  { value: 'ops', label: 'ops' },
                  { value: 'edge', label: 'edge' },
                ]}
              />
            </Field>
          </div>
          <Table
            aria-label="gadgets"
            rows={rows}
            getRowKey={(g) => g.name}
            empty="暂无"
            columns={[
              {
                id: 'name',
                header: '名称',
                cell: (g) => (
                  <Link to="/gadgets/$name" params={{ name: g.name }}>
                    <Text weight="medium">{g.name}</Text>
                  </Link>
                ),
              },
              { id: 'ns', header: '命名空间', cell: (g) => g.namespace },
              { id: 'phase', header: '状态', cell: (g) => <Badge tone={tone[g.phase]}>{g.phase}</Badge> },
              { id: 'size', header: '规格', cell: (g) => g.size },
              { id: 'owner', header: '归属', cell: (g) => g.owner },
              { id: 'created', header: '创建时间', align: 'end', cell: (g) => <Text mono>{g.created}</Text> },
            ]}
          />
        </Card>
      </Stack>
    </Page>
  );
}
