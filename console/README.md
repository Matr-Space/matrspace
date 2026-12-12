# console

控制台前端（`matr-console`）：控制台外壳加扩展前端运行时，构建产物作为静态资源由网关提供。

- 形态：pnpm workspace，含 shell（控制台外壳）、sdk（扩展前端 SDK）、ui（自建设计系统）与内置模块。
- 内部包互相引用一律写 `"workspace:*"`，内部包都设 `"private": true`，避免向 npm 源查询本项目的包名。
- 常用命令在仓库根目录执行：`make console-install`、`make console-build`、`make console-test`、`make console-lint`、`make console-typecheck`（都先进入 `console/` 再运行 `pnpm ...`），CI 调用 `make ci-console`。
- 控制台的页面与静态资源都在 `/console/` 之下（Rsbuild 的 `server.base`、外壳路由的 `basepath`、SDK 的 `gatewayPaths.console`，与网关 `internal/gateway/console` 的 `Prefix` 一致）：这个前缀不与网关的任何其他路径（`/apis`、`/clusters`、`/query`、`/ext`、`/plugins` 等）重合，页面深链接不会落进成员集群的 API（RFC 0001 §4.1）。

设计依据：

- 总体设计 3.2（组件清单与交付形态）、4.8（控制台）、4.7（扩展框架的前端部分）、10.1、10.2（Playwright）。
- RFC 0003 第 9 节（前端插件 API）、第 10 节（声明式资源）。
- 样式约定取第一条路，宿主内部的路由库是 TanStack Router（已验证 7，RFC 0003 第 9.6、9.7 节）；类型分发的做法已定，待原生 Windows 上的补测（决定 E-5，RFC 0003 第 9.3 节）。CSP 不放宽，在 `script-src 'self'` 下不可用的表单库或编辑器即更换（总体设计 4.8；RFC 0003 第 17 节验证 7）。

## 目录

```
console/
├── apps/shell/        @matrspace/shell：控制台外壳。Rsbuild + React 19 + TanStack Router / Query，
│                      Module Federation 2.x 宿主。页面：登录态（/oauth/userinfo，401 整页跳
│                      /login?then=…）、概览、集群、企业空间与项目、用户、按 GVR 配置驱动的资源浏览（列表、
│                      详情、YAML 查看与编辑、从 YAML 创建（含 StatefulSet、Secret 模板）、删除、扩缩、Pod 日志、
│                      工作负载的容器组与版本记录、按 kubectl rollout undo 算法回滚）、通用资源浏览器
│                      “全部资源”（API 发现 + Table，覆盖 CRD）；操作按 SelfSubjectAccessReview 显示（长连接
│                      规格 W11–W13）；中英双语。
│                      src/api/ 是外壳内部的平台资源类型（Cluster、Workspace、Project、User 等，不进 SDK）、
│                      访问检查的数据钩子与内存里的模拟网关；src/resources/ 是资源浏览的配置（kinds.ts）与纯逻辑
│                      （回滚算法 rollout.ts、标签选择器 selector.ts、操作与动词 actions.ts）
├── packages/sdk/      @matrspace/sdk：插件面向的入口。同源的网关客户端（credentials、CSRF 头、
│                      Status 解析成 ApiError、401 交宿主、503 的 Retry-After、流式响应）与 API 客户端
│                      （平台资源与成员集群资源的通用增删改查、三种 PATCH、/scale、Pod 日志的逐行读取、
│                      访问检查 SelfSubjectAccessReview、API 发现（聚合发现 v2 与旧格式）、Table 列表）、作用域上下文、
│                      九类扩展点的类型与登记表、i18n、插件 API 版本常量
├── packages/ui/       @matrspace/ui：设计系统。底座 Radix 封装在包内；Button、Page、Stack、Card、Badge、
│                      Callout、Table、Dialog、Tabs、Menu 与表单控件（TextField、TextArea、Select、Checkbox）；
│                      设计令牌（src/styles/tokens.css 的 --matr-* 变量）与宿主用的 Tailwind v4 主题
├── eslint.config.js   全 workspace 一份 flat config（类型感知）
├── tsconfig.base.json 各包的 tsconfig 继承它
└── pnpm-workspace.yaml 包清单、依赖版本（catalog）与 pnpm 11 的设置
```

## 命令

在 `console/` 下运行。pnpm 由 corepack 提供时不要在仓库根目录用 `pnpm -C console ...`：corepack 按当前目录的 `package.json` 选 pnpm 版本，根目录没有 `package.json`，会落到 corepack 的全局默认版本（未设置时为最新版），与 `packageManager` 钉住的版本不符而报 `ERR_PNPM_BAD_PM_VERSION`。

| 命令 | 作用 |
|---|---|
| `pnpm install` | 安装依赖 |
| `pnpm build` | 构建全部包：sdk、ui 用 `tsc` 产出 `dist/`（含 `.d.ts`），shell 先做类型检查再用 Rsbuild 构建到 `apps/shell/dist/` |
| `pnpm test` | 各包的 vitest 单测（happy-dom） |
| `pnpm lint` | ESLint，再对各包做 `tsc` 类型检查 |
| `pnpm dev` | 本机运行外壳（Rsbuild dev server，页面在 `/console/`）；网关路径代理到 `MATR_DEV_HUB`。一般用根目录的 `make console-dev`：它同时设 `NODE_EXTRA_CA_CERTS` 信任开发 CA（`hack/.pki/ca.crt`） |
| `PUBLIC_MATR_MOCK_API=true pnpm dev` | 不连网关、用内存里的模拟网关看页面（hub 即集群 host，企业空间 shop、项目 storefront 与它的 dev 环境；另有纳管集群 member-1）。模拟网关按契约模拟 hub 在成员路径上的权限（系统命名空间只读、Secret 全集群不可读），member-1 上平台管理员是 cluster-admin；自查由同一个授权函数回答。另模拟工作负载的版本与回滚（ReplicaSet、ControllerRevision、Pod）、三种 PATCH、API 发现与 Table |
| `pnpm --filter @matrspace/shell run e2e` | Playwright 用例（冒烟、切换集群、回滚、容器组、全部资源）。不下载浏览器、不进 `pnpm test`；用例自己以模拟网关（`PUBLIC_MATR_MOCK_API=true`）构建再 preview，运行前自行安装浏览器，或在本机的配置里改用已装的 Chrome（`channel: 'chrome'`） |

## 约定

- **版本**：依赖版本集中写在 `pnpm-workspace.yaml` 的 `catalog`，各包写 `"catalog:"`。TypeScript 用 6.0.3：7.0 不再提供 JS 编译器 API，typescript-eslint 8.72 要求 `<6.1.0`。
- **包的入口**：sdk 与 ui 在 workspace 内直接以源码（`src/index.ts`）为入口，不必先构建；`publishConfig.exports` 指向 `dist/`，发布时类型随包分发（RFC 0003 §9.3）。
- **共享模块**：外壳以单例共享 `react`、`react-dom`（含前缀 `react-dom/`）、`react/jsx-runtime`、`@matrspace/sdk`、`@matrspace/ui`（`apps/shell/rsbuild.config.ts`），共享协商取 `shareStrategy: 'loaded-first'`：宿主已加载的单例优先，插件只在首次用到时才加载（RFC 0003 §9.2、§9.5）。路由库不进共享清单，插件只用 SDK 的路由原语（RFC 0003 §9.2、§9.6，决定 H-5）。
- **API 客户端**：外壳默认用经网关的 HTTP 客户端；模拟网关（`src/api/mock-gateway.ts`，以 `fetch` 的形式交给同一个 HTTP 客户端）只在测试与构建时设了 `PUBLIC_MATR_MOCK_API=true` 时使用，正式构建里不含它。SDK 只导出 Kubernetes 的通用类型与核心类型（Pod）的最小子集；平台资源的类型由 CRD 的 OpenAPI 生成后再进入 SDK（总体设计 4.1“契约”；RFC 0003 §9.3）。
- **同源开发**：`make console-dev` 把 `/apis`、`/clusters`、`/query`、`/ext`、`/oauth`、`/.well-known`、`/login`、`/logout`、`/plugins`、`/mcp`、`/registration`、`/ops` 代理到 `MATR_DEV_HUB`（默认 kind 的 hub，`https://127.0.0.1:30443`），开 WebSocket，并把 `Origin` 改写成开发 hub 的源；开发环境也走 TLS。
- **样式**：Tailwind 只在宿主编译一次，ui 组件的类名经 `@matrspace/ui/theme.css` 的 `@source` 一并生成；插件只用 ui 导出的组件、布局原语与设计令牌（RFC 0003 §9.7 第一条路，已验证 7）。
- **底座与路由不外泄**：ESLint 禁止 ui 以外的包导入 Radix，禁止 sdk 导入路由库。
- **CSP**：构建产物不含内联脚本（生产环境由网关下发 `script-src 'self'`，总体设计 4.8）。
- **许可头**：每个源文件（TS、JS、CSS、HTML）带 Apache-2.0 许可头，文本同 `hack/boilerplate.go.txt`，由 `make verify-boilerplate` 检查。`packages/sdk` 与 `packages/ui` 计划发布到 npm（RFC 0003 §9.3），各带一份与根目录相同的 `LICENSE`。
- **pnpm 11**：`.npmrc` 只写源与认证（这里只写公共源，不写私有源与令牌）；其余设置在 `pnpm-workspace.yaml`。安装脚本默认全部禁止（`allowBuilds`），新发布的包 1 天内不解析（`minimumReleaseAge`）。
