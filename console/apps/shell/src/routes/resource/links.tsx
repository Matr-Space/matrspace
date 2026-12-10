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

import type { KubeObject } from '@matrspace/sdk';
import { Link } from '@tanstack/react-router';
import type { ReactNode } from 'react';

import type { ResourceKind } from '../../resources/kinds';

const linkClass = 'font-medium text-primary hover:underline';

/** 指向对象详情页的链接：带命名空间的对象把命名空间放进路径。 */
export function ObjectLink({
  cluster,
  kind,
  object,
  children,
}: {
  cluster: string;
  kind: ResourceKind;
  object: KubeObject;
  children?: ReactNode;
}) {
  const { name, namespace } = object.metadata;
  if (kind.namespaced && namespace !== undefined) {
    return (
      <Link
        to="/clusters/$cluster/namespaces/$namespace/$resource/$name"
        params={{ cluster, namespace, resource: kind.resource, name }}
        className={linkClass}
      >
        {children ?? name}
      </Link>
    );
  }
  return (
    <Link to="/clusters/$cluster/$resource/$name" params={{ cluster, resource: kind.resource, name }} className={linkClass}>
      {children ?? name}
    </Link>
  );
}

/** 指向命名空间详情页的链接。 */
export function NamespaceLink({ cluster, namespace }: { cluster: string; namespace: string }) {
  return (
    <Link
      to="/clusters/$cluster/$resource/$name"
      params={{ cluster, resource: 'namespaces', name: namespace }}
      className="text-fg hover:text-primary hover:underline"
    >
      {namespace}
    </Link>
  );
}
