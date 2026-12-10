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

/**
 * 把分块到达的文本拼成完整的行：流式读取（Pod 日志的 follow）时每块可能在行中间断开，
 * 未结束的半行留到下一块再输出。行尾的 \r\n 与 \n 都认，输出的行不带换行符。
 */
export interface LineSplitter {
  /** 送入一块文本，返回这块凑成的完整行（可能为空）。 */
  push(chunk: string): string[];
  /** 流结束时调用：返回剩下的半行（没有时为空），并清空缓冲。 */
  flush(): string[];
}

export function createLineSplitter(): LineSplitter {
  let pending = '';
  return {
    push(chunk) {
      if (chunk === '') {
        return [];
      }
      const text = pending + chunk;
      const parts = text.split('\n');
      // split 之后最后一段是没有换行符结尾的半行（整块以 \n 结尾时为空串）。
      pending = parts.pop() ?? '';
      return parts.map(stripCR);
    },
    flush() {
      const rest = pending;
      pending = '';
      return rest === '' ? [] : [stripCR(rest)];
    },
  };
}

function stripCR(line: string): string {
  return line.endsWith('\r') ? line.slice(0, -1) : line;
}

/**
 * 逐块读取响应体并按行回调，直到流结束。signal 中止时安静地返回（不抛 AbortError）。
 * 响应没有流式的 body 时（例如某些测试替身）退回读取全文。
 */
export async function readLines(
  response: Response,
  onLines: (lines: string[]) => void,
  signal?: AbortSignal,
): Promise<void> {
  const splitter = createLineSplitter();
  const emit = (lines: string[]) => {
    if (lines.length > 0) {
      onLines(lines);
    }
  };
  try {
    if (response.body === null) {
      const text = await response.text();
      emit(splitter.push(text));
      emit(splitter.flush());
      return;
    }
    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    try {
      for (;;) {
        const { done, value } = await reader.read();
        if (done) {
          break;
        }
        emit(splitter.push(decoder.decode(value, { stream: true })));
      }
      emit(splitter.push(decoder.decode()));
      emit(splitter.flush());
    } finally {
      reader.releaseLock();
    }
  } catch (error) {
    if (signal?.aborted === true) {
      return;
    }
    throw error;
  }
}
