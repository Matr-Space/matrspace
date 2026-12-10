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

import { useApiClient, useI18n } from '@matrspace/sdk';
import { Badge, Button, Card, Dialog, Page, Select, Stack, Table, TextArea, TextField, type TableColumn } from '@matrspace/ui';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { getRouteApi, Link, useNavigate } from '@tanstack/react-router';
import { useId, useState } from 'react';

import { clusterResource, hubClusterName, type Cluster } from '../api/cluster';
import { kindKey, useResource, useResourceList } from '../api/queries';
import {
  defaultEnvironmentNamespace,
  projectResource,
  workspaceNamespace,
  workspaceResource,
  type Project,
  type Workspace,
} from '../api/tenant';
import { CellView } from '../components/cell';
import { ConfirmDialog } from '../components/confirm-dialog';
import { DetailList } from '../components/detail-list';
import { ErrorView } from '../components/error-view';
import { Empty, Loading } from '../components/states';
import { RelativeTime } from '../components/time';
import { validationMessage } from '../components/validation';
import { nonEmpty } from '../lib/text';
import { readyConditionCell } from '../resources/columns';
import { hasErrors, MAX_ENVIRONMENTS, projectFromForm, validateProjectForm, type ProjectForm } from './project-form';

const route = getRouteApi('/workspaces/$workspace');

const emptyForm = (): ProjectForm => ({
  name: '',
  displayName: '',
  description: '',
  environments: [{ name: 'dev', cluster: hubClusterName, namespace: '' }],
});

function CreateProjectDialog({
  workspace,
  namespace,
  open,
  onOpenChange,
}: {
  workspace: string;
  namespace: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useI18n();
  const client = useApiClient();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const formId = useId();
  const clusters = useResourceList<Cluster>(clusterResource, { enabled: open });
  const clusterNames = (clusters.data?.items ?? []).map((c) => c.metadata.name);
  const clusterOptions = (clusterNames.length === 0 ? [hubClusterName] : clusterNames).map((name) => ({
    value: name,
    label: name,
  }));
  const [form, setForm] = useState<ProjectForm>(emptyForm);
  const [submitted, setSubmitted] = useState(false);
  const errors = validateProjectForm(workspace, form);
  const show = <T,>(error: T, touched: boolean) => (submitted || touched ? error : undefined);

  const mutation = useMutation({
    mutationFn: () => client.resources.create(projectResource(namespace), projectFromForm(namespace, form)),
    onSuccess: async (created) => {
      await queryClient.invalidateQueries({ queryKey: kindKey(projectResource(namespace)) });
      close(false);
      void navigate({
        to: '/workspaces/$workspace/projects/$project',
        params: { workspace, project: created.metadata.name },
      });
    },
  });

  function close(next: boolean) {
    if (!next) {
      setForm(emptyForm());
      setSubmitted(false);
      mutation.reset();
    }
    onOpenChange(next);
  }

  const setEnv = (index: number, patch: Partial<ProjectForm['environments'][number]>) => {
    setForm({
      ...form,
      environments: form.environments.map((env, i) => (i === index ? { ...env, ...patch } : env)),
    });
  };

  return (
    <Dialog
      open={open}
      onOpenChange={close}
      size="lg"
      title={t('shell.projects.create')}
      description={t('shell.projects.createDescription', { workspace })}
      footer={
        <>
          <Button
            onClick={() => {
              close(false);
            }}
          >
            {t('shell.action.cancel')}
          </Button>
          <Button type="submit" form={formId} variant="primary" disabled={mutation.isPending}>
            {mutation.isPending ? t('shell.action.working') : t('shell.action.create')}
          </Button>
        </>
      }
    >
      <form
        id={formId}
        noValidate
        onSubmit={(event) => {
          event.preventDefault();
          setSubmitted(true);
          if (!hasErrors(errors)) {
            mutation.mutate();
          }
        }}
      >
        <Stack gap={4}>
          <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
            <TextField
              label={t('shell.col.name')}
              value={form.name}
              required
              mono
              autoFocus
              hint={t('shell.projects.nameHint')}
              error={validationMessage(t, show(errors.name, form.name !== ''))}
              onChange={(name) => {
                setForm({ ...form, name });
              }}
            />
            <TextField
              label={t('shell.col.displayName')}
              value={form.displayName}
              error={validationMessage(t, errors.displayName)}
              onChange={(displayName) => {
                setForm({ ...form, displayName });
              }}
            />
          </div>
          <TextArea
            label={t('shell.col.description')}
            value={form.description}
            rows={2}
            mono={false}
            error={validationMessage(t, errors.description)}
            onChange={(description) => {
              setForm({ ...form, description });
            }}
          />
          <fieldset className="flex flex-col gap-3 rounded-md border border-border p-3">
            <legend className="px-1 text-sm font-medium">{t('shell.projects.environments')}</legend>
            <p className="text-sm text-fg-muted">{t('shell.projects.environmentsHint')}</p>
            {form.environments.map((env, index) => (
              // 环境行没有稳定的标识（名字可能正在编辑），用下标作键；增删只在末尾或按下标进行。
              <div key={index} className="grid grid-cols-1 items-start gap-2 md:grid-cols-[1fr_1fr_2fr_auto]">
                <TextField
                  label={t('shell.projects.envName')}
                  value={env.name}
                  mono
                  required
                  error={validationMessage(t, show(errors.environments[index]?.name, env.name !== ''))}
                  onChange={(name) => {
                    setEnv(index, { name });
                  }}
                />
                <Select
                  label={t('shell.projects.envCluster')}
                  value={env.cluster}
                  options={clusterOptions}
                  onChange={(cluster) => {
                    setEnv(index, { cluster });
                  }}
                />
                <TextField
                  label={t('shell.projects.envNamespace')}
                  value={env.namespace}
                  mono
                  placeholder={
                    form.name !== '' && env.name !== ''
                      ? defaultEnvironmentNamespace(workspace, form.name, env.name)
                      : t('shell.projects.envNamespaceDefault')
                  }
                  error={validationMessage(t, show(errors.environments[index]?.namespace, env.namespace !== ''))}
                  onChange={(namespace) => {
                    setEnv(index, { namespace });
                  }}
                />
                <div className="pt-6">
                  <Button
                    size="sm"
                    variant="ghost"
                    aria-label={t('shell.projects.removeEnv', { index: index + 1 })}
                    onClick={() => {
                      setForm({ ...form, environments: form.environments.filter((_, i) => i !== index) });
                    }}
                  >
                    {t('shell.action.remove')}
                  </Button>
                </div>
              </div>
            ))}
            {errors.environmentList !== undefined && (
              <p className="text-sm text-danger">{validationMessage(t, errors.environmentList)}</p>
            )}
            <div>
              <Button
                size="sm"
                disabled={form.environments.length >= MAX_ENVIRONMENTS}
                onClick={() => {
                  setForm({
                    ...form,
                    environments: [...form.environments, { name: '', cluster: hubClusterName, namespace: '' }],
                  });
                }}
              >
                {t('shell.projects.addEnv')}
              </Button>
            </div>
          </fieldset>
          {mutation.error !== null && <ErrorView error={mutation.error} />}
        </Stack>
      </form>
    </Dialog>
  );
}

/** 企业空间：基本信息与项目列表（项目放在 hub 上该企业空间的命名空间 matr-ws-<名字> 里）。 */
export function WorkspaceDetailPage() {
  const { t } = useI18n();
  const client = useApiClient();
  const queryClient = useQueryClient();
  const { workspace } = route.useParams();
  const wsQuery = useResource<Workspace>({ ...workspaceResource, name: workspace }, { refresh: true });
  const namespace = workspaceNamespace(workspace, wsQuery.data);
  const projects = useResourceList<Project>(projectResource(namespace), { refresh: true });
  const [creating, setCreating] = useState(false);
  const [deleting, setDeleting] = useState<Project | null>(null);

  const columns: TableColumn<Project>[] = [
    {
      id: 'name',
      header: t('shell.col.name'),
      cell: (p) => (
        <Link
          to="/workspaces/$workspace/projects/$project"
          params={{ workspace, project: p.metadata.name }}
          className="font-medium text-primary hover:underline"
        >
          {p.metadata.name}
        </Link>
      ),
    },
    { id: 'displayName', header: t('shell.col.displayName'), cell: (p) => nonEmpty(p.spec?.displayName) ?? '—' },
    {
      id: 'environments',
      header: t('shell.projects.environments'),
      cell: (p) => {
        const envs = p.spec?.environments ?? [];
        return envs.length === 0 ? (
          '—'
        ) : (
          <span className="flex flex-wrap gap-1">
            {envs.map((env) => (
              <Badge key={env.name}>{env.name}</Badge>
            ))}
          </span>
        );
      },
    },
    { id: 'ready', header: t('shell.col.ready'), cell: (p) => <CellView cell={readyConditionCell(p.status?.conditions)} /> },
    { id: 'age', header: t('shell.col.age'), cell: (p) => <RelativeTime iso={p.metadata.creationTimestamp} /> },
    {
      id: 'actions',
      header: <span className="sr-only">{t('shell.col.actions')}</span>,
      align: 'end',
      cell: (p) => (
        <Button
          size="sm"
          variant="ghost"
          aria-label={t('shell.action.deleteNamed', { name: p.metadata.name })}
          onClick={() => {
            setDeleting(p);
          }}
        >
          {t('shell.action.delete')}
        </Button>
      ),
    },
  ];

  const createButton = (
    <Button
      variant="primary"
      onClick={() => {
        setCreating(true);
      }}
    >
      {t('shell.projects.create')}
    </Button>
  );

  const ws = wsQuery.data;
  return (
    <Page
      title={nonEmpty(ws?.spec?.displayName) ?? workspace}
      breadcrumb={
        <Link to="/workspaces" className="hover:underline">
          {t('shell.workspaces.title')}
        </Link>
      }
      description={nonEmpty(ws?.spec?.description)}
      actions={createButton}
    >
      <Stack gap={4}>
        {wsQuery.error !== null ? (
          <ErrorView
            error={wsQuery.error}
            onRetry={() => {
              void wsQuery.refetch();
            }}
          />
        ) : (
          <Card title={t('shell.detail.basic')}>
            {wsQuery.isPending ? (
              <Loading />
            ) : (
              <DetailList
                items={[
                  { label: t('shell.col.name'), value: workspace },
                  { label: t('shell.col.displayName'), value: ws?.spec?.displayName },
                  { label: t('shell.col.hubNamespace'), value: <span className="font-mono">{namespace}</span> },
                  { label: t('shell.col.ready'), value: <CellView cell={readyConditionCell(ws?.status?.conditions)} /> },
                  { label: t('shell.col.created'), value: <RelativeTime iso={ws?.metadata.creationTimestamp} /> },
                ]}
              />
            )}
          </Card>
        )}
        <Card title={t('shell.projects.title')}>
          {projects.isPending ? (
            <Loading />
          ) : projects.error !== null ? (
            <ErrorView
              error={projects.error}
              onRetry={() => {
                void projects.refetch();
              }}
            />
          ) : projects.data.items.length === 0 ? (
            <Empty action={createButton}>{t('shell.projects.empty')}</Empty>
          ) : (
            <Table
              aria-label={t('shell.projects.title')}
              columns={columns}
              rows={projects.data.items}
              rowKey={(p) => p.metadata.name}
            />
          )}
        </Card>
      </Stack>
      <CreateProjectDialog workspace={workspace} namespace={namespace} open={creating} onOpenChange={setCreating} />
      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => {
          if (!open) {
            setDeleting(null);
          }
        }}
        title={t('shell.projects.deleteTitle')}
        message={t('shell.projects.deleteMessage', { name: deleting?.metadata.name ?? '' })}
        onConfirm={() => client.resources.delete({ ...projectResource(namespace), name: deleting?.metadata.name ?? '' })}
        onDone={() => {
          void queryClient.invalidateQueries({ queryKey: kindKey(projectResource(namespace)) });
        }}
      />
    </Page>
  );
}
