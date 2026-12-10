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

import { supportedLocales, useI18n, type Scope } from '@matrspace/sdk';
import { Badge, Button, Dialog, Menu, MenuItem, MenuLabel, MenuSeparator, Select } from '@matrspace/ui';
import { Link } from '@tanstack/react-router';
import { useState } from 'react';

import { clusterResource, type Cluster } from '../api/cluster';
import { globalRoleKey, userDisplayName } from '../api/iam';
import { useResourceList } from '../api/queries';
import { ErrorView } from '../components/error-view';
import { useLocale } from '../i18n/locale';
import { useSession } from '../session/session';

function ScopeBadge({ scope }: { scope: Scope }) {
  const { t } = useI18n();
  switch (scope.kind) {
    case 'platform':
      return <Badge>{t('shell.scope.platform')}</Badge>;
    case 'cluster':
      return <Badge tone="info">{t('shell.scope.cluster', { name: scope.cluster })}</Badge>;
    case 'workspace':
      return <Badge tone="info">{t('shell.scope.workspace', { name: scope.workspace })}</Badge>;
    case 'project':
      return <Badge tone="info">{t('shell.scope.project', { workspace: scope.workspace, project: scope.project })}</Badge>;
  }
}

function UserMenu() {
  const { t } = useI18n();
  const { user, logout } = useSession();
  const [error, setError] = useState<unknown>(null);
  const name = userDisplayName(user);
  const roles = user.globalRoles ?? [];
  return (
    <div className="flex items-center gap-2">
      <span className="flex items-center gap-1" aria-label={t('shell.user.roles')}>
        {roles.map((role) => {
          const key = globalRoleKey(role);
          return (
            <Badge key={role} tone={role === 'platform-admin' ? 'info' : 'neutral'}>
              {key === undefined ? role : t(key)}
            </Badge>
          );
        })}
      </span>
      <Menu
        trigger={
          <Button variant="ghost" size="sm" aria-label={t('shell.user.menu', { name })}>
            <span className="max-w-40 truncate">{name}</span>
            <span aria-hidden="true">▾</span>
          </Button>
        }
      >
        <MenuLabel>
          {user.preferred_username ?? user.name}
          {user.email !== undefined && user.email !== '' ? ` · ${user.email}` : ''}
        </MenuLabel>
        <MenuSeparator />
        <MenuItem
          tone="danger"
          onSelect={() => {
            logout().catch((e: unknown) => {
              setError(e);
            });
          }}
        >
          {t('shell.user.logout')}
        </MenuItem>
      </Menu>
      <Dialog
        open={error !== null}
        onOpenChange={(open) => {
          if (!open) {
            setError(null);
          }
        }}
        title={t('shell.user.logoutFailed')}
        size="sm"
      >
        <ErrorView error={error} />
      </Dialog>
    </div>
  );
}

export interface TopbarProps {
  /** 当前集群（集群切换器的取值、侧栏集群导航的集群）。 */
  cluster: string;
  onClusterChange: (cluster: string) => void;
  scope: Scope;
}

/** 顶栏：产品名、集群切换、当前作用域、语言切换、用户菜单。 */
export function Topbar({ cluster, onClusterChange, scope }: TopbarProps) {
  const { t } = useI18n();
  const { locale, setLocale } = useLocale();
  const clusters = useResourceList<Cluster>(clusterResource);
  const names = (clusters.data?.items ?? []).map((c) => c.metadata.name);
  const options = (names.includes(cluster) ? names : [cluster, ...names]).map((name) => ({ value: name, label: name }));

  return (
    <header className="flex h-12 shrink-0 items-center justify-between gap-4 border-b border-border bg-surface px-4">
      <div className="flex min-w-0 items-center gap-4">
        <Link to="/" className="text-lg font-semibold whitespace-nowrap text-fg">
          {t('shell.product')}
        </Link>
        <div className="w-36">
          <Select label={t('shell.topbar.cluster')} labelHidden value={cluster} onChange={onClusterChange} options={options} />
        </div>
        <ScopeBadge scope={scope} />
      </div>
      <div className="flex items-center gap-3">
        <div className="flex items-center gap-1" role="group" aria-label={t('shell.locale.label')}>
          {supportedLocales.map((option) => (
            <Button
              key={option}
              size="sm"
              variant={option === locale ? 'secondary' : 'ghost'}
              aria-pressed={option === locale}
              onClick={() => {
                setLocale(option);
              }}
            >
              {t(`shell.locale.${option}`)}
            </Button>
          ))}
        </div>
        <UserMenu />
      </div>
    </header>
  );
}
