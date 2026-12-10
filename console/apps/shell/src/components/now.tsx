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

import { createContext, useContext, useEffect, useState, type ReactNode } from 'react';

/*
 * 共享的“现在”：相对时间每 30 秒刷新一次。整个外壳只有一个定时器，不让每个单元格各开一个。
 */

const NowContext = createContext<number | null>(null);

export function NowProvider({ intervalMs = 30_000, children }: { intervalMs?: number; children?: ReactNode }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const id = setInterval(() => {
      setNow(Date.now());
    }, intervalMs);
    return () => {
      clearInterval(id);
    };
  }, [intervalMs]);
  return <NowContext value={now}>{children}</NowContext>;
}

/** 当前时间（毫秒）；在 NowProvider 之外调用时取首次渲染时的时间。 */
export function useNow(): number {
  const [fallback] = useState(() => Date.now());
  return useContext(NowContext) ?? fallback;
}
