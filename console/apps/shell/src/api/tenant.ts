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

import type { Condition, KubeObject, ResourceRef } from '@matrspace/sdk';

/*
 * 外壳内部的企业空间与项目类型（tenant.matrspace.com/v1alpha1），不进 SDK。
 * 字段与 Go 一侧的 api/tenant/v1alpha1 及 alpha.1 的前后端契约一致。
 * TODO(总体设计 4.1“契约”；RFC 0003 §9.3)：改由 CRD 的 OpenAPI 生成。
 */

const group = 'tenant.matrspace.com';
const version = 'v1alpha1';

/** 企业空间（集群级）。 */
export const workspaceResource: ResourceRef = { group, version, resource: 'workspaces' };

/** 某个企业空间的项目：放在 hub 上该企业空间的命名空间里。 */
export function projectResource(workspaceNamespace: string): ResourceRef {
  return { group, version, resource: 'projects', namespace: workspaceNamespace };
}

/** 企业空间在 hub 上的命名空间的前缀（Go 的 WorkspaceNamespacePrefix）。 */
export const workspaceNamespacePrefix = 'matr-ws-';

/** 环境命名空间上的标签（Go 的 LabelProjectEnvironment 等）。 */
export const labelProjectEnvironment = 'matrspace.com/project-environment';
export const labelWorkspace = 'matrspace.com/workspace';
export const labelProject = 'matrspace.com/project';
export const labelEnvironment = 'matrspace.com/environment';

export interface Workspace extends KubeObject {
  apiVersion: 'tenant.matrspace.com/v1alpha1';
  kind: 'Workspace';
  spec?: { displayName?: string; description?: string };
  status?: { observedGeneration?: number; namespace?: string; conditions?: Condition[] };
}

export interface ProjectEnvironment {
  name: string;
  cluster: string;
  /** 为空时控制器取 <企业空间>-<项目>-<环境名>。 */
  namespace?: string;
}

export interface ProjectEnvironmentStatus {
  name: string;
  cluster: string;
  namespace: string;
  /** Pending、Ready 或 Failed，只供展示。 */
  phase?: string;
  message?: string;
}

export interface Project extends KubeObject {
  apiVersion: 'tenant.matrspace.com/v1alpha1';
  kind: 'Project';
  spec?: { displayName?: string; description?: string; environments?: ProjectEnvironment[] };
  status?: { observedGeneration?: number; conditions?: Condition[]; environments?: ProjectEnvironmentStatus[] };
}

/** 企业空间在 hub 上的命名空间：优先取 status.namespace，没有时按约定推出。 */
export function workspaceNamespace(workspace: string, object?: Workspace): string {
  return object?.status?.namespace ?? `${workspaceNamespacePrefix}${workspace}`;
}

/** 环境命名空间的默认名：<企业空间>-<项目>-<环境名>。 */
export function defaultEnvironmentNamespace(workspace: string, project: string, environment: string): string {
  return `${workspace}-${project}-${environment}`;
}

/** 项目详情里一行环境：spec 与 status 按环境名合并。 */
export interface EnvironmentRow {
  name: string;
  cluster: string;
  namespace: string;
  phase?: string;
  message?: string;
}

/** 按 spec 的顺序列出环境，状态取 status 里同名的一项；status 里多出来的（spec 已删）也列出。 */
export function environmentRows(workspace: string, project: Project): EnvironmentRow[] {
  const statuses = new Map((project.status?.environments ?? []).map((env) => [env.name, env]));
  const rows: EnvironmentRow[] = (project.spec?.environments ?? []).map((env) => {
    const status = statuses.get(env.name);
    statuses.delete(env.name);
    return {
      name: env.name,
      cluster: status?.cluster ?? env.cluster,
      namespace:
        status?.namespace ?? env.namespace ?? defaultEnvironmentNamespace(workspace, project.metadata.name, env.name),
      phase: status?.phase,
      message: status?.message,
    };
  });
  for (const status of statuses.values()) {
    rows.push({ ...status });
  }
  return rows;
}

/** 校验错误：i18n 键与参数。 */
export interface ValidationError {
  key: string;
  params?: Record<string, string | number>;
}

const dnsLabel = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/;

/** DNS-1123 标签：小写字母、数字、“-”，以字母或数字开头结尾，至多 maxLength 个字符。 */
export function validateDnsLabel(value: string, maxLength = 63): ValidationError | undefined {
  if (value === '') {
    return { key: 'shell.validation.required' };
  }
  if (value.length > maxLength) {
    return { key: 'shell.validation.tooLong', params: { max: maxLength } };
  }
  if (!dnsLabel.test(value)) {
    return { key: 'shell.validation.dnsLabel' };
  }
  return undefined;
}

/**
 * 环境命名空间：可以留空（由控制器取默认名）；填写时是 DNS-1123 标签，且不能以 matr-、kube- 开头，
 * 也不能是 default（保留命名空间不能被 Project 引用，与 Go 一侧的校验一致）。
 */
export function validateEnvironmentNamespace(value: string): ValidationError | undefined {
  if (value === '') {
    return undefined;
  }
  const error = validateDnsLabel(value, 63);
  if (error !== undefined) {
    return error;
  }
  if (value === 'default' || value.startsWith('matr-') || value.startsWith('kube-')) {
    return { key: 'shell.validation.reservedNamespace' };
  }
  return undefined;
}

/** 命名空间是不是项目环境命名空间（带 matrspace.com/project-environment: "true"）。 */
export function isEnvironmentNamespace(labels: Readonly<Record<string, string>> | undefined): boolean {
  return labels?.[labelProjectEnvironment] === 'true';
}
