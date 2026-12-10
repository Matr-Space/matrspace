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

import { createLineSplitter, readLines } from './lines';

describe('按行拼接', () => {
  it('跨块的半行留到下一块', () => {
    const s = createLineSplitter();
    expect(s.push('hel')).toEqual([]);
    expect(s.push('lo\nwor')).toEqual(['hello']);
    expect(s.push('ld\n')).toEqual(['world']);
    expect(s.flush()).toEqual([]);
  });

  it('一块里多行、空行与 \\r\\n', () => {
    const s = createLineSplitter();
    expect(s.push('a\r\n\r\nb\nc')).toEqual(['a', '', 'b']);
    expect(s.push('')).toEqual([]);
    expect(s.flush()).toEqual(['c']);
    expect(s.flush()).toEqual([]);
  });

  it('\\r 与 \\n 落在两块里', () => {
    const s = createLineSplitter();
    expect(s.push('x\r')).toEqual([]);
    expect(s.push('\ny')).toEqual(['x']);
    expect(s.flush()).toEqual(['y']);
  });
});

/** 把若干块字节做成一个流式响应。 */
function streamResponse(chunks: Uint8Array[]): Response {
  const stream = new ReadableStream<Uint8Array>({
    start(controller) {
      for (const chunk of chunks) {
        controller.enqueue(chunk);
      }
      controller.close();
    },
  });
  return new Response(stream);
}

describe('readLines', () => {
  it('逐块读取，多字节字符跨块也能正确解码', async () => {
    const bytes = new TextEncoder().encode('第一行\n第二行\n末尾');
    // 在“第”字的三个字节中间切开。
    const response = streamResponse([bytes.slice(0, 2), bytes.slice(2, 11), bytes.slice(11)]);
    const batches: string[][] = [];
    await readLines(response, (lines) => batches.push(lines));
    expect(batches.flat()).toEqual(['第一行', '第二行', '末尾']);
  });

  it('中止后安静地结束', async () => {
    const controller = new AbortController();
    const stream = new ReadableStream<Uint8Array>({
      start(c) {
        c.enqueue(new TextEncoder().encode('a\n'));
      },
      pull() {
        // 不再产生数据，模拟 follow 的长连接；中止时让读取失败。
        return new Promise((_, reject) => {
          controller.signal.addEventListener('abort', () => {
            reject(new DOMException('aborted', 'AbortError'));
          });
        });
      },
    });
    const lines: string[] = [];
    const done = readLines(new Response(stream), (batch) => lines.push(...batch), controller.signal);
    await new Promise((resolve) => setTimeout(resolve, 10));
    controller.abort();
    await expect(done).resolves.toBeUndefined();
    expect(lines).toEqual(['a']);
  });
});
