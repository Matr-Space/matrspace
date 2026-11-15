// 宿主页面用的演示数据（不发 API 请求）。
export interface Gadget {
  name: string;
  namespace: string;
  phase: 'Running' | 'Pending' | 'Failed';
  size: string;
  owner: string;
  created: string;
}

export const gadgets: readonly Gadget[] = [
  { name: 'gadget-a', namespace: 'default', phase: 'Running', size: 'small', owner: 'team-a', created: '2026-10-01' },
  { name: 'gadget-b', namespace: 'default', phase: 'Pending', size: 'medium', owner: 'team-b', created: '2026-10-12' },
  { name: 'gadget-c', namespace: 'ops', phase: 'Failed', size: 'large', owner: 'team-a', created: '2026-11-02' },
  { name: 'gadget-d', namespace: 'ops', phase: 'Running', size: 'small', owner: 'team-c', created: '2026-11-08' },
  { name: 'gadget-e', namespace: 'edge', phase: 'Running', size: 'medium', owner: 'team-c', created: '2026-11-10' },
];

/** Gadget 的 JSON Schema（与 CRD 的 openAPIV3Schema 相容的子集），创建表单与 YAML 编辑器共用。 */
export const gadgetSchema = {
  type: 'object',
  required: ['metadata', 'spec'],
  properties: {
    metadata: {
      type: 'object',
      title: 'Metadata',
      required: ['name'],
      properties: {
        name: { type: 'string', title: 'Name', pattern: '^[a-z0-9]([-a-z0-9]*[a-z0-9])?$', maxLength: 63 },
        namespace: { type: 'string', title: 'Namespace', default: 'default' },
      },
    },
    spec: {
      type: 'object',
      title: 'Spec',
      required: ['size', 'replicas'],
      properties: {
        size: { type: 'string', title: 'Size', enum: ['small', 'medium', 'large'] },
        replicas: { type: 'integer', title: 'Replicas', minimum: 1, maximum: 10 },
        paused: { type: 'boolean', title: 'Paused' },
      },
    },
  },
} as const;
