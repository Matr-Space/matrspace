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

import type { ApiClient, KubeObject, ObjectList, ResourceRef } from '@matrspace/sdk';

/*
 * 概览页的计数：先取一页（limit=1），用 continue 与 remainingItemCount 算出总数；
 * apiserver 没有给 remainingItemCount 时（例如带选择器的请求）再取一次完整的列表。
 */

/** 由第一页推出总数；推不出时返回 undefined。 */
export function countFromFirstPage(list: ObjectList<KubeObject>): number | undefined {
  if (list.metadata.continue === undefined || list.metadata.continue === '') {
    return list.items.length;
  }
  if (typeof list.metadata.remainingItemCount === 'number') {
    return list.items.length + list.metadata.remainingItemCount;
  }
  return undefined;
}

export async function countResources(client: ApiClient, ref: ResourceRef): Promise<number> {
  const first = await client.resources.list(ref, { limit: 1 });
  return countFromFirstPage(first) ?? (await client.resources.list(ref)).items.length;
}
