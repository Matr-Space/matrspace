// xterm.js 6（总体设计 4.8 的容器终端）：DOM 渲染器，写入一段带颜色的文本。
import '@xterm/xterm/css/xterm.css';

import { Page, Stack } from '@matrspace/ui';
import { Terminal } from '@xterm/xterm';
import { useEffect, useRef, useState } from 'react';

import { LabResult } from './result';

export default function XtermLab() {
  const ref = useRef<HTMLDivElement>(null);
  const [state, setState] = useState<unknown>(null);
  useEffect(() => {
    if (ref.current === null) return;
    const term = new Terminal({ cols: 60, rows: 8, convertEol: true });
    try {
      term.open(ref.current);
      term.write('\x1b[32mhello\x1b[0m from xterm\r\n$ kubectl get pods\r\n', () => {
        // DOM 渲染器在下一帧才更新行内容。
        window.setTimeout(() => {
          const rows = ref.current?.querySelector('.xterm-rows')?.textContent ?? '';
          setState({ ok: rows.includes('hello from xterm'), rows: rows.slice(0, 80) });
        }, 300);
      });
    } catch (e) {
      setState({ ok: false, exception: String(e) });
    }
    return () => {
      term.dispose();
    };
  }, []);
  return (
    <Page title="xterm.js">
      <Stack gap={4}>
        <div ref={ref} data-testid="xterm" />
        <LabResult value={state} />
      </Stack>
    </Page>
  );
}
