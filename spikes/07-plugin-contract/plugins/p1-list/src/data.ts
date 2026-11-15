export interface Widget {
  name: string;
  namespace: string;
  status: 'Ready' | 'Progressing' | 'Failed';
  replicas: number;
  image: string;
  created: string;
}

export const widgets: readonly Widget[] = [
  { name: 'alpha', namespace: 'team-a', status: 'Ready', replicas: 3, image: 'registry.example/alpha:1.4.2', created: '2026-10-02' },
  { name: 'bravo', namespace: 'team-a', status: 'Progressing', replicas: 1, image: 'registry.example/bravo:0.9.0', created: '2026-10-11' },
  { name: 'charlie', namespace: 'team-b', status: 'Failed', replicas: 0, image: 'registry.example/charlie:2.0.0', created: '2026-11-01' },
  { name: 'delta', namespace: 'team-b', status: 'Ready', replicas: 5, image: 'registry.example/delta:3.1.0', created: '2026-11-09' },
];
