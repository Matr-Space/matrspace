# 限时验证 07：前端插件契约（样式、类型分发、CSP 下的表单库与编辑器）

| | |
|---|---|
| 对应 | 总体设计 11.1 第 7 项（D 线） |
| 相关章节 | 总体设计 4.7（共享清单）、4.8（控制台：CSP、技术栈、插件样式约定、SDK）、第 14 节第 4 项；RFC 0003 §9.2、§9.3、§9.5、§9.6、§9.7、§10.2、§10.4、§17 验证 7 |
| 日期 | 2026-11-15（同日按独立复核的意见修订，见文末“附：复核意见的处理”） |
| 分支 | `spike/07-plugin-contract`（提交 4e56511、5d730a3、79d765b，复核后 31ba672、bc92c87），原型在 `spikes/07-plugin-contract/`，证据在其中的 `results/` |
| 结论 | 样式取**第一条路**；类型随 npm 包分发在 macOS、Linux 上成立，Windows 没有环境，**追加验证点 1 未完成**；表单库保留 RJSF v6，但校验器必须从 `@rjsf/validator-ajv8` 换成解释执行的校验器；编辑器保留 Monaco，monaco-yaml 需要一处与 CSP 无关的适配；TanStack Router 保留；资源基路径可在运行时注入；共享模块副本的核对要**清单法、构建记录法、产物特征法三法并用**（复核前的“清单 + 产物特征”两法漏掉了只漏声明 sdk 或 react 的插件）；第一条路的样式核对要覆盖 at 规则、自定义属性与 `var()`（复核前只看选择器，漏掉全局 `@property`）；Perses 能作为宿主内部依赖嵌入。把握：样式取舍、路由、基路径、CSP 高；类型分发中（缺 Windows）；共享副本的核对中；Perses 中（上游声明只支持 React 18） |

## 1. 要回答的问题

照录总体设计 11.1 第 7 项：

- 要回答的问题：样式走哪条路；类型如何分发；表单库与编辑器要不要换。

“做什么”里另有几点，本报告逐条给出结果（第 5 节）：

- 运行时加载的插件与 Tailwind v4 的样式约定：两条样式路各做一个示例插件（含 `@property` 重复注册与 layer 顺序）。
- 类型分发：参照插件只依赖 npm 包自带的 `.d.ts` 完成类型检查，在 Linux、macOS、Windows 的开发环境都通过，不使用运行时拉取的类型。
- React 19 单例下计划复用的第三方组件（RJSF v6 等）是否兼容。
- 表单库与编辑器在 `script-src 'self'`（不放开 `unsafe-eval`）下是否可用。
- 按 RFC 0003 初稿另验四点：Module Federation 2.x 清单能否读出共享模块是否带副本；路由库四项；资源基路径；Perses 前端组件能否在 `script-src 'self'` 下嵌入。

## 2. 事先定下的判定标准

**总体设计 11.1 第 7 项**（照录）：

- 4.8 的 CSP 不放宽：在 `script-src 'self'` 下不可用的表单库或编辑器即更换。
- 两条样式路的取舍标准开始前由 D 线写明。RFC 0003 初稿给出了这份标准的草案，含截图对比的做法与“表达力不通过”的定义，交 D 线确认（RFC 0003 第 17 节）。

**RFC 0003 §17 验证 7**（照录要点）：

- 截图对比的做法：三类页面（资源列表、资源详情、多步创建表单）× 两种视口（1440×900、390×844）× 两种主题（亮、暗），共 12 张；逐张比较像素，差异像素占比不超过 0.1%（初值）算“没有差异”。
- 第一条路通过，要同时满足：用宿主组件、布局原语与 CSS Modules 写出三个参照插件（列表加详情页、多步创建表单、概览卡片网格），不写全局样式；加载这三个插件前后，宿主页面的 12 张截图都没有差异；每个插件的样式产物压缩后不超过 30 KiB（初值）。
- 第二条路通过，要同时满足：宿主加两个各自构建（Tailwind v4、不含全局重置、同一次版本）的插件，按两种加载顺序加载，宿主与两个插件的截图都没有差异（检查 `@property` 重复注册与 layer 顺序）；宿主升级 Tailwind 补丁版本后，旧插件不需要重建；插件产物能读出它用的 Tailwind 版本，控制器据此拒绝次版本不一致的插件。
- “表达力不通过”：D 线的设计师为三个参照插件各给一份设计稿；任一个插件不写全局样式、不改宿主组件的内部样式就做不出它的设计稿，即为不通过。
- 取舍：第一条路全部通过取第一条；第一条在表达力上不通过、第二条通过取第二条；第一条只因体积不通过仍取第一条；两条都不通过仍取第一条，扩充布局原语。
- 追加验证点 1–5：类型分发三平台（Linux、macOS、Windows 都通过）；Module Federation 清单能否读出副本，读不出时改查产物特征；路由按 §9.6 四项（深链接、前进后退、懒加载、停用后移除，四项都通过保留 TanStack Router，任一项不通过即更换）；资源基路径由宿主在运行时注入 `/plugins/<名>/<digest>/`，懒加载的分块与字体都从这个路径取到；Perses 前端组件在 `script-src 'self'`、不放开 `unsafe-eval` 下工作。

两处如实记录：

- 没有找到 D 线确认这份草案的记录。本项按 RFC 0003 §17 的草案原样执行，没有改动阈值。
- 总体设计没有定义“可用”。本报告按下面的含义判定（拿到结果之前定下，但不是事先登记的标准）：在该 CSP 下，表单库的字段级校验与提交、编辑器的编辑、schema 校验标记与补全都正常，且没有因为被 CSP 拦截而失效的功能。被拦截但被库自己捕获、功能不受影响的违规报告，记录但不算不可用。

## 3. 环境与版本

| 组件 | 版本 | 来源 |
|---|---|---|
| Node、pnpm | 24.14.0、11.17.0 | 本机与验证服务器上已装的版本 |
| React、react-dom | 19.3.1 | npm 公共源，按脚手架的 catalog |
| TypeScript | 6.0.3 | 同上 |
| Rsbuild、Rspack | 2.3.2、2.3.2（@rsbuild/plugin-react 2.1.1） | 同上 |
| Module Federation | @module-federation/rsbuild-plugin、enhanced、runtime 2.9.3 | 同上 |
| TanStack Router | 1.170.46 | 同上 |
| TanStack Table | 9.3.1（设计系统内部） | 同上 |
| radix-ui | 1.8.1 | 同上 |
| Tailwind CSS | 4.3.5（宿主默认）；4.3.4、4.3.0、4.2.4（版本矩阵，各自一个 `toolchains/tw-<版本>`） | 同上 |
| RJSF | @rjsf/core、utils、validator-ajv8 6.11.1（ajv 8.20.0） | 同上 |
| @cfworker/json-schema | 4.1.6 | 同上 |
| monaco-editor、monaco-yaml | 0.57.0、5.5.1（monaco-worker-manager 2.0.1） | 同上 |
| @xterm/xterm | 6.0.0 | 同上 |
| Perses | @perses-dev/dashboards、plugin-system、components、client 0.55.1；prometheus-plugin 0.59.1；timeseries-chart-plugin 0.14.1；随之 @mui/material 6.5.0、@emotion/react 11.14.0、@tanstack/react-query 4.44.0、zod 4.6.7、echarts 5.5.0、use-query-params 2.2.2 | 同上 |
| postcss | 8.5.33（控制器核对样式产物用的解析器，复核后用上） | 同上 |
| Playwright | 1.65.1；浏览器用本机已装的 Google Chrome 157.0.8103.52（`channel: 'chrome'`，无头），没有下载浏览器 | npm 公共源 |
| pixelmatch、pngjs | 8.0.0、7.0.0 | npm 公共源 |

环境因素：

- 主体在这台 Mac 上运行（macOS 26.6.2，arm64）。原型网关监听本机 127.0.0.1:20700。
- 验证服务器（Ubuntu 26.04，x86_64）只用于 Linux 上的类型检查，工作目录 `~/validations/v07/`，从 npm 公共源安装。没有用 kind、虚拟机与 docker。
- **服务器上 corepack 的默认 pnpm 被本项改了，没有恢复。** 第一次在服务器上运行时检查项目没写 `packageManager`，corepack 取了 pnpm 12.21.0，并把它记成默认版本：`~/.cache/node/corepack/lastKnownGood.json` 的修改时间是 15:23:26 UTC，本项工作目录的创建时间是 15:23:22。此后服务器上不带 `packageManager` 字段的项目运行 `pnpm` 都得到 12.21.0，不是约定的 11.17.0；修订时（16:53 UTC）再查仍是这样。服务器上找到的两个 `node_modules`（本项的类型检查项目、仓库同步目录里的 `console/`）都是 11.17.0 建的，没有找到用 12.21.0 建的。恢复要改服务器的全局状态，可能影响并行的其他验证，本项不自行恢复，交主编决定（命令：`corepack install -g pnpm@11.17.0`）。补上 `pnpm@11.17.0` 后重跑，下文的 Linux 结果都是 11.17.0 的。
- 没有 Windows 环境。
- 截图只在同一台机器、同一个浏览器里对比；没有测 Safari 与 Firefox。

## 4. 做了什么

原型是一个独立的 pnpm workspace（`spikes/07-plugin-contract/`），没有改脚手架。

| 部分 | 路径 | 内容 |
|---|---|---|
| sdk、ui | `packages/sdk`、`packages/ui` | 复制自 `console/packages`，补了路由原语（`Link`、`useNavigate`、`useParams`、`useSearch`、`PluginRoutes`）、布局原语与组件（`Grid`、`Card`、`Text`、`Badge`、`Notice`、`DescriptionList`、`Steps`、`Tabs`、`Table`、表单控件）、`SchemaForm`（RJSF v6）与 `YamlEditor`（Monaco + monaco-yaml），后两者按需加载。复核后：两个包的入口各加一个副本标记，入口列入 `package.json` 的 `sideEffects`（第 5.7 节） |
| 构建预设 | `packages/plugin-build` | Rsbuild + Module Federation 2.x；五个共享模块单例且 `import: false`；`assetPrefix: 'auto'`；CSS Modules 类名带插件名前缀；`dts: false`；`postbuild.mjs` 生成 `plugin.json`（files 的 sha256、构建信息）。复核后：构建时按打包器的模块图写出构建记录（`plugin.json` 的 `build.bundledPackages`）；`postbuild.mjs` 按第一条路的样式规则核对产物，不通过时构建失败（退出码 3）。`check.mjs` 与 `css-rules.mjs` 是控制器安装时核对的原型 |
| 宿主 | `host` | Module Federation 宿主（共享清单五项，`shareStrategy: 'loaded-first'`，路由库不共享）；启动时从网关取 UIPlugin 列表，逐个取 `plugin.json`、核对插件 API 范围，以 `/plugins/<名>/<digest>/mf-manifest.json` 登记 remote，把 `route` 挂成 TanStack Router 的通配路由；三类宿主页面（资源列表、资源详情、多步创建表单）与 CSP 实验页（`/console/lab/*`） |
| Perses | `packages/perses-embed` | 宿主内部依赖：`ViewDashboard` + 时序面板 + Prometheus 查询，插件静态打包（`dynamicImportPluginLoader`），数据源由平台注入、指向同源的模拟接口 |
| 参照插件 | `plugins/p1-list`、`p1-form`、`p1-cards` | 第一条路：列表加详情页（含 `resourceTab`）、多步创建表单、概览卡片网格（含 `overviewCard`）；只用宿主组件、布局原语与 CSS Modules（只引用 `--matr-*` 令牌）；三个插件的样式文件同名、都有 `.card` 类；p1-list 带一个字体文件。各插件的探针（核对单例用）复核后改为按名字导入 `useState`（原来是 `import * as React`，会把 react 的全部导出留在产物里，第 5.7 节） |
| Tailwind 插件 | `plugins/p2-a`、`p2-b` | 第二条路：各自构建，只导入 Tailwind 的 theme 与 utilities（不含 preflight），layer 顺序与宿主相同，主题只映射设计令牌 |
| 全局样式反例 | `plugins/px-globalcss`（复核后补） | 第一条路的写法但带全局样式：普通 CSS 文件里的 `@property`（改宿主令牌）、`@layer`、`@font-face`（family `Inter`）、`h1` 选择器；CSS Modules 里的后代选择器 `.wrap button`、改写令牌 `--matr-space-3`、引用 `--tw-shadow` |
| 网关 | `gateway/server.mjs` | 所有响应带 CSP `script-src 'self'`（不含 `unsafe-eval`）、`worker-src 'self'`、`style-src 'self' 'unsafe-inline'`、`report-uri`；只提供已启用、未暂停的插件里 `plugin.json` 的 files 列出的文件，Content-Type 白名单加 `nosniff`；状态文件切换插件集合、宿主版本、去掉 CSP（对照）、只报告的严格 `style-src`（观察）。网关不做控制器的核对，反例产物照样提供，用来观察它们对宿主的影响 |
| 构建 | `scripts/build-all.sh` | 宿主六份（Tailwind 4.3.5、4.3.4、4.3.0；不替换 monaco-worker-manager 的对照；`version-first` 共享策略的对照（复核后补）；开发模式）；插件 21 份（含版本矩阵与反例），另把 p1-list 拷到一个假的 digest 目录、做一份只追加 at 规则的篡改副本（`scripts/tamper-css.mjs`）；每份跑一次 `check.mjs` |
| 复核前后对照 | `scripts/check-v1-compare.sh`（复核后补） | 用提交 79d765b 的 `check.mjs` 与现在的 `check.mjs` 核对同一批产物 |
| 端到端 | `e2e/*.spec.ts` | 31 个用例：路由四项与 503、资源基路径、单例（含复核后补的两组反例）、CSP、React 19 开发模式警告、截图对比、全局样式反例对宿主的影响 |
| 类型分发 | `typecheck/`、`scripts/typecheck-dist.sh`、`scripts/typecheck-remote.sh` | sdk、ui 产出 `.d.ts` 后与 plugin-build 一起 `pnpm pack`；在与 workspace 无关的项目里只装这三个 tarball 与公共源上的 react 类型，拷入四个参照插件的源码跑 `tsc`（`skipLibCheck` 开、关各一次）；复核后补反例 `typecheck/negative/src/Bad.tsx`（必须报错） |

反例与对照（都在 `scripts/build-all.sh` 与 `e2e/` 里）：插件自带共享模块的回退副本（版本与宿主相同；复核后补宣称更高版本的一份）、插件不声明共享、共享清单只漏 sdk、ui、react、react/jsx-runtime 中的一项（复核后补）、宿主改用 `version-first`（复核后补）、用 Module Federation 的 `getPublicPath`、CSS Modules 用默认类名、样式产物追加全局 at 规则（复核后补）、全局样式插件 px-globalcss（复核后补）、Tailwind 4.2.4 构建的插件、去掉 CSP、不替换 monaco-worker-manager。

复核后改了 sdk、ui（副本标记）与探针，宿主与全部插件因此重新构建；第 5 节的结果都来自修订后的这一次完整运行（构建、两平台类型检查、31 个端到端用例全部通过）。与修订前相比，截图、CSP、路由、React 19、样式产物大小的数字都没有变化，只有 digest 与分块的哈希名变了。

## 5. 结果

### 5.1 CSP 下的表单库与编辑器（总体设计的标准）

| 对象 | 判定 | 证据（`results/logs/csp.jsonl`、`csp-reports.jsonl`） |
|---|---|---|
| RJSF v6 + `@rjsf/validator-ajv8` | **不满足** | ajv 在运行时用 `new Function` 编译 schema，被拦下（`script-src`、blocked-uri `eval`）。校验器不抛异常，返回一条错误，内容是 CSP 的报错文字，没有任何字段级错误；控制台 `Error compiling schema`。对照：同一页面去掉 CSP，返回 3 条字段错误（name 的 pattern、size 的 enum、replicas 的 minimum） |
| RJSF v6 + 解释执行的校验器（`@cfworker/json-schema` 适配，`packages/ui/src/internal/csp-safe-validator.ts`） | 满足 | 字段级错误正确（“String does not match pattern.”、“0 is less than 1.”），填入合法值后提交成功；0 条 CSP 违规，0 个未捕获异常 |
| Monaco 0.57 + monaco-yaml 5.5.1（带适配） | 满足 | 两个 worker 都是同源文件（`/console/static/js/async/` 下）；schema 校验给出 2 个标记（size 不在枚举内、replicas 小于 1）；补全给出 `paused`；0 条违规，没有异常 |
| xterm.js 6 | 满足 | DOM 渲染器写入的文本正确渲染；0 条违规 |
| 宿主与插件的主要页面（9 个地址加详情页的插件页签与 YAML 页签） | 满足 | 每页 0 条违规，网关没有收到报告，没有未捕获异常；Module Federation 运行时、TanStack Router、Radix、TanStack Table 在默认配置下都不触发 `eval` |

另外三点：

- **monaco-yaml 的适配与 CSP 无关**。monaco-yaml 5.5.1（2026-06）早于 monaco-editor 0.56（2026-07）。0.56 改了包的 exports，并把公开的 `editor.createWebWorker` 改成只接受 `{ worker, host, keepIdleModels }`；monaco-yaml 依赖的 monaco-worker-manager 2.0.1 仍传 `{ moduleId, label, createData }`，worker 端报 `Missing requestHandler or method: doValidation`，校验与补全都不工作。对照：不替换时去掉 CSP，同样 0 个标记、同样的报错（`monaco-noshim-no-csp`）。适配是两处构建别名加一个 40 行的文件（`packages/ui/src/internal/monaco-worker-manager.js`，照 monaco 0.57 内部 `createWebWorker` 的做法先发 `ignore` 再发 `createData`）。
- **`style-src`**。网关另以只报告的方式下发 `style-src 'self'`：Monaco（`<style>` 元素与 style 属性）、xterm（`<style>` 元素）、Perses 用的 emotion（`<style>` 元素）都在运行时插入内联样式；宿主页面、三个参照插件与 SchemaForm 没有。总体设计只定了 `script-src`，`style-src` 不放开 `'unsafe-inline'` 时这三者要改用 nonce 或别的做法（本项没有测 nonce）。
- 构建产物都没有内联脚本（`inlineScripts: false`），worker 用 `new Worker(new URL(...))` 产出同源文件，`worker-src 'self'` 足够。

### 5.2 React 19 单例与第三方组件

| 项 | 判定 | 证据（`results/logs/singletons.jsonl`） |
|---|---|---|
| 插件拿到的 React、SDK、ui 是宿主的实例 | 满足 | 三个参照插件的 `useState`、`sdkInstanceId`、`uiInstanceId` 都与宿主相同；共享作用域里 react、react-dom、react-dom/client、react/jsx-runtime、sdk、ui 各只有宿主登记的一个版本 |
| 插件自带回退副本（不写 `import: false`），版本与宿主相同或更高（复核后补：react 系宣称 19.99.0，sdk、ui 宣称 0.0.1） | 宿主实例仍胜出 | `loaded-first` 与 `version-first`（复核后补的宿主对照）两种策略、两种版本共四组，`useState`、SDK、ui 三项都与宿主相同。更高版本的那份在共享作用域里登记为 “19.99.0 from matr_plugin_p1_list”“0.0.1 from matr_plugin_p1_list”，但没有被加载；同一流程（列表页 + 详情页的插件页签）里正常构建、回退副本、高版本回退副本的插件请求都是 12 个，回退副本的分块没有被下载 |
| 插件不声明共享 | 插件用了自己的 React | `useContext` 读到 null（跨实例 hook），宿主的错误边界显示“插件暂不可用”，宿主其余部分正常 |
| 共享清单只漏一项（复核后补） | 漏哪项就用自己的那份 | 漏 sdk：插件页面报 `usePluginRouteBase must be used within a plugin route`（副本里没有宿主设的上下文），显示“插件暂不可用”；漏 ui：页面正常渲染，但 `uiInstanceId` 与宿主不同；漏 react：页面正常渲染，但 `useState` 与宿主不同（这个插件的代码几乎不直接调用 hook，所以没有崩；直接调用的就会像“不声明共享”那样崩，推断）；漏 react/jsx-runtime：页面正常，三项都相同（jsx-runtime 产出的元素对象靠全局的 `Symbol.for` 识别，与宿主的 react-dom 兼容，推断）。SDK 与 ui 的副本标记在运行时计数：漏 sdk 时 sdk 为 2、漏 ui 时 ui 为 2，其余为 1 |
| 第三方组件在 React 19.3.1 下 | 满足 | 开发模式的宿主（React 开发版）打开 10 个页面（三类宿主页面、三个插件页面、SchemaForm、Monaco、xterm、Perses），React 与各库的警告 0 条、错误 0 条（`results/logs/react19.jsonl`）。RJSF 6.11.1、TanStack Table 9.3.1、radix-ui 1.8.1 的 peer 声明都含 React 19 |
| Perses 0.55 | 能运行，上游未声明支持 | 全部 `@perses-dev/*` 的 peer 是 `react ^18.3.0`，use-resize-observer 9.1.0 是 `16.8.0 - 18`（`results/logs/peers-check.txt`）；在 19.3.1 下渲染、取数正常，开发模式无警告 |

回退副本为什么没有顶替（依据源码，推断）：Module Federation 2.9.3 的 `@module-federation/runtime-core/dist/utils/share.cjs` 里，`version-first` 的查找从先登记的版本开始，当前选中的版本已经加载时不再换成更高的版本；`loaded-first` 优先已加载的版本。本原型的宿主在登记任何插件之前就加载了五个共享模块，所以两种策略下都是宿主的实例。宿主还没有加载某个共享模块时插件的高版本能否顶替，没有测。

开发模式里唯一的警告来自原型自己：插件路由同时挂 `/widgets` 与 `/widgets/$` 时 TanStack Router 提示模板重复；改成只挂 `/widgets/$`（它也匹配 `/widgets`）后为 0。

### 5.3 样式：第一条路

| 标准 | 判定 | 证据 |
|---|---|---|
| 三个参照插件只用宿主组件、布局原语与 CSS Modules，不写全局样式 | 满足 | 按控制器的同一套规则（`packages/plugin-build/src/css-rules.mjs`，复核后补全，规则见下）核对：选择器 16、4、12 个，每一段都带 `.<插件名>__` 类；at 规则只有 p1-list 的 `@font-face`（两份样式文件各一，family `p1-list-inter`）与 p1-form 的一条 `@media`；`var()` 36、9、14 处，全是宿主令牌清单里有的 `--matr-*`；没有声明自定义属性（`results/logs/styles.jsonl` 的 `path1-selectors`、`check-p1-*-default.txt`）。没有修改宿主组件的内部样式（组件不接受 `className` 与 `style`） |
| 加载三个插件前后，宿主页面 12 张截图没有差异 | 满足 | 12 张全部 0 个差异像素（`styles.jsonl` 的 `path1`）。“加载前”= 插件已登记、导航里有入口，但代码与样式都没加载（核对文档里没有插件样式表）；“加载后”= 先进入三个插件的全部页面（含概览卡片与资源页签），三个插件的样式表都在文档里，再站内跳回宿主页面 |
| 每个插件的样式产物压缩后不超过 30 KiB | 满足 | gzip -9 后 1118、342、639 字节（`results/logs/sizes.tsv`） |
| 表达力 | **无法判定** | 没有 D 线设计师给出的设计稿。三个参照插件按原型自己定的界面做出，截图在 `results/shots/path1-*.png` |

一处要写进构建预设的约束：Rsbuild 默认的 CSS Modules 类名（`[local]-[hash:base64:6]`）在两个插件里对同一个相对路径、同名的类生成相同的名字（p1-list 与 p1-form 的 `.card` 都是 `card-PTKTNN`），两个插件的样式会互相覆盖。构建预设把插件名放进类名（`p1_list__card-PTKTNN`）后不撞。默认命名的两个构建，构建预设（退出码 3）与控制器都拒绝。

**核对规则的漏洞与补全（复核后补）。** 复核前的 `check.mjs` 只核对选择器以 `.<插件名>__` 开头，跳过全部 at 规则，也不看声明。复核者在 p1-list 的正常产物末尾追加三条 at 规则即通过了核对，宿主页面的文字变红。修订后控制器与构建预设共用 `css-rules.mjs`（postcss 解析）：

- 选择器：每个复合选择器（组合符之间的一段）在括号外都带 `.<插件名>__` 类。`.p1_list__a button`、`.p1_list__a > *`、`:root`、`h1` 都不行：宿主组件不接受 `className`，插件的类到不了宿主元素上，所以这条规则同时管住了“不改宿主组件的内部样式”。
- at 规则用白名单：`@media`、`@supports`、`@container`、`@starting-style` 递归核对其中的规则；`@font-face` 的 family 与 `@keyframes` 的名字必须以插件名开头；其余一律拒绝，含 `@property`、`@layer`、`@import`、`@namespace`、`@page`、`@counter-style`、`@font-feature-values`、`@font-palette-values`、`@scope`、`@view-transition`、`@position-try` 与不认识的 at 规则。
- 自定义属性：只能声明以插件名开头的；声明 `--matr-*`（在插件元素上改设计令牌会改到其中渲染的宿主组件）或别的名字都拒绝。
- `var()`：只能引用宿主令牌清单里的 `--matr-*` 或插件自己的自定义属性。“只能引用设计令牌”能核对的就是这一条；字面的颜色与长度不禁止。

| 产物 | 复核前的 `check.mjs` | 修订后（构建预设 / 控制器） | 加载后宿主列表页的 `h1`（1440×900 亮色） |
|---|---|---|---|
| p1-list 正常 | 接受 | 接受 | `rgb(29, 33, 41)` 不变，0 个差异像素 |
| p1-list 只追加 `@property --matr-color-fg{…inherits:false;initial-value:red}`、`@font-face{font-family:'Inter'…}`、`@layer utilities{}`（复核者的反例，`scripts/tamper-css.mjs`） | **接受** | 控制器拒绝：两份样式文件里这三条各一处，共 6 处（篡改发生在构建之后，构建预设看不到） | 变成 `rgb(255, 0, 0)`，差异 0.41% |
| px-globalcss | 拒绝（只因为 `h1`） | 构建预设退出码 3、控制器拒绝，7 处：`@property`、`@layer`、`@font-face 'Inter'`、`h1`、声明 `--matr-space-3`、引用 `--tw-shadow`、`.wrap button` | 变成 `rgb(255, 0, 0)`，`letter-spacing` 由 `normal` 变成 `1px`，差异 0.41% |

证据：`results/logs/check-v1-compare.txt`、`check-p1-list-atrules.txt`、`check-px-globalcss-default.txt`、`preset-*.txt`、`styles.jsonl` 的 `path1-global-css`、`results/shots/path1-atrules-list-1440x900-light.diff.png`。变红的原因：`@property` 把令牌注册成不继承、初值为红，宿主在 `:root` 上设的值到不了 `h1`。三个参照插件没有这类 at 规则，“不写全局样式”的判定不受影响；受影响的是建议给控制器的核对项（第 7 节）。

### 5.4 样式：第二条路

| 标准 | 判定 | 证据 |
|---|---|---|
| 两个插件按两种顺序加载，宿主与两个插件的截图都没有差异 | **不满足** | 40 张里 8 张超过 0.1%：宿主资源列表页 15.11%（亮）、15.64%（暗），资源详情页 0.74%（亮）、0.93%（暗），都在 1440×900，两种顺序结果相同；390×844 与两个插件自己的页面都是 0 |
| 宿主升级 Tailwind 补丁版本后，旧插件不需要重建 | 满足（测了两组） | 插件用 4.3.4 构建、宿主 4.3.4 → 4.3.5：20 张 0 差异；插件用 4.3.0 构建、宿主 4.3.0 → 4.3.5：20 张 0 差异。其中 4.3.0 与 4.3.5 的产物文本不同（`calc(var(--spacing) * 1)` 改成 `var(--spacing)`，`@supports` 条件里 `margin-trim:inline` 改成 `block`），画面没有变化；4.3.4 与 4.3.5 只差版权注释 |
| 插件产物能读出 Tailwind 版本，控制器拒绝次版本不一致的 | 满足 | 构建预设设 `legalComments: 'inline'`，产物 CSS 首行保留 `/*! tailwindcss v4.x.y */`；`check.mjs` 比对声明的版本与 CSS 里的版本，4.2.4 构建的插件被拒绝（`tailwind plugin 4.2.4 vs host 4.3.5`），4.3.x 接受 |

差异的原因（`results/shots/p2ap2b-list-1440x900-light.diff.png`）：宿主的网格写成 `grid-cols-1 md:grid-cols-2`（`Grid` 原语是 `grid-cols-1 sm:grid-cols-2 xl:grid-cols-4`），插件 A 自己的页面也用了 `grid-cols-1`。插件的 `.grid-cols-1` 进了同名的 `utilities` layer，排在宿主那条 `@media` 里的 `md:grid-cols-2` 之后，选择器权重相同，后者被覆盖：宽屏下宿主的网格塌成一列。详情页 `DescriptionList` 的 `grid-template-columns` 从 `563px 563px` 变成 `1150px`；窄屏本来就是一列，所以没有差异。工具类的类名是全局的，同一 layer 里后加载的同名规则改变了宿主上同时带响应式变体的元素，这与插件的加载顺序无关，两个插件都用同一版本也照样发生。

`@property` 重复注册与 layer 顺序本身在 Chrome 里没有造成差异（两个插件与宿主同一版本，注册内容相同；layer 声明顺序相同）。另记录：不含 preflight 的 Tailwind 产物仍有全局选择器，`@layer properties` 里的 `*, :before, :after, ::backdrop`（包在只对 Safari、Firefox 生效的 `@supports` 里）与 `@layer theme` 里的 `:root, :host` 变量（`results/logs/styles.jsonl` 的 `path2-selectors`）。

### 5.5 样式的取舍

第一条路除表达力无法判定外全部通过；第二条路不通过。按 RFC 0003 §17 的取舍规则，不论表达力的结论如何都取第一条（表达力通过时“全部通过”；不通过时“两条都不通过”）。

### 5.6 类型分发

| 平台 | 判定 | 证据 |
|---|---|---|
| macOS（arm64） | 满足 | `skipLibCheck` 为 true、false 两次都通过；反例报 TS2339、TS2322（`results/logs/typecheck-darwin.txt`） |
| Linux（x86_64） | 满足 | 同上（`results/logs/typecheck-linux.txt`） |
| Windows | **无法判定** | 没有 Windows 环境 |

- 检查项目只装三个 tarball（sdk、ui 的 `exports` 经 `publishConfig` 改成 `{ types: ./dist/index.d.ts, default: ./dist/index.js }`）与公共源上的 react、@types/react；`tsc --listFiles` 显示类型来自 `node_modules/@matrspace/{sdk,ui}/dist/*.d.ts` 与 `@matrspace/plugin-build/src/client.d.ts`（CSS Modules 与字体的模块声明）。
- 没有 `@mf-types` 目录；Module Federation 配置 `dts: false`，清单的 `metaData.types` 各字段为空，运行时不拉类型。
- 反例（复核后写进 `scripts/typecheck-dist.sh`，源码 `typecheck/negative/src/Bad.tsx`）：读平台作用域的 `scope.cluster`、给 `Button` 传 `className`，两个平台都报 `TS2339: Property 'cluster' does not exist on type 'Scope'` 与 `TS2322: … Property 'className' does not exist on type 'IntrinsicAttributes & ButtonProps'`，说明检查确实用到了这些 `.d.ts`。复核前这个反例是手工做的，没有记录；两份日志也因为扩展名 `.log` 被仓库的 `.gitignore` 忽略，没有进分支，现已改为 `.txt` 提交。
- 复核后 sdk、ui 改过（副本标记），tarball 重新打包，两个平台都重跑了一次。
- 追加验证点 1 要求三个平台都通过。现在是两个平台通过、一个无法判定，**这一项没有完成**，不按“通过”处理。

### 5.7 共享模块是否带副本：清单能读出多少，怎样核对

**清单能读出，但只对声明为共享的模块**；漏声明的模块不出现在清单里，要靠另外两法。复核前的结论“清单 + 产物特征两法并用、把握高”不成立：复核者构建的“只漏 sdk”的插件两法都通过；修订时又发现“只漏 react”的插件也两法都通过。

逐个构建（都是 p1-list；“复核前”= 提交 79d765b 的 `check.mjs`，`results/logs/check-v1-*.txt`；其余列是修订后的 `check.mjs`，`check-p1-list-*.txt`）：

| 构建 | 清单的 `shared` | 清单法 | 构建记录法 | 产物法 | 复核前 | 修订后 |
|---|---|---|---|---|---|---|
| 正常（五项 `import: false`） | 四项（插件实际用到的 react、react/jsx-runtime、sdk、ui），`version`、`assets` 都为空 | 通过 | 通过（只有 Module Federation 运行时的 5 个包） | 通过 | 接受 | 接受 |
| 回退副本（版本相同 / 更高） | 五项，`version` 有值（19.3.1 或 19.99.0、0.0.0 或 0.0.1），`assets.js` 列出分块 | 拒绝 | 拒绝（sdk、ui、react-dom、react） | 拒绝（五项） | 拒绝 | 拒绝 |
| 不声明共享 | 空 | **通过（漏报）** | 拒绝（同上四个包） | 拒绝（react、jsx-runtime、sdk、ui） | 拒绝（但 sdk 没有查出） | 拒绝 |
| 只漏 sdk | 三项 | **通过（漏报）** | 拒绝（`@matrspace/sdk@0.0.0`） | 拒绝（副本标记） | **接受** | 拒绝 |
| 只漏 ui | 四项（含 react-dom） | **通过（漏报）** | 拒绝 | 拒绝（副本标记）；样式一项也拒绝（打进了 Monaco 的样式） | 拒绝 | 拒绝 |
| 只漏 react | 三项 | **通过（漏报）** | 拒绝（`react@19.3.1`） | 拒绝（`isPureReactComponent=!0`） | **接受** | 拒绝 |
| 只漏 react/jsx-runtime | 三项 | **通过（漏报）** | 拒绝（`react@19.3.1`，jsx-runtime 在 react 包里） | 拒绝（元素对象的字面量） | 拒绝 | 拒绝 |

复核前的产物法为什么漏：它找的特征会被摇树去掉。sdk 的特征是 `useScope` 的报错文字，插件不用 `useScope` 时就不在产物里；react 的特征是 `__CLIENT_INTERNALS…=` 这个导出赋值，插件只按名字导入几个函数时被去掉。复核前“不声明共享”能查出 react，一部分是因为探针用了 `import * as React`，把 react 的全部导出留在了产物里；探针改成按名字导入后，复核前的特征就查不出“只漏 react”的构建（修订时先用旧探针、再用新探针各构建一次核对过）。

修订后的三法：

- **清单法**（不变）：清单里出现的共享项 `version` 为空、`assets` 为空。
- **构建记录法**（新）：构建预设在构建结束时读打包器的模块图（进了分块的模块，含被合并进别的模块的），按每个模块的真实路径找到所属的包名与版本，写进 `plugin.json` 的 `build.bundledPackages`（`results/logs/build-record-p1-list-*.json`）。控制器拒绝其中有 react、react-dom、@matrspace/sdk、@matrspace/ui 的插件，也拒绝没有这份记录的插件。它与摇树无关：模块只要进了分块就列出。局限：记录由构建预设自己写，控制器不能独立核实它与产物一致；不用构建预设的插件因为没有记录被拒绝。
- **产物法**（改）：sdk 与 ui 的入口各加一个副本标记（字符串 `matr-module-copy:@matrspace/sdk` 等，写在入口的顶层语句里），入口列入 `package.json` 的 `sideEffects`，所以只要包里任何代码被打进产物，标记就在；它同时在运行时计数（第 5.2 节，漏 sdk 时计数为 2）。react 系没法加标记，改用模块顶层必然执行的写法：`isPureReactComponent=!0`（PureComponent 原型上的标记，react-dom 只读它）、hooks 分派对象 `{H:null,…}`、元素对象的字面量、react-dom 的内部键。这仍是尽力而为：例子是压缩器已经把分派对象里没用到的 `A:null` 删掉了（`{H:null,T:null,S:null}`），这类写法会随压缩器与 React 版本变。

把握：**中**。七种构建都被修订后的核对拒绝、正常构建都接受；但构建记录是自报的，react 系的特征依赖压缩器，“只漏 react-dom”没有测（参照插件都不直接导入 react-dom，react-dom 只经 ui 进来）。这些核对防的是受信作者的失误，不防有意绕过。

### 5.8 路由：TanStack Router 四项

| 项 | 判定 | 证据（`results/logs/router.jsonl`） |
|---|---|---|
| 深链接 | 满足 | 直接打开 `/console/widgets/bravo`、`/console/widgets?q=ch`、`/console/widget-wizard`、`/console/fleet` 都正确渲染；插件内不存在的子路径落到 SDK 提供的宿主“页面不存在” |
| 前进后退 | 满足 | 宿主页 → 插件列表（查询参数 `q=a`）→ 插件详情 → 后退两次 → 前进两次，每一步页面与输入框的值正确；另在两个插件之间往返 |
| 懒加载 | 满足 | 首页只取了插件的 `plugin.json`；进入插件列表页才取 `mf-manifest.json`、`remoteEntry.js`、暴露模块的分块与样式、字体；进入详情页才取详情的分块；另外两个插件除 `plugin.json` 外一个文件都没取 |
| 停用后移除 | 满足 | 状态改为停用后重新加载，原路径得到宿主的“页面不存在”，导航项消失，网关对它的文件返回 404，其他插件不受影响；暂停（撤销）效果相同；重新启用后恢复 |

另测：插件的 `plugin.json` 返回 503 时宿主其余页面正常，加载器记录 `plugin.json: HTTP 503`。原型的做法是不显示这个插件，没有做 RFC 0003 §9.5 写的“暂不可用”占位。

插件只用 SDK 的路由原语，不导入路由库；宿主经一个适配器把原语接到 TanStack Router 上（`host/src/router.tsx`）。路由库不进共享清单，原型照此运行正常。

### 5.9 资源基路径

| 项 | 判定 | 证据（`results/logs/basepath.jsonl`） |
|---|---|---|
| 产物不写死基路径 | 满足 | 三个插件的 JS、CSS、JSON 产物里没有 `/plugins/`、目录 digest 与 `/console/`；清单 `metaData.publicPath` 为 `auto` |
| 懒加载的分块与字体从 `/plugins/<名>/<digest>/` 取到 | 满足 | 插件的全部请求（3 个 JS、1 个 CSS、1 个 woff2 字体）都在 `/plugins/p1-list/sha256%3Aeac5…/` 之下；字体状态 `loaded`；没有失败的请求 |
| 同一份产物换一个 digest 目录 | 满足 | 放到 `sha256:000…` 之下，7 个请求都落在新路径，页面正常 |

做法：构建预设设 `assetPrefix: 'auto'`、不设 `getPublicPath`；宿主登记 remote 时 `entry` 写 `/plugins/<名>/<digest>/mf-manifest.json`，Module Federation 由这个地址推出基路径；CSS 里的 `url()` 相对于 CSS 文件解析。路径里的 `sha256:` 经 `encodeURIComponent` 编码后照常工作。

反例：Module Federation 的 `getPublicPath` 是一段字符串，运行时经 `new Function` 求值（`@module-federation/sdk` 2.9.3 的 `utils.js`），在 CSP 下被拦，插件页面渲染不出来。`check.mjs` 据此拒绝清单里带 `getPublicPath` 的插件。

### 5.10 Perses 前端组件嵌入（RFC 0003 §17 追加第 5 点）

**满足，有三个条件**。看板外壳、时间范围控件与时序面板渲染出来，向同源的模拟 Prometheus 接口发了 `query_range`，面板画出曲线（`results/shots/perses.png`）。

- 构建：`@perses-dev/*` 的包声明 `"type": "module"`，Rspack 按严格 ESM 处理，`import PencilIcon from 'mdi-material-ui/PencilOutline'` 拿到的是 CommonJS 的 `module.exports` 对象，React 报 #130（`EditButton`）。对这些包的 `.js` 改用 `javascript/auto`（宽松的互操作）后正常（`host/rsbuild.config.ts`）。与 CSP 无关。
- CSP：每次加载有 1 条 `script-src` 违规报告，来自 zod 4.6.7 检测能否用 `eval` 的 `try { Function("") } catch {}`，被它自己捕获后改走不编译的路径，功能不受影响。可用 zod 的 `jitless` 配置避免这条报告（推断，没有测）。emotion 运行时插入 `<style>`，需要 `style-src 'unsafe-inline'` 或 nonce。
- 依赖：上游声明只支持 React 18（第 5.2 节）；自带 react-query v4、MUI 6、emotion，按需加载的 Perses 主分块约 3.2 MB（gzip 约 1.0 MB）。它的类型声明全局扩充了 `@tanstack/react-table` 的 `ColumnMeta`（`align` 等字段），宿主把它与设计系统一起做类型检查时，设计系统表格里同名的 `meta.align` 报类型错误；设计系统改为不经 `meta` 传对齐方式后消除。

## 6. 结论

| 问题 | 结论 | 把握 |
|---|---|---|
| 样式走哪条路 | 第一条路：插件只用宿主组件、布局原语、设计令牌与带插件名前缀的 CSS Modules。第二条路在“两个插件、两种顺序”上不通过，原因是工具类在同一 layer 里的规则顺序，不是 `@property` 或 layer 声明。第一条路的隔离要靠构建预设与控制器按同一套规则核对样式产物（选择器、at 规则、自定义属性、`var()`）；只核对选择器不够（第 5.3 节） | 取舍：高（表达力因缺设计稿无法判定，但按取舍规则不影响结论）。核对规则：中（只用这些样本测过） |
| 类型如何分发 | 随 npm 包发布 `.d.ts`，插件用 `tsc` 检查，不用 Module Federation 的 dts 插件 | 中：macOS、Linux 通过（含反例）；Windows 没有环境，追加验证点 1 未完成 |
| 表单库要不要换 | 不换 RJSF v6；换掉它的校验器：`@rjsf/validator-ajv8` 在 CSP 下不可用，改用解释执行的校验器 | 高 |
| 编辑器要不要换 | 不换 Monaco；monaco-yaml 5.5.1 与 monaco 0.56 起不兼容（与 CSP 无关），需要适配或等上游 | 高（CSP 部分）；适配是自写代码，跟随上游有维护成本 |
| 路由库 | 保留 TanStack Router，四项都通过 | 高 |
| 资源基路径 | 运行时注入可行；禁止 `getPublicPath` | 高 |
| 共享模块副本的核对 | 清单法 + 构建记录法 + 产物特征法；只用清单法或“清单 + 旧特征”都会漏掉只漏声明一项的插件 | 中：构建记录由构建预设自报；react 系的特征取决于压缩器；只漏 react-dom 没有测 |
| 回退副本会不会顶替宿主实例 | 宿主在登记插件前已加载五个共享模块时，不会（版本相同或更高、`loaded-first` 或 `version-first` 都一样）；副本仍随产物分发，控制器仍应拒绝 | 中：原因依据源码推断；宿主尚未加载某个共享模块的情形没有测 |
| Perses 嵌入 | 可行，带构建互操作规则与 `style-src` 的条件；React 19 不在上游支持范围内 | 中 |

受环境限制的结论：类型分发缺 Windows；截图与 CSP 只在 Chrome 157 上测；表达力缺设计稿；样式标准的阈值没有经 D 线确认。

## 7. 对设计的影响（建议，未改文档）

**总体设计**

- 4.8“插件样式约定”：定为第一条路，删去第二条路及“需原型验证”；补“插件可以写 CSS Modules，类名由构建预设加插件名前缀；构建预设（构建时）与控制器（安装时）按同一套规则核对样式产物：选择器的每一段都带插件名前缀的类，at 规则只允许 `@media`、`@supports`、`@container`、`@starting-style` 与名字带插件名的 `@font-face`、`@keyframes`，只能声明插件自己的自定义属性，`var()` 只能引用设计令牌”（对应 RFC 0003 §19 第 19 条的放宽）。“第二条路意味着 Tailwind 版本进入 4.7 的共享清单”一句删去。
- 4.8“会话与内容安全”的 CSP：`script-src 'self'` 不变；补 `worker-src 'self'`；写明 `style-src` 的取舍：Monaco、xterm、emotion（Perses）运行时插入内联样式，要么放开 `'unsafe-inline'`，要么另做 nonce 并验证（本项没有测 nonce）。补一句“插件构建不得用 Module Federation 的 `getPublicPath`”。
- 4.8“技术栈”：把“React 19 单例下……待 11.1 第 7 项验证”改为结论：RJSF v6 保留，但不用 ajv 的运行时编译，校验器用解释执行的实现；Monaco 保留，monaco-yaml 与 monaco 0.56 及以上的接口差异要处理（适配或钉版本）；xterm.js 可用；TanStack Router 已按 RFC 0003 §9.6 判定保留。
- 4.8“SDK”：“做法待 11.1 第 7 项验证”**暂不改为已验证**，改成“待 11.1 第 7 项验证（macOS、Linux 已通过，缺 Windows）”。追加验证点 1 要求三平台都通过，在 Windows 上跑通之前不算通过；若要把 Windows 改为由 CI 矩阵兜底（即放宽事先定下的门槛），须 D 线明确确认并记录，本报告不替 D 线做这个决定。
- 4.7 共享清单：路由与 Tailwind 都不进共享清单（与 RFC 0003 §9.2、§19 第 34 条一致）。
- 11.1 第 7 项：注明“除 Windows 上的类型检查外已完成”，链接本报告；保留“结论为另一选项时的影响”第一条作为现行约束（设计系统导出布局原语，令牌以稳定 CSS 变量暴露并列入版本化插件 API）。
- 第 14 节第 4 项“未调研的领域”里“控制台：TanStack 系列、Monaco、xterm.js 的选型（4.8）”一行：改为 TanStack Router、Monaco、xterm.js 已由 11.1 第 7 项判定（链接本报告）；TanStack Query 与 TanStack Table 仍未调研（Table 只作为设计系统的内部依赖在 React 19 下跑通，不算选型调研）。

**RFC 0003**

- §9.2：控制器的核对改为三法并用：清单法（清单的 `shared` 项 `version` 为空、`assets` 为空）；构建记录法（`plugin.json` 的 `build.bundledPackages` 里没有五个模块所在的包，没有记录即拒绝）；产物法（JS 产物里没有 sdk、ui 的副本标记与 react 系的顶层特征）。补一条对 SDK 发布的要求：`@matrspace/sdk` 与 `@matrspace/ui` 的入口带副本标记，入口列入 `sideEffects`。补实测：宿主在登记插件前已加载五个共享模块时，插件的回退副本无论版本相同还是更高，`loaded-first` 与 `version-first` 下都用宿主的实例（原因依据源码，宿主尚未加载的情形未测），所以原文“插件就可能用自己带的版本顶替宿主的”改为“本原型的启动顺序下没有发生，但副本仍随产物分发、仍登记进共享作用域，控制器仍拒绝”；插件完全不声明共享时会用自己的 React 并在 hook 处崩溃；只漏声明 sdk 时插件读不到宿主的上下文而报错。安装时另核对：清单 `metaData.publicPath` 为 `auto` 且没有 `getPublicPath`；第一条路插件的样式产物按 §9.7 的规则核对。
- §9.3：“类型分发待验证 7”改为“待验证 7（macOS、Linux 已通过，缺 Windows）”，在 Windows 跑通之前不标为已验证；补“`@matrspace/plugin-build` 随包提供 CSS Modules 与静态资源的模块声明（`client.d.ts`）”；表里 plugin-build 的“产物核对”补“构建记录（打进产物的包）与样式规则的核对”。
- §9.5 publicPath 的具体写法：`assetPrefix: 'auto'`，remote 的 `entry` 用 `/plugins/<名>/<digest>/mf-manifest.json`，禁用 `getPublicPath`；digest 含 `:` 时按 `encodeURIComponent` 编码。§9.4 的 `plugin.json` 可加 `build` 字段（构建信息，含 `bundledPackages`），控制器用它核对共享副本。
- §9.6：“宿主内部的路由库待验证 7”改为保留 TanStack Router；补实现要点：插件的 `route` 声明 `/x/*` 在宿主挂成一条 `/x/$`（它也匹配 `/x`），插件内的子路由由 SDK 的 `PluginRoutes` 匹配。“工作假设”一条里“（总体设计第 14 节第 4 项仍列为未调研）”随总体设计第 14 节第 4 项的改动（见上）一并更新。
- §9.7：标为【建议】并写定第一条路；表格删去第二条路一列或标为“不采用”，附第 5.4 节的原因；补“构建预设的 CSS Modules 类名必须含插件名（默认命名会在插件间相撞）”；“第一条路”一列“插件能写什么样式”补上第 5.3 节的核对规则（选择器、at 规则白名单、自定义属性、`var()`），写明这些规则在构建预设与控制器里各执行一次。
- §10.2：补“骨架层的 RJSF 不用 `@rjsf/validator-ajv8`（运行时编译被 CSP 拦下），用解释执行的校验器；表单关闭浏览器原生校验（`noHtml5Validate`），校验仍以 server-side dry-run 为准”。
- §10.4：“未调研：Perses 的前端组件能否嵌入控制台”改为可行，写明条件：`@perses-dev/*` 的 ESM 包需要宽松的 CommonJS 互操作；上游 peer 只到 React 18，随 React 主版本升级要回归；emotion 需要 `style-src` 的安排；zod 宜开 `jitless`；Perses 主分块约 1 MB（gzip），只在看板页按需加载；它对 `@tanstack/react-table` 的类型扩充会进入宿主的类型检查。
- §17 验证 7 的表：工作假设一栏改为结果：§9.7 第一条路；§9.3 macOS、Linux 成立，Windows 待补（未通过前不改为“成立”）；§9.2 清单法 + 构建记录法 + 产物法；§9.6 保留 TanStack Router；§9.5 运行时注入可行；§10.4 Perses 可嵌入。
- 附录 A 补四条上游事实：Module Federation 2.9.3 的 `mf-manifest.json` 对 `import: false` 的共享项写空的 `version` 与 `assets`、不声明的模块不出现；`@module-federation/sdk` 2.9.3 用 `new Function` 求值 `getPublicPath`；`@module-federation/runtime-core` 2.9.3 的单例版本选择不替换已加载的版本（`version-first` 也如此，按源码）；monaco-editor 0.56 改了 exports 与 `editor.createWebWorker` 的参数，monaco-yaml 5.5.1 未跟进。

**脚手架**（不在本项范围内修改，只记录）：`console/apps/shell/rsbuild.config.ts` 仍把 `@tanstack/react-router` 放在共享清单里（它的 TODO 已写明待删），原型不共享路由库也工作正常；`console/packages/ui` 引入 YamlEditor 时要带第 5.1 节的 monaco-yaml 适配；`console/packages/sdk` 与 `ui` 的 `sideEffects` 现在是 `false` 或只列 CSS，按 §9.2 的建议要把入口列进去并加副本标记。

## 8. 局限与没有覆盖的部分

- 浏览器只有 Chrome 157（无头）。Safari、Firefox 没有测；第二条路产物里只对 Safari、Firefox 生效的 `@layer properties` 回退（`*` 选择器）因此没有观察到效果。
- Windows 上的类型检查没有做，追加验证点 1 未完成。
- 没有设计稿，第一条路的表达力无法判定；三个参照插件的界面是原型自定的。样式标准（12 张、0.1%、30 KiB）没有经 D 线确认。
- 截图对比在同一台机器、同一浏览器上进行；字体是系统字体；`pixelmatch` 的颜色阈值 0.1。
- 第二条路只测了“同一次版本、不加前缀”的做法。Tailwind 的 `prefix()`（每个插件一个前缀）可能消除第 5.4 节的覆盖问题（推断，没有测），它不在 RFC 0003 §9.7 对第二条路的定义里。
- 第一条路的样式核对规则只用三个参照插件、两种默认命名的构建、一份篡改产物与 px-globalcss 测过；没有限制 `!important`（选择器已限定在插件自己的元素上）与 `url()` 的目标（由 CSP 管）；“只能引用设计令牌”只核对 `var()`，字面的颜色与长度不禁止。
- 共享副本的核对：构建记录由构建预设自报，控制器不能独立核实；react 系的特征取决于压缩器与 React 版本；“只漏 react-dom”没有测；这些核对防失误、不防有意绕过。
- 回退副本只测了宿主在登记插件前已加载五个共享模块的情形（本原型的启动顺序）；宿主尚未加载某个共享模块时插件的高版本能否顶替，没有测。
- 解释执行的校验器只用 draft-07 的子集与一个演示 schema 测过；CRD 的 `openAPIV3Schema` 特有的写法（`nullable`、`x-kubernetes-*`、`int-or-string` 等）没有测；错误文字与 ajv 不同。ajv 的预编译（构建时生成校验代码）没有测，它只适用于构建时已知的 schema。
- monaco-yaml 的适配依据的是 monaco 0.57 内部的做法，没有测 monaco 0.55.1 加 monaco-yaml 5.5.1 原样使用这一替代方案。
- `style-src` 的 nonce 方案没有测。
- Perses 只测了一种面板（时序图）、一种查询（Prometheus）、只读、无变量；Perses 的暗色主题没有接到设计令牌。
- 网关是 Node 写的原型，不是仓库里的 Go 网关；UIPlugin 列表的端点形状是原型自定的。
- 只测了 Module Federation 2.9.3；共享策略测了 `loaded-first`（主体）与 `version-first`（只用于回退副本的对照）；没有测首屏性能与多插件并发加载。
- 503 时原型不显示插件，没有做“暂不可用”的占位。
- 验证服务器上 corepack 的默认 pnpm 由本项改成了 12.21.0，没有恢复（第 3 节）。

## 9. 复现方法

在 Mac 上，于分支 `spike/07-plugin-contract` 的 `spikes/07-plugin-contract/` 目录：

```sh
pnpm install                         # 依赖从 npm 公共源
bash scripts/build-all.sh            # 宿主 6 份、插件 21 份加一份篡改副本，控制器核对写进 out/logs/check-*.txt，构建预设的拒绝写进 out/logs/preset-*.txt（约 30 秒）
bash scripts/check-v1-compare.sh     # 复核前（提交 79d765b）与现在的 check.mjs 对照，out/logs/check-v1-compare.txt
bash scripts/typecheck-dist.sh all   # 类型分发：打包 tarball，在独立项目里跑 tsc 与反例（macOS），out/logs/typecheck-darwin.txt
MATR_LAB_SSH=<user@host> bash scripts/typecheck-remote.sh   # 同上，在验证服务器（Linux）上，out/logs/typecheck-linux.txt
rm -f out/logs/*.jsonl               # 用例记录是追加写的，重跑前清掉
cd e2e && pnpm exec playwright test -c playwright.config.ts | tee ../out/logs/e2e.txt  # 31 个用例（约 6 分钟），网关由 Playwright 启动在 127.0.0.1:20700
cd .. && MATR_LAB_SSH=<user@host> bash scripts/collect-results.sh  # 把证据拷进 results/，去掉本机路径
```

- 浏览器用本机已装的 Google Chrome；要换成 Playwright 下载的浏览器，设 `SPIKE_BROWSER_CHANNEL`（空值时用 Playwright 自带的 Chromium，须先自行安装）。
- 手工查看：`node gateway/server.mjs` 后打开 `http://127.0.0.1:20700/console/`；插件集合与宿主版本由 `out/state.json` 决定（格式见 `e2e/helpers.ts` 的 `GatewayState`），可参照 `out/digests.tsv` 填写。
- 截图与差异图在 `out/shots/`，用例记录在 `out/logs/*.jsonl`；分支里的 `results/` 是本次运行的副本（`results/logs/peers-check.txt` 是手工运行 `pnpm peers check` 的记录，`collect-results.sh` 保留它）。

## 附：复核意见的处理

| 编号 | 意见 | 处理 | 位置 |
|---|---|---|---|
| r07-1 | “清单 + 产物特征”漏掉只漏 sdk 的插件 | 成立。补构建记录法与 sdk、ui 的副本标记，换掉会被摇树去掉的 react 特征；补四个“只漏一项”的反例，另发现只漏 react 的插件复核前也被接受；把握改为中 | 5.2、5.7、6、7 |
| r07-2 | 样式核对跳过 at 规则 | 成立。控制器与构建预设共用新的规则；补复核者的篡改产物与 px-globalcss 两个反例，观察到宿主标题变红 | 5.3、6、7、8 |
| r07-3 | 类型检查日志没进分支，反例没有记录 | 成立。日志改为 `.txt` 提交；反例写进脚本，两平台重跑 | 5.6、9 |
| r07-4 | 服务器 corepack 默认 pnpm 被改 | 成立。如实写明改动、时间与影响面；本项不自行恢复，交主编决定 | 3、8 |
| r07-5 | 缺 Windows 却建议把 SDK 一节改为已验证 | 成立。设计文本保持“待验证 7（缺 Windows）”，放宽门槛须 D 线确认 | 5.6、6、7 |
| r07-6 | 回退副本只测了同版本 | 成立。补宣称更高版本的副本，另补 `version-first` 宿主对照；RFC 的写法限定在“宿主先加载”的条件下 | 5.2、6、7、8 |
| r07-7 | 第 14 节第 4 项指向错了文档 | 成立。总体设计一侧补第 14 节第 4 项的改法，RFC §9.6 一条改为引用它 | 7 |
