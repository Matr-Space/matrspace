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
import { Button, Dialog } from '@matrspace/ui';
import { useMutation } from '@tanstack/react-query';
import type { ReactNode } from 'react';

import { ErrorView } from './error-view';

export interface ConfirmDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: ReactNode;
  message: ReactNode;
  /** 确认按钮的文字；默认“删除”。 */
  confirmLabel?: string;
  /** 执行操作；失败时在对话框里显示错误，不关闭。 */
  onConfirm: () => Promise<unknown>;
  /** 成功之后调用（对话框已关闭）。 */
  onDone?: () => void;
  /** 操作经成员集群路径时为真，403 附上 hub 只读的说明。 */
  cluster?: boolean;
}

/** 危险操作的确认对话框。 */
export function ConfirmDialog({
  open,
  onOpenChange,
  title,
  message,
  confirmLabel,
  onConfirm,
  onDone,
  cluster,
}: ConfirmDialogProps) {
  const { t } = useI18n();
  const mutation = useMutation({
    mutationFn: onConfirm,
    onSuccess: () => {
      onOpenChange(false);
      onDone?.();
    },
  });
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          mutation.reset();
        }
        onOpenChange(next);
      }}
      title={title}
      size="sm"
      footer={
        <>
          <Button
            onClick={() => {
              onOpenChange(false);
            }}
          >
            {t('shell.action.cancel')}
          </Button>
          <Button
            variant="danger"
            disabled={mutation.isPending}
            onClick={() => {
              mutation.mutate();
            }}
          >
            {mutation.isPending ? t('shell.action.working') : (confirmLabel ?? t('shell.action.delete'))}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        <div className="text-md">{message}</div>
        {mutation.error !== null && <ErrorView error={mutation.error} cluster={cluster} />}
      </div>
    </Dialog>
  );
}
