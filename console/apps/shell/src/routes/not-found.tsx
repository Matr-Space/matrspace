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
import { Button, Page } from '@matrspace/ui';
import { Link } from '@tanstack/react-router';

/** 宿主的“页面不存在”。插件停用后访问其路径也落到这里（RFC 0003 §9.6 判定标准第 4 项）。 */
export function NotFoundPage() {
  const { t } = useI18n();
  return (
    <Page title={t('shell.notFound.title')} description={t('shell.notFound.description')}>
      <Button asChild>
        <Link to="/">{t('shell.notFound.backHome')}</Link>
      </Button>
    </Page>
  );
}
