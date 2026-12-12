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

import { describe, expect, it } from 'vitest';

import { createAttributes, execAttributes, objectActionAttributes } from './actions';

const target = { cluster: 'member-1', group: 'apps', resource: 'deployments', namespace: 'shop' };

describe('操作与动词', () => {
  it('编辑、删除、扩缩、回滚各自的动词与子资源，与控制台实际发出的请求一致', () => {
    expect(objectActionAttributes(target, 'web', 'update')).toEqual({ ...target, verb: 'update', subresource: undefined, name: 'web' });
    expect(objectActionAttributes(target, 'web', 'delete')).toEqual({ ...target, verb: 'delete', subresource: undefined, name: 'web' });
    // 扩缩是 PATCH …/scale。
    expect(objectActionAttributes(target, 'web', 'scale')).toEqual({ ...target, verb: 'patch', subresource: 'scale', name: 'web' });
    // 回滚是对工作负载本身的 PATCH（JSON 补丁或策略合并补丁）。
    expect(objectActionAttributes(target, 'web', 'rollback')).toEqual({ ...target, verb: 'patch', subresource: undefined, name: 'web' });
  });

  it('创建不带名字；集群级资源不带命名空间', () => {
    expect(createAttributes(target)).toEqual({ ...target, verb: 'create' });
    expect(createAttributes({ cluster: 'host', group: '', resource: 'namespaces' })).toEqual({
      cluster: 'host',
      group: '',
      resource: 'namespaces',
      namespace: undefined,
      verb: 'create',
    });
  });

  it('进终端要 pods/exec 的 get（WebSocket）与 create（SPDY）两个检查', () => {
    expect(execAttributes('host', 'shop', 'web-0')).toEqual([
      { cluster: 'host', namespace: 'shop', group: '', resource: 'pods', subresource: 'exec', verb: 'get', name: 'web-0' },
      { cluster: 'host', namespace: 'shop', group: '', resource: 'pods', subresource: 'exec', verb: 'create', name: 'web-0' },
    ]);
  });
});
