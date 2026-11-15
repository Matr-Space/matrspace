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

# 类型分发的验证（RFC 0003 §9.3、§17 验证 7 第 1 点）：
# 1. sdk、ui 用 tsc 产出 dist（含 .d.ts），与 plugin-build 一起 pnpm pack 成 tarball（发布时的形态）；
# 2. 在 out/typecheck-run/ 建一个与原型 workspace 无关的项目，只装这三个 tarball 与公共源上的 react 类型；
# 3. 拷入四个参照插件的源码（p1-list、p1-form、p1-cards、p2-a），用 tsc 做类型检查：skipLibCheck 开、关各一次。
# 不使用 Module Federation 的 dts 插件，不从网络或运行时拉取类型。
# 用法：scripts/typecheck-dist.sh [pack|run|all]（默认 all）。run 只做第 2、3 步（远端机器上用）。
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT="$ROOT/out"
RUN="$OUT/typecheck-run"
step="${1:-all}"

if [[ "$step" == pack || "$step" == all ]]; then
  rm -rf "$OUT/tarballs"
  mkdir -p "$OUT/tarballs"
  for p in sdk ui; do
    (cd "$ROOT/packages/$p" && rm -rf dist && pnpm exec tsc -p tsconfig.build.json)
  done
  for p in sdk ui plugin-build; do
    (cd "$ROOT/packages/$p" && pnpm pack --pack-destination "$OUT/tarballs" >/dev/null)
  done
  rm -rf "$RUN"
  mkdir -p "$RUN/plugins"
  cp -R "$ROOT/typecheck/." "$RUN/"
  cp -R "$OUT/tarballs" "$RUN/tarballs"
  for p in p1-list p1-form p1-cards p2-a; do
    mkdir -p "$RUN/plugins/$p"
    cp -R "$ROOT/plugins/$p/src" "$RUN/plugins/$p/src"
  done
  ls -la "$RUN/tarballs"
fi

if [[ "$step" == run || "$step" == all ]]; then
  cd "$RUN"
  {
    echo "== platform: $(uname -sm), node $(node --version), pnpm $(pnpm --version)"
    pnpm install --ignore-workspace 2>&1 | tail -3
    echo "== d.ts resolved for @matrspace/sdk and @matrspace/ui"
    node -e "for (const p of ['@matrspace/sdk','@matrspace/ui']) { const j=require('./node_modules/'+p+'/package.json'); console.log(p, JSON.stringify(j.exports['.'])) }"
    echo "== @mf-types present: $(find . -name '@mf-types' -not -path './node_modules/.pnpm/*' | wc -l | tr -d ' ')"
    echo "== tsc (skipLibCheck: true)"
    pnpm exec tsc -p tsconfig.json --listFiles | grep -E '@matrspace/(sdk|ui|plugin-build)/' | sed -E 's#.*node_modules/#node_modules/#' | sort | head -40
    pnpm exec tsc -p tsconfig.json && echo "RESULT skipLibCheck=true: PASS"
    echo "== tsc (skipLibCheck: false)"
    if pnpm exec tsc -p tsconfig.strict-lib.json > strict-lib.log 2>&1; then echo "RESULT skipLibCheck=false: PASS"; else echo "RESULT skipLibCheck=false: FAIL"; head -40 strict-lib.log; fi
  } 2>&1 | tee "typecheck-$(uname -s | tr 'A-Z' 'a-z').log"
fi
