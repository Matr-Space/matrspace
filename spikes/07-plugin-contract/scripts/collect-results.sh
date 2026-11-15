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

# 把 out/ 里报告引用的证据拷进 results/（随分支提交）：用例记录、控制器核对、样式产物大小、类型检查日志与几张截图。
# 拷贝时把本机的绝对路径换成 <spike>。
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT="$ROOT/out"
RES="$ROOT/results"
# peers-check.txt 是手工跑 `pnpm peers check` 记下的，不由本脚本生成，重建 results/ 时保留
peers=""
[[ -f "$RES/logs/peers-check.txt" ]] && peers="$(cat "$RES/logs/peers-check.txt")"
rm -rf "$RES"
mkdir -p "$RES/logs" "$RES/shots"
[[ -n "$peers" ]] && printf '%s\n' "$peers" >"$RES/logs/peers-check.txt"
sanitize() { sed -e "s#$ROOT#<spike>#g" -e "s#$HOME#~#g"; }
for f in router basepath singletons csp react19 styles; do
  [[ -f "$OUT/logs/$f.jsonl" ]] && sanitize <"$OUT/logs/$f.jsonl" >"$RES/logs/$f.jsonl"
done
sanitize <"$OUT/logs/csp-reports.jsonl" >"$RES/logs/csp-reports.jsonl"
for f in "$OUT"/logs/check-*.txt "$OUT"/logs/preset-*.txt "$OUT"/logs/sizes.tsv "$OUT"/logs/typecheck-darwin.txt "$OUT"/logs/typecheck-linux.txt "$OUT"/digests.tsv; do
  sanitize <"$f" >"$RES/logs/$(basename "$f")"
done
grep -E '^\s+(✓|✘)|passed|failed' "$OUT/logs/e2e.txt" | sanitize >"$RES/logs/e2e-summary.txt" || true
cp "$OUT/shots/path2/p2ap2b-list-1440x900-light.diff.png" "$OUT/shots/path2/p2ap2b-detail-1440x900-light.diff.png" "$RES/shots/"
cp "$OUT/shots/lab/perses.png" "$RES/shots/perses.png"
# 复核后补：带全局 at 规则的产物让宿主列表页的标题变红（差异图）
cp "$OUT/shots/path1-global-css/p1-list-atrules-list-1440x900-light.diff.png" "$RES/shots/path1-atrules-list-1440x900-light.diff.png"
for f in widgets-1440x900-light widget-wizard-1440x900-light fleet-1440x900-dark overview-390x844-light; do
  cp "$OUT/shots/path1-plugins/$f.png" "$RES/shots/path1-$f.png"
done
# mf-manifest 的 shared 一节：正常构建、带回退副本、不声明共享，复核后补漏声明一项与高版本回退副本
for v in default fallback noshared omit-sdk omit-react fallback-higher; do
  d=$(awk -F'\t' -v v="$v" '$1=="p1-list" && $2==v {print $3}' "$OUT/digests.tsv")
  node -e "const m=require(process.argv[1]); console.log(JSON.stringify(m.shared.map(s=>({name:s.name,version:s.version,js:s.assets.js.sync.length+s.assets.js.async.length})),null,1))" "$OUT/plugins/p1-list/$d/mf-manifest.json" >"$RES/logs/mf-manifest-shared-p1-list-$v.json"
done
# 复核后补：plugin.json 的 build 一节（构建记录：打进产物的包）
for v in default omit-sdk omit-ui omit-react omit-jsx-runtime noshared fallback; do
  d=$(awk -F'\t' -v v="$v" '$1=="p1-list" && $2==v {print $3}' "$OUT/digests.tsv")
  node -e "console.log(JSON.stringify(require(process.argv[1]).build,null,1))" "$OUT/plugins/p1-list/$d/plugin.json" >"$RES/logs/build-record-p1-list-$v.json"
done
# 不得带出本机路径与验证服务器的连接信息（取自环境变量，不写进仓库）。
leak=("$HOME" "$ROOT")
[[ -n "${MATR_LAB_SSH:-}" ]] && leak+=("${MATR_LAB_SSH}" "${MATR_LAB_SSH#*@}")
for s in "${leak[@]}"; do
  if grep -rIlF -- "$s" "$RES" >/dev/null; then echo "results/ 里有不该出现的路径或地址" >&2; exit 1; fi
done
ls -R "$RES" | head -60
