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

import { PLUGIN_API_VERSION, useI18n } from '@matrspace/sdk';
import { Button, Page, Stack } from '@matrspace/ui';
import { Link } from '@tanstack/react-router';

/**
 * 首页占位。
 * TODO(总体设计 4.8；RFC 0003 §9.4)：平台概览由 overviewCard 扩展点的卡片组成。
 */
export function HomePage() {
  const { t } = useI18n();
  return (
    <Page title={t('shell.home.title')} description={t('shell.home.description')}>
      <Stack gap={4} align="start">
        <Button asChild variant="primary">
          <Link to="/clusters">{t('shell.home.viewClusters')}</Link>
        </Button>
        <p className="text-sm text-fg-muted">{t('shell.home.pluginApi', { version: PLUGIN_API_VERSION })}</p>
      </Stack>
    </Page>
  );
}
