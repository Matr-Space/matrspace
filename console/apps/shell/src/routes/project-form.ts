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

import {
  defaultEnvironmentNamespace,
  validateDnsLabel,
  validateEnvironmentNamespace,
  type Project,
  type ValidationError,
} from '../api/tenant';

/*
 * 创建项目的表单：名字、显示名、说明与环境列表（环境名 + 集群 + 可选的命名空间）。
 * 校验与 Go 一侧的 CRD 校验一致：环境名至多 20 个字符、至多 16 个环境、命名空间不能是保留的；
 * 另外检查环境名不重复，以及没填命名空间时默认名 <企业空间>-<项目>-<环境名> 不超过 63 个字符。
 */

export interface EnvironmentDraft {
  name: string;
  cluster: string;
  namespace: string;
}

export interface ProjectForm {
  name: string;
  displayName: string;
  description: string;
  environments: EnvironmentDraft[];
}

export interface ProjectFormErrors {
  name?: ValidationError;
  displayName?: ValidationError;
  description?: ValidationError;
  /** 与 environments 一一对应。 */
  environments: { name?: ValidationError; cluster?: ValidationError; namespace?: ValidationError }[];
  /** 整个环境列表的错误（例如超过 16 个）。 */
  environmentList?: ValidationError;
}

export const MAX_ENVIRONMENTS = 16;
export const ENVIRONMENT_NAME_MAX = 20;

export function validateProjectForm(workspace: string, form: ProjectForm): ProjectFormErrors {
  const seen = new Set<string>();
  const environments = form.environments.map((env) => {
    let name = validateDnsLabel(env.name, ENVIRONMENT_NAME_MAX);
    if (name === undefined && seen.has(env.name)) {
      name = { key: 'shell.validation.duplicate' };
    }
    seen.add(env.name);
    const cluster = env.cluster === '' ? { key: 'shell.validation.required' } : undefined;
    let namespace = validateEnvironmentNamespace(env.namespace);
    if (
      namespace === undefined &&
      env.namespace === '' &&
      form.name !== '' &&
      env.name !== '' &&
      defaultEnvironmentNamespace(workspace, form.name, env.name).length > 63
    ) {
      namespace = { key: 'shell.validation.defaultNamespaceTooLong' };
    }
    return { name, cluster, namespace };
  });
  return {
    name: validateDnsLabel(form.name, 63),
    displayName: form.displayName.length > 128 ? { key: 'shell.validation.tooLong', params: { max: 128 } } : undefined,
    description: form.description.length > 1024 ? { key: 'shell.validation.tooLong', params: { max: 1024 } } : undefined,
    environments,
    environmentList:
      form.environments.length > MAX_ENVIRONMENTS
        ? { key: 'shell.validation.tooMany', params: { max: MAX_ENVIRONMENTS } }
        : undefined,
  };
}

export function hasErrors(errors: ProjectFormErrors): boolean {
  return (
    errors.name !== undefined ||
    errors.displayName !== undefined ||
    errors.description !== undefined ||
    errors.environmentList !== undefined ||
    errors.environments.some((e) => e.name !== undefined || e.cluster !== undefined || e.namespace !== undefined)
  );
}

/** 由表单生成要 POST 的 Project；命名空间留空的环境不写 namespace，由控制器取默认名。 */
export function projectFromForm(workspaceNamespace: string, form: ProjectForm): Project {
  return {
    apiVersion: 'tenant.matrspace.com/v1alpha1',
    kind: 'Project',
    metadata: { name: form.name, namespace: workspaceNamespace },
    spec: {
      displayName: form.displayName.trim(),
      description: form.description.trim(),
      environments: form.environments.map((env) => ({
        name: env.name,
        cluster: env.cluster,
        ...(env.namespace === '' ? {} : { namespace: env.namespace }),
      })),
    },
  };
}
