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
import { Button, Dialog, Page, Stack, Table, TextArea, TextField, type TableColumn } from '@matrspace/ui';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate } from '@tanstack/react-router';
import { useId, useState } from 'react';

import { kindKey, useResourceList } from '../api/queries';
import {
  validateDnsLabel,
  workspaceNamespace,
  workspaceNamespacePrefix,
  workspaceResource,
  type ValidationError,
  type Workspace,
} from '../api/tenant';
import { CellView } from '../components/cell';
import { ConfirmDialog } from '../components/confirm-dialog';
import { ErrorView } from '../components/error-view';
import { Empty, Loading } from '../components/states';
import { RelativeTime } from '../components/time';
import { validationMessage } from '../components/validation';
import { nonEmpty } from '../lib/text';
import { readyConditionCell } from '../resources/columns';

/** 企业空间名的上限：它的命名空间 matr-ws-<名字> 也要是不超过 63 个字符的 DNS 标签。 */
export const WORKSPACE_NAME_MAX = 63 - workspaceNamespacePrefix.length;

/** 校验企业空间表单；返回各字段的错误。 */
export function validateWorkspaceForm(form: { name: string; displayName: string; description: string }): {
  name?: ValidationError;
  displayName?: ValidationError;
  description?: ValidationError;
} {
  return {
    name: validateDnsLabel(form.name, WORKSPACE_NAME_MAX),
    displayName: form.displayName.length > 128 ? { key: 'shell.validation.tooLong', params: { max: 128 } } : undefined,
    description: form.description.length > 1024 ? { key: 'shell.validation.tooLong', params: { max: 1024 } } : undefined,
  };
}

function CreateWorkspaceDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useI18n();
  const client = useApiClient();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const formId = useId();
  const [form, setForm] = useState({ name: '', displayName: '', description: '' });
  const [submitted, setSubmitted] = useState(false);
  const errors = validateWorkspaceForm(form);
  const invalid = errors.name !== undefined || errors.displayName !== undefined || errors.description !== undefined;

  const mutation = useMutation({
    mutationFn: () =>
      client.resources.create<Workspace>(workspaceResource, {
        apiVersion: 'tenant.matrspace.com/v1alpha1',
        kind: 'Workspace',
        metadata: { name: form.name },
        spec: { displayName: form.displayName.trim(), description: form.description.trim() },
      }),
    onSuccess: async (created) => {
      await queryClient.invalidateQueries({ queryKey: kindKey(workspaceResource) });
      close(false);
      void navigate({ to: '/workspaces/$workspace', params: { workspace: created.metadata.name } });
    },
  });

  function close(next: boolean) {
    if (!next) {
      setForm({ name: '', displayName: '', description: '' });
      setSubmitted(false);
      mutation.reset();
    }
    onOpenChange(next);
  }

  return (
    <Dialog
      open={open}
      onOpenChange={close}
      title={t('shell.workspaces.create')}
      description={t('shell.workspaces.createDescription')}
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
          if (!invalid) {
            mutation.mutate();
          }
        }}
      >
        <Stack gap={4}>
          <TextField
            label={t('shell.col.name')}
            value={form.name}
            required
            mono
            autoFocus
            hint={t('shell.workspaces.nameHint', { max: WORKSPACE_NAME_MAX })}
            error={submitted || form.name !== '' ? validationMessage(t, errors.name) : undefined}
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
          <TextArea
            label={t('shell.col.description')}
            value={form.description}
            rows={3}
            mono={false}
            error={validationMessage(t, errors.description)}
            onChange={(description) => {
              setForm({ ...form, description });
            }}
          />
          {mutation.error !== null && <ErrorView error={mutation.error} />}
        </Stack>
      </form>
    </Dialog>
  );
}

/** 企业空间列表：创建、删除，点名字进入企业空间看项目。 */
export function WorkspacesPage() {
  const { t } = useI18n();
  const client = useApiClient();
  const queryClient = useQueryClient();
  const query = useResourceList<Workspace>(workspaceResource, { refresh: true });
  const [creating, setCreating] = useState(false);
  const [deleting, setDeleting] = useState<Workspace | null>(null);

  const columns: TableColumn<Workspace>[] = [
    {
      id: 'name',
      header: t('shell.col.name'),
      cell: (w) => (
        <Link
          to="/workspaces/$workspace"
          params={{ workspace: w.metadata.name }}
          className="font-medium text-primary hover:underline"
        >
          {w.metadata.name}
        </Link>
      ),
    },
    { id: 'displayName', header: t('shell.col.displayName'), cell: (w) => nonEmpty(w.spec?.displayName) ?? '—' },
    { id: 'description', header: t('shell.col.description'), cell: (w) => nonEmpty(w.spec?.description) ?? '—', wrap: true },
    { id: 'namespace', header: t('shell.col.hubNamespace'), cell: (w) => workspaceNamespace(w.metadata.name, w), mono: true },
    { id: 'ready', header: t('shell.col.ready'), cell: (w) => <CellView cell={readyConditionCell(w.status?.conditions)} /> },
    { id: 'age', header: t('shell.col.age'), cell: (w) => <RelativeTime iso={w.metadata.creationTimestamp} /> },
    {
      id: 'actions',
      header: <span className="sr-only">{t('shell.col.actions')}</span>,
      align: 'end',
      cell: (w) => (
        <Button
          size="sm"
          variant="ghost"
          aria-label={t('shell.action.deleteNamed', { name: w.metadata.name })}
          onClick={() => {
            setDeleting(w);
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
      {t('shell.workspaces.create')}
    </Button>
  );

  return (
    <Page title={t('shell.workspaces.title')} description={t('shell.workspaces.description')} actions={createButton}>
      {query.isPending ? (
        <Loading />
      ) : query.error !== null ? (
        <ErrorView
          error={query.error}
          onRetry={() => {
            void query.refetch();
          }}
        />
      ) : query.data.items.length === 0 ? (
        <Empty action={createButton}>{t('shell.workspaces.empty')}</Empty>
      ) : (
        <Table
          aria-label={t('shell.workspaces.title')}
          columns={columns}
          rows={query.data.items}
          rowKey={(w) => w.metadata.name}
        />
      )}
      <CreateWorkspaceDialog open={creating} onOpenChange={setCreating} />
      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => {
          if (!open) {
            setDeleting(null);
          }
        }}
        title={t('shell.workspaces.deleteTitle')}
        message={t('shell.workspaces.deleteMessage', { name: deleting?.metadata.name ?? '' })}
        onConfirm={() => client.resources.delete({ ...workspaceResource, name: deleting?.metadata.name ?? '' })}
        onDone={() => {
          void queryClient.invalidateQueries({ queryKey: kindKey(workspaceResource) });
        }}
      />
    </Page>
  );
}
