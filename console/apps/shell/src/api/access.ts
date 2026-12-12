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

import { useApiClient, type AccessReviewAttributes, type ApiClient } from '@matrspace/sdk';
import { useQueries, useQuery } from '@tanstack/react-query';

/*
 * 按权限显示操作（长连接规格 W12）：创建、编辑、删除、扩缩、回滚等按钮按 SelfSubjectAccessReview 的
 * 结果显示，不再按 kinds.ts 里写死的“只读”。
 *
 * 这是界面提示，不是授权：经网关的请求真实结果是“用户的 RBAC ∩ impersonator 的上限”，自查只反映前者
 * （RFC 0001 §9.2）。所以
 * - 自查请求失败（网关不可用、自查本身被拒等）一律按“允许”处理：按钮照常显示，由服务端裁决；
 * - 自查说允许、服务端仍拒绝时，页面照常显示 403 的错误。
 */

/** 结果缓存一分钟：权限很少变，同一页面上的多个按钮、来回切换页面都不重复发请求。 */
export const ACCESS_STALE_TIME = 60_000;

/** 缓存键：集群、命名空间、组、资源、子资源、动词、名字，缺省的写空串。不在 'res' 前缀之下，资源变更不让它失效。 */
export function accessKey(attrs: AccessReviewAttributes): unknown[] {
  return [
    'access',
    attrs.cluster,
    attrs.namespace ?? '',
    attrs.group,
    attrs.resource,
    attrs.subresource ?? '',
    attrs.verb,
    attrs.name ?? '',
  ];
}

/** 发一次自查；请求失败按“允许”处理（见文件头）。 */
export async function reviewOrAllow(client: ApiClient, attrs: AccessReviewAttributes): Promise<boolean> {
  try {
    return await client.authorization.review(attrs);
  } catch {
    return true;
  }
}

/**
 * 当前用户能否做这个动作。attrs 为 undefined 时不检查（例如列表页没选命名空间、无从知道创建到哪里），
 * 返回 undefined；检查进行中同样返回 undefined。调用方一般只在结果为 true 时显示操作，免得按钮先出现再消失。
 */
export function useCan(attrs: AccessReviewAttributes | undefined): boolean | undefined {
  const client = useApiClient();
  const query = useQuery({
    queryKey: attrs === undefined ? ['access', 'none'] : accessKey(attrs),
    queryFn: () => (attrs === undefined ? Promise.resolve(true) : reviewOrAllow(client, attrs)),
    enabled: attrs !== undefined,
    staleTime: ACCESS_STALE_TIME,
    // 失败已在 queryFn 里按允许处理，不会进入重试。
    retry: false,
  });
  return attrs === undefined ? undefined : query.data;
}

/**
 * 几个检查都允许时为 true，任一不允许为 false，还有没回来的为 undefined（例如进终端要 pods/exec 的
 * get 与 create 两个检查，resources/actions.ts 的 execAttributes）。缓存与失败的处理同 useCan。
 */
export function useCanAll(list: readonly AccessReviewAttributes[] | undefined): boolean | undefined {
  const client = useApiClient();
  const results = useQueries({
    queries: (list ?? []).map((attrs) => ({
      queryKey: accessKey(attrs),
      queryFn: () => reviewOrAllow(client, attrs),
      staleTime: ACCESS_STALE_TIME,
      retry: false,
    })),
  });
  if (list === undefined || list.length === 0) {
    return undefined;
  }
  if (results.some((r) => r.data === false)) {
    return false;
  }
  return results.every((r) => r.data === true) ? true : undefined;
}
