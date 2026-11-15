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

import type { MessageCatalog } from '@matrspace/sdk';

/*
 * 外壳的内置文字。键一律以 "shell." 开头，与插件的 "<扩展名>." 前缀分开（RFC 0003 §10.5）。
 * TODO(RFC 0003 §3.8、§10.5)：内置键的前缀要列入保留的扩展名，避免某个扩展取名 shell 后覆盖内置文字。
 */

const zhCN = {
  'shell.product': 'MatrSpace',
  'shell.nav.label': '主导航',
  'shell.nav.home': '首页',
  'shell.nav.clusters': '集群',
  'shell.locale.label': '语言',
  'shell.locale.zh-CN': '中文',
  'shell.locale.en': 'English',

  'shell.home.title': '欢迎使用 MatrSpace',
  'shell.home.description': '多集群 Kubernetes 平台的控制台。当前是脚手架阶段的占位页面。',
  'shell.home.viewClusters': '查看集群',
  'shell.home.pluginApi': '插件 API 版本：{version}',

  'shell.clusters.title': '集群',
  'shell.clusters.description': '平台纳管的全部集群。',
  'shell.clusters.placeholderNotice': '平台 Cluster 的字段待 RFC 评审，这里只显示名称与 agent 连接状态。',
  'shell.clusters.loading': '加载中…',
  'shell.clusters.error': '加载失败：{message}',
  'shell.clusters.empty': '暂无集群',
  'shell.clusters.col.name': '名称',
  'shell.clusters.col.agent': 'agent 连接',
  'shell.clusters.agent.True': '已连接',
  'shell.clusters.agent.False': '未连接',
  'shell.clusters.agent.Unknown': '未知',

  'shell.notFound.title': '页面不存在',
  'shell.notFound.description': '你访问的地址不存在，或者提供它的插件已停用。',
  'shell.notFound.backHome': '返回首页',
} as const;

export type ShellMessageKey = keyof typeof zhCN;

// 用类型保证英文与中文的键一一对应，漏译在类型检查时就会报错。
const en: Record<ShellMessageKey, string> = {
  'shell.product': 'MatrSpace',
  'shell.nav.label': 'Main navigation',
  'shell.nav.home': 'Home',
  'shell.nav.clusters': 'Clusters',
  'shell.locale.label': 'Language',
  'shell.locale.zh-CN': '中文',
  'shell.locale.en': 'English',

  'shell.home.title': 'Welcome to MatrSpace',
  'shell.home.description': 'Console of the multi-cluster Kubernetes platform. This is a scaffold placeholder page.',
  'shell.home.viewClusters': 'View clusters',
  'shell.home.pluginApi': 'Plugin API version: {version}',

  'shell.clusters.title': 'Clusters',
  'shell.clusters.description': 'All clusters managed by the platform.',
  'shell.clusters.placeholderNotice':
    'The fields of the platform Cluster are pending RFC review; only the name and agent connection are shown.',
  'shell.clusters.loading': 'Loading…',
  'shell.clusters.error': 'Failed to load: {message}',
  'shell.clusters.empty': 'No clusters',
  'shell.clusters.col.name': 'Name',
  'shell.clusters.col.agent': 'Agent connection',
  'shell.clusters.agent.True': 'Connected',
  'shell.clusters.agent.False': 'Disconnected',
  'shell.clusters.agent.Unknown': 'Unknown',

  'shell.notFound.title': 'Page not found',
  'shell.notFound.description': 'The address does not exist, or the plugin that provides it has been disabled.',
  'shell.notFound.backHome': 'Back to home',
};

export const shellMessages = {
  'zh-CN': zhCN,
  en,
} as const satisfies MessageCatalog;
