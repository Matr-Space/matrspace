// 实验页把结果写进 data-testid="lab-result"（JSON），端到端用例读取。
import { Card } from '@matrspace/ui';

export function LabResult({ value }: { value: unknown }) {
  return (
    <Card title="结果">
      <pre data-testid="lab-result" className="text-sm whitespace-pre-wrap">
        {JSON.stringify(value, null, 2)}
      </pre>
    </Card>
  );
}
