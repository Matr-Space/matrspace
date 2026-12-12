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

/*
 * Secret 的值默认不显示：列表与详情只给出键，点“显示”才把 base64 解码成文本；
 * YAML 页签默认显示遮住值的版本（值与 last-applied 注解都遮住），显示之后才能编辑（否则保存时会把遮罩写回去）。
 */

/** 遮住值时显示的占位。 */
export const MASK = '******';

/** base64 解码成 UTF-8 文本；不是合法 base64 时返回 undefined。二进制内容按 UTF-8 尽力解码。 */
export function decodeBase64(value: string): string | undefined {
  try {
    const binary = atob(value.replace(/\s+/g, ''));
    const bytes = Uint8Array.from(binary, (ch) => ch.charCodeAt(0));
    return new TextDecoder('utf-8', { fatal: false }).decode(bytes);
  } catch {
    return undefined;
  }
}

/**
 * 带着整份清单的注解：kubectl apply（客户端模式）把上一次应用的清单原样写进去，Secret 的 stringData 明文或
 * data 的 base64 都在里面，遮住 data 不遮它等于没遮。
 */
export const LAST_APPLIED_ANNOTATION = 'kubectl.kubernetes.io/last-applied-configuration';

/** 返回一份 data、stringData 的值与 last-applied 注解都换成遮罩的副本；不是 Secret 时原样返回。 */
export function maskSecret<T extends KubeObject>(object: T): T {
  if (object.kind !== 'Secret') {
    return object;
  }
  const masked = structuredClone(object) as T & { data?: Record<string, string>; stringData?: Record<string, string> };
  for (const field of ['data', 'stringData'] as const) {
    const values = masked[field];
    if (values !== undefined) {
      masked[field] = Object.fromEntries(Object.keys(values).map((key) => [key, MASK]));
    }
  }
  const annotations = masked.metadata.annotations;
  if (annotations !== undefined && Object.hasOwn(annotations, LAST_APPLIED_ANNOTATION)) {
    annotations[LAST_APPLIED_ANNOTATION] = MASK;
  }
  return masked;
}
