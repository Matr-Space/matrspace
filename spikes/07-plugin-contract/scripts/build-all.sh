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

# 构建验证 7 用到的全部产物，放进 out/：
#   out/host/<变体>/                 宿主：tw-4.3.5、tw-4.3.4、tw-4.3.0（“宿主升级补丁版本”用例）、
#                                    noshim（不替换 monaco-worker-manager 的对照）、dev（React 开发版，看警告）
#   out/plugins/<名>/<digest>/       各插件的产物，digest = sha256(plugin.json)，即网关路径里的那一段
#   out/digests.tsv                  名字、变体、digest 的对照表
#   out/logs/check-*.txt             控制器核对（matr-plugin-check）的输出
#   out/logs/sizes.tsv               各插件样式产物的大小（原始与 gzip）
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT="$ROOT/out"
CHECK="$ROOT/packages/plugin-build/src/check.mjs"
POSTBUILD="$ROOT/packages/plugin-build/src/postbuild.mjs"

rm -rf "$OUT/host" "$OUT/plugins" "$OUT/build" "$OUT/digests.tsv" "$OUT/logs"/check-*.txt
mkdir -p "$OUT/host" "$OUT/plugins" "$OUT/build" "$OUT/logs"
printf 'name\tvariant\tdigest\n' >"$OUT/digests.tsv"
printf 'name\tvariant\tcss_files\tcss_bytes\tcss_gzip_bytes\n' >"$OUT/logs/sizes.tsv"

echo "== host"
for tw in 4.3.5 4.3.4 4.3.0; do
  (cd "$ROOT/host" && SPIKE_HOST_TW=$tw SPIKE_HOST_DIST="$OUT/host/tw-$tw" pnpm exec rsbuild build >"$OUT/logs/build-host-tw-$tw.log" 2>&1)
  echo "host tw-$tw ok"
done
# 对照：不替换 monaco-worker-manager（monaco-yaml 与 monaco 0.57 的接口不兼容，与 CSP 无关）
(cd "$ROOT/host" && SPIKE_NO_MONACO_SHIM=true SPIKE_HOST_DIST="$OUT/host/noshim" pnpm exec rsbuild build >"$OUT/logs/build-host-noshim.log" 2>&1)
echo "host noshim ok"
# 对照（复核后补）：共享策略改为 version-first，与插件的高版本回退副本一起用
(cd "$ROOT/host" && SPIKE_HOST_SHARE_STRATEGY=version-first SPIKE_HOST_DIST="$OUT/host/version-first" pnpm exec rsbuild build >"$OUT/logs/build-host-version-first.log" 2>&1)
echo "host version-first ok"
# 开发模式的宿主（React 开发版，输出弃用与兼容性警告），只用于 React 19 兼容性的观察
(cd "$ROOT/host" && SPIKE_HOST_MODE=development SPIKE_HOST_DIST="$OUT/host/dev" pnpm exec rsbuild build >"$OUT/logs/build-host-dev.log" 2>&1)
echo "host dev ok"

# build_plugin <名> <变体> [环境变量 ...]
build_plugin() {
  local name=$1 variant=$2
  shift 2
  local dist="$OUT/build/$name/$variant"
  (
    cd "$ROOT/plugins/$name"
    rm -f .matr-build.json .matr-bundled.json
    env "$@" SPIKE_DIST="$dist" pnpm exec rsbuild build >"$OUT/logs/build-$name-$variant.log" 2>&1
    # postbuild 退出码 3：构建预设按第一条样式路的规则拒绝了样式产物（plugin.json 已写出，产物留作反例）
    rc=0
    env "$@" SPIKE_DIST="$dist" node "$POSTBUILD" >>"$OUT/logs/build-$name-$variant.log" 2>&1 || rc=$?
    if [[ $rc -eq 3 ]]; then
      echo "build preset: css rejected" >>"$OUT/logs/build-$name-$variant.log"
      grep -A20 'plugin css rejected' "$OUT/logs/build-$name-$variant.log" >"$OUT/logs/preset-$name-$variant.txt" || true
    elif [[ $rc -ne 0 ]]; then
      exit $rc
    fi
  )
  local digest="sha256:$(shasum -a 256 "$dist/plugin.json" | cut -d' ' -f1)"
  mkdir -p "$OUT/plugins/$name"
  cp -R "$dist" "$OUT/plugins/$name/$digest"
  printf '%s\t%s\t%s\n' "$name" "$variant" "$digest" >>"$OUT/digests.tsv"
  # 样式产物大小：全部 .css 的原始字节数与逐个 gzip -9 后的字节数之和
  local files=0 raw=0 gz=0
  while IFS= read -r -d '' f; do
    files=$((files + 1))
    raw=$((raw + $(wc -c <"$f")))
    gz=$((gz + $(gzip -9 -c "$f" | wc -c)))
  done < <(find "$dist" -name '*.css' -print0)
  printf '%s\t%s\t%s\t%s\t%s\n' "$name" "$variant" "$files" "$raw" "$gz" >>"$OUT/logs/sizes.tsv"
  # 控制器核对：宿主的插件 API 0.0.0、Tailwind 4.3.5
  node "$CHECK" "$dist" --host-api 0.0.0 --host-tailwind 4.3.5 >"$OUT/logs/check-$name-$variant.txt" 2>&1 || true
  echo "$name $variant $digest"
}

echo "== plugins"
build_plugin p1-list default
build_plugin p1-form default
build_plugin p1-cards default
build_plugin p2-a tw-4.3.5
build_plugin p2-b tw-4.3.5
build_plugin p2-a tw-4.3.4 SPIKE_PLUGIN_TW=4.3.4
build_plugin p2-b tw-4.3.4 SPIKE_PLUGIN_TW=4.3.4
build_plugin p2-a tw-4.3.0 SPIKE_PLUGIN_TW=4.3.0
build_plugin p2-b tw-4.3.0 SPIKE_PLUGIN_TW=4.3.0
build_plugin p2-a tw-4.2.4 SPIKE_PLUGIN_TW=4.2.4
# 反例（只用于核对与 CSP 用例）
build_plugin p1-list fallback SPIKE_BUNDLE_SHARED=true
build_plugin p1-list noshared SPIKE_NO_SHARED=true
build_plugin p1-list getpublicpath "SPIKE_GET_PUBLIC_PATH=return '/plugins/p1-list/fixed/'"
build_plugin p1-list defaultcss SPIKE_DEFAULT_CSS_NAMES=true
build_plugin p1-form defaultcss SPIKE_DEFAULT_CSS_NAMES=true
# 复核后补的反例：
# - 共享清单里只漏一项（其余照常 import: false），核对清单法、构建记录法、产物法各自能不能查出
build_plugin p1-list omit-sdk SPIKE_OMIT_SHARED=@matrspace/sdk
build_plugin p1-list omit-ui SPIKE_OMIT_SHARED=@matrspace/ui
build_plugin p1-list omit-react SPIKE_OMIT_SHARED=react
build_plugin p1-list omit-jsx-runtime SPIKE_OMIT_SHARED=react/jsx-runtime
# - 回退副本宣称比宿主高的版本（react 系 19.99.0，sdk、ui 0.0.1）
build_plugin p1-list fallback-higher SPIKE_BUNDLE_SHARED=true SPIKE_FALLBACK_HIGHER=true
# - 第一条路的插件带全局样式（普通 CSS 文件里的 @property、@layer、@font-face、元素选择器；CSS Modules 里的
#   后代选择器与改写令牌）：构建预设退出码 3，控制器拒绝；产物照样生成，端到端用例看它对宿主的影响
build_plugin px-globalcss default

# 复核者的反例（复核后补）：p1-list 的正常产物只在样式文件末尾追加三条 at 规则（@property 改宿主令牌、
# 全局 @font-face、@layer），改写 plugin.json 里的 sha256。复核前的 check.mjs 跳过全部 at 规则，会接受它。
tamper_src=$(awk -F'\t' '$1=="p1-list" && $2=="default"{print $3}' "$OUT/digests.tsv")
node "$ROOT/scripts/tamper-css.mjs" "$OUT/plugins/p1-list/$tamper_src" "$OUT/build/p1-list/atrules" \
  "@property --matr-color-fg{syntax:'<color>';inherits:false;initial-value:red}@font-face{font-family:'Inter';src:local('Arial')}@layer utilities{}"
tamper_digest="sha256:$(shasum -a 256 "$OUT/build/p1-list/atrules/plugin.json" | cut -d' ' -f1)"
cp -R "$OUT/build/p1-list/atrules" "$OUT/plugins/p1-list/$tamper_digest"
printf '%s\t%s\t%s\n' p1-list atrules "$tamper_digest" >>"$OUT/digests.tsv"
node "$CHECK" "$OUT/build/p1-list/atrules" --host-api 0.0.0 --host-tailwind 4.3.5 >"$OUT/logs/check-p1-list-atrules.txt" 2>&1 || true
echo "p1-list atrules $tamper_digest"

# 同一份产物换一个 digest 目录（内容不变，只有路径不同），核对产物里没有写死的基路径
src_digest=$(awk -F'\t' '$1=="p1-list" && $2=="default"{print $3}' "$OUT/digests.tsv")
cp -R "$OUT/plugins/p1-list/$src_digest" "$OUT/plugins/p1-list/sha256:0000000000000000000000000000000000000000000000000000000000000000"
printf '%s\t%s\t%s\n' p1-list copy "sha256:0000000000000000000000000000000000000000000000000000000000000000" >>"$OUT/digests.tsv"

echo "== done"
column -t -s $'\t' "$OUT/digests.tsv"
