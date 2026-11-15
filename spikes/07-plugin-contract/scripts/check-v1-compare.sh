#!/usr/bin/env bash
# Copyright 2026 The MatrSpace Authors.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# 复核后补：用复核前的控制器核对（提交 79d765b 的 check.mjs）与现在的 check.mjs 核对同一批产物，
# 输出到 out/logs/check-v1-*.txt 与 out/logs/check-*.txt（后者由 build-all.sh 写出）。先运行 build-all.sh。
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT="$ROOT/out"
git -C "$ROOT" show 79d765b:spikes/07-plugin-contract/packages/plugin-build/src/check.mjs >"$OUT/check-v1.mjs"
rm -f "$OUT"/logs/check-v1-*.txt
for nv in p1-list:default p1-list:noshared p1-list:fallback p1-list:fallback-higher p1-list:omit-sdk p1-list:omit-ui \
  p1-list:omit-react p1-list:omit-jsx-runtime p1-list:atrules px-globalcss:default; do
  name=${nv%%:*} variant=${nv#*:}
  node "$OUT/check-v1.mjs" "$OUT/build/$name/$variant" --host-api 0.0.0 --host-tailwind 4.3.5 >"$OUT/logs/check-v1-$name-$variant.txt" 2>&1 || true
done
{
  printf '%-28s %-8s %-8s\n' build v1 now
  for f in "$OUT"/logs/check-v1-p*.txt; do
    b=$(basename "$f" .txt); b=${b#check-v1-}
    printf '%-28s %-8s %-8s\n' "$b" "$(tail -1 "$f")" "$(tail -1 "$OUT/logs/check-$b.txt")"
  done
} | tee "$OUT/logs/check-v1-compare.txt"
