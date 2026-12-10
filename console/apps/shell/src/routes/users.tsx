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

import { useI18n } from '@matrspace/sdk';
import { Badge, Page, Stack, Table, type TableColumn } from '@matrspace/ui';

import { globalRoleBindingResource, globalRoleKey, globalRolesByUser, userResource, type GlobalRoleBinding, type User } from '../api/iam';
import { useResourceList } from '../api/queries';
import { CellView } from '../components/cell';
import { ErrorView } from '../components/error-view';
import { Empty, Loading } from '../components/states';
import { RelativeTime } from '../components/time';
import { nonEmpty } from '../lib/text';
import { readyConditionCell } from '../resources/columns';

function RoleBadges({ roles }: { roles: readonly string[] | undefined }) {
  const { t } = useI18n();
  if (roles === undefined || roles.length === 0) {
    return <span className="text-fg-muted">—</span>;
  }
  return (
    <span className="flex flex-wrap gap-1">
      {roles.map((role) => {
        const key = globalRoleKey(role);
        return (
          <Badge key={role} tone={role === 'platform-admin' ? 'info' : 'neutral'}>
            {key === undefined ? role : t(key)}
          </Badge>
        );
      })}
    </span>
  );
}

/** 用户列表（只读）：User 资源，全局角色由 GlobalRoleBinding 汇总。alpha.1 用 matrctl 管理用户与密码。 */
export function UsersPage() {
  const { t } = useI18n();
  const users = useResourceList<User>(userResource, { refresh: true });
  const bindings = useResourceList<GlobalRoleBinding>(globalRoleBindingResource, { refresh: true });
  const roles = bindings.data === undefined ? undefined : globalRolesByUser(bindings.data.items);

  const columns: TableColumn<User>[] = [
    { id: 'name', header: t('shell.col.username'), cell: (u) => <span className="font-medium">{u.metadata.name}</span> },
    { id: 'displayName', header: t('shell.col.displayName'), cell: (u) => nonEmpty(u.spec?.displayName) ?? '—' },
    { id: 'email', header: t('shell.col.email'), cell: (u) => nonEmpty(u.spec?.email) ?? '—' },
    {
      id: 'roles',
      header: t('shell.col.globalRoles'),
      cell: (u) =>
        roles === undefined ? (
          // 角色绑定读取失败时上方已有说明，这里显示“—”。
          <span className="text-fg-muted">{bindings.error === null ? '…' : '—'}</span>
        ) : (
          <RoleBadges roles={roles.get(u.metadata.name)} />
        ),
    },
    {
      id: 'status',
      header: t('shell.col.status'),
      cell: (u) =>
        u.spec?.disabled === true ? (
          <Badge tone="warning">{t('shell.users.disabled')}</Badge>
        ) : (
          <CellView cell={readyConditionCell(u.status?.conditions)} />
        ),
    },
    { id: 'lastLogin', header: t('shell.col.lastLogin'), cell: (u) => <RelativeTime iso={u.status?.lastLoginTime} /> },
    { id: 'age', header: t('shell.col.age'), cell: (u) => <RelativeTime iso={u.metadata.creationTimestamp} /> },
  ];

  return (
    <Page title={t('shell.users.title')} description={t('shell.users.description')}>
      <Stack gap={4}>
        {bindings.error !== null && <ErrorView error={bindings.error} title={t('shell.users.rolesFailed')} />}
        {users.isPending ? (
          <Loading />
        ) : users.error !== null ? (
          <ErrorView
            error={users.error}
            onRetry={() => {
              void users.refetch();
            }}
          />
        ) : users.data.items.length === 0 ? (
          <Empty>{t('shell.users.empty')}</Empty>
        ) : (
          <Table
            aria-label={t('shell.users.title')}
            columns={columns}
            rows={users.data.items}
            rowKey={(u) => u.metadata.name}
          />
        )}
      </Stack>
    </Page>
  );
}
