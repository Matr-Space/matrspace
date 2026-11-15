# 调研 04：扩展框架与前端（Module Federation、OCI、签名、表单）

> 2026-11-14 生成。先由一个 agent 联网调研，再由另一个 agent 独立复核；下文是复核后的版本。
> 标注“推断”的内容不是查到的事实。“建议”是调研者的意见，是否采纳以[总体设计](../00-overall-design.md)为准。

## 复核摘要

复核结论：对方给出的版本号与日期经 npm registry、GitHub releases、官方文档与源码核对基本无误，两条 high 建议（分层信任模型、共享模块即版本化插件 API）的事实前提全部成立；主要修正是 Radix 由 outdated 改回 confirmed（仍在维护、shadcn 明确不弃用，换 Base UI 只是新项目的倾向而非必须改），cosign“不能回退到 tag”的二手说法与 go-containerregistry 默认开启 referrers tag fallback 的源码不符，Grafana 沙箱的 near-membrane 等细节在一手页面找不到已删除。新补充的事实：MF 2.0 稳定版 npm 2.0.0 发布于 2026-02-06；KubeSphere 4.x 仓库 LICENSE 是“Apache-2.0 + 商用限制附加条件”且 kubesphere/console 仓库已 404；Kubernetes Dashboard 于 2026-01-21 归档；Nx 的 Tailwind v4 + MF 指南依赖宿主构建期扫描 remote 源码，不适用于运行时安装的插件；CRD 列表可由 Table API + additionalPrinterColumns 生成，“仅凭 schema 不够”只针对表单。说明：WebFetch 报 Socket is closed，一手页面改用 curl 抓取，GitHub API 被限流改用 releases.atom；WebSearch 完成 10 次后本轮配额耗尽，Rancher questions.yaml 与 MF 的 SRI 支持未能核实。

## 论断核对

### 1. Module Federation 2.0 + Rspack 适合做控制台的插件运行时

**结论：成立**

查到：@module-federation/enhanced 2.0.0 于 2026-02-06 发布到 npm（前一版为 0.24.1），稳定版公告文档 2026-02-10 合入仓库，InfoQ 2026-04-03 报道；最新 2.9.3（2026-11-03），Rspack/Rsbuild 最新 2.3.2（2026-11-10）。Rsbuild 文档写明内建的是 MF v1.5，2.0 需另装 @module-federation/rsbuild-plugin，且 MF 运行时尚不支持 ESM 输出（output.module）。推断：它是合适的加载与依赖共享机制，但不提供任何隔离。

来源：
  - <https://module-federation.io/blog/v2-stable-version.html>
  - <https://github.com/module-federation/core/commits/main/apps/website-new/docs/en/blog/v2-stable-version.mdx>
  - <https://registry.npmjs.org/@module-federation/enhanced>
  - <https://www.infoq.com/news/2026/04/module-federation-2-stable>
  - <https://rsbuild.rs/guide/advanced/module-federation>
  - <https://github.com/web-infra-dev/rspack/releases>

### 2. React 19 已稳定

**结论：成立**

查到：react 19.0.0 于 2024-12-05 发布，npm latest 为 19.3.1（2026-10-14）。OpenShift console 与 Headlamp 主干 package.json 仍是 react ^18.3.1，OpenShift 4.22 才把共享模块 react 从 17 升到 18。推断：新项目选 19 没问题，但从同类控制台移植插件或组件会遇到版本差。

来源：
  - <https://registry.npmjs.org/react>
  - <https://github.com/openshift/console/blob/main/frontend/package.json>
  - <https://github.com/kubernetes-sigs/headlamp/blob/main/frontend/package.json>
  - <https://github.com/openshift/console/blob/main/frontend/packages/console-dynamic-plugin-sdk/release-notes/4.22.md>

### 3. Tailwind 适合自建设计系统（当前大版本）

**结论：成立**

查到：tailwindcss 最新 4.3.5（2026-11-06），v3 仅以 v3-lts 标签（3.4.19）维护；Nx 文档有 Tailwind v4 + Module Federation 指南，做法是宿主样式表用 @source 在构建期扫描 remote 源码。WXT issue #1955 记录了同页 Tailwind v4 的 @property 规则与 v3 冲突。推断：Nx 的做法以 monorepo 为前提，对运行时安装、独立构建的插件不适用，插件 CSS 的生成方式需要自定约定。

来源：
  - <https://registry.npmjs.org/tailwindcss>
  - <https://github.com/tailwindlabs/tailwindcss/releases>
  - <https://nx.dev/docs/kb/using-tailwind-css-with-module-federation>
  - <https://github.com/wxt-dev/wxt/issues/1955>

### 4. Radix 适合作为自建设计系统的无样式组件底座

**结论：成立**

查到：radix-ui 1.8.1 发布于 2026-10-12，仓库 2026-10-14 仍有提交；shadcn/ui 2026-07 公告把新项目默认改为 Base UI，但原文写明 Radix 不被弃用、所有更新两套都发，并称 Radix 成熟且其自身生产环境不迁移。Base UI（@base-ui/react）1.0.0 发布于 2025-12-11，现为 1.9.0（2026-10-09），公告称 shadcn/create 新项目选 Base UI 与 Radix 约 2:1。推断：Radix 仍然适合，只是不再是生态默认；全新项目没有迁移成本，可倾向 Base UI。

来源：
  - <https://ui.shadcn.com/docs/changelog/2026-07-base-ui-default>
  - <https://registry.npmjs.org/radix-ui>
  - <https://registry.npmjs.org/@base-ui/react>
  - <https://github.com/mui/base-ui/releases>
  - <https://github.com/radix-ui/primitives>

### 5. OCI 制品 + cosign 可用于扩展包的分发与签名

**结论：成立**

查到：Cosign v3 公告发布于 2025-10-08，新 bundle 格式、trusted-root 等改为默认开启，并称 v4 将移除旧功能；最新 v3.1.4（2026-10-20），v2 线 2.6.5（2026-08-06）。官方文档只写“签名使用 OCI 1.1 referrer 规范存储”，而 cosign 所用的 go-containerregistry 源码中 referrers tag-schema 回退（sha256-<digest> 标签）默认开启。推断：Referrers API 不是硬性前提，但离线场景仍需实测目标 registry 与镜像同步工具对 referrers 的处理，并使用不依赖公网 Rekor/Fulcio 的密钥与 trusted root；cosign 自身调用链未逐行核对。

来源：
  - <https://blog.sigstore.dev/cosign-3-0-available/>
  - <https://github.com/sigstore/cosign/releases>
  - <https://docs.sigstore.dev/cosign/system_config/registry_support/>
  - <https://github.com/google/go-containerregistry/blob/main/pkg/v1/remote/options.go>
  - <https://github.com/google/go-containerregistry/blob/main/pkg/v1/remote/referrers.go>

### 6. （隐含）扩展的 Helm chart 可继续以 Helm 3 为基线

**结论：已过时**

查到：Helm v4.0.0 于 2025-11-12 发布，最新 v4.3.2（2026-11-13）；Helm 3 最后一个功能版本 v3.22.0（2026-09-09 公告，仅含 Kubernetes 客户端库更新），最新补丁 v3.22.1（2026-10-15），安全修复截止 2027-02-10（由 2026-11 延长）。Helm 4 带来 kstatus 等待、可复现打包、可选 WASM 插件运行时，post-renderer 改为插件。

来源：
  - <https://helm.sh/blog/helm-v3-end-of-life>
  - <https://helm.sh/blog/helm-4-released/>
  - <https://github.com/helm/helm/releases>

### 7. （隐含）同源加载的第三方前端插件可以靠前端沙箱或 CSP 隔离

**结论：不成立**

查到：OWASP Micro Frontend Security Cheat Sheet 写明载入宿主的远程 JS（含 Module Federation）应视为拥有宿主页权限，CSP 不能隔离两个被允许的微前端，SRI 只检测字节变化不检测行为，较不受信的功能应放到独立源的 sandbox iframe。Grafana 2026-10-27 公告：插件前端沙箱（public preview）不推进到 GA，v13.3 弃用、v13.4 移除，公告未给替代方案。推断：在“网关 OIDC + impersonation”模型下，恶意同源插件可以用当前用户身份调用任意 API 以及 MCP 端点。

来源：
  - <https://cheatsheetseries.owasp.org/cheatsheets/Micro_Frontend_Security_Cheat_Sheet.html>
  - <https://grafana.com/whats-next/2026-10-27-the-plugin-frontend-sandbox-is-now-deprecated-and-will-be-removed-in-grafana-v134/>
  - <https://grafana.com/docs/grafana/latest/administration/plugin-management/plugin-frontend-sandbox/>

### 8. （隐含）宿主共享单例依赖后，插件可以与宿主独立演进

**结论：不成立**

查到：OpenShift Console 4.22 把共享模块 react 17→18、react-router 5→7、react-redux 7→9、redux 4→5 一次升级并写明插件必须跟进，同时移除 PatternFly 5 支持，只对 react-router-dom 提供了别名垫片；README 给出“每个 Console 版本一个分支”与“单分支面向多个版本并声明 @console/pluginAPI 范围”两种兼容策略。Rancher 2.10 从 Vue 2 迁到 Vue 3 要求既有扩展迁移并重新发布，Shell 0.3.8/1.2.3/2.0.1/3.0.0 分别对应 2.7/2.8/2.9/2.10+。推断：共享单例的主版本就是插件 API 的一部分。

来源：
  - <https://github.com/openshift/console/blob/main/frontend/packages/console-dynamic-plugin-sdk/release-notes/4.22.md>
  - <https://github.com/openshift/console/blob/main/frontend/packages/console-dynamic-plugin-sdk/README.md>
  - <https://extensions.rancher.io/extensions/next/support-matrix>
  - <https://extensions.rancher.io/extensions/v2/rancher-2.10-support>

### 9. （隐含）一个 OCI manifest 里在 Helm chart 层之外再放前端产物层，Helm 仍能正常拉取

**结论：成立**

查到（仅源码级，未实测）：Helm main 分支 pkg/registry/client.go 拉取时只允许 config、chart、prov 等 mediaType，generic.go 对其余描述符返回 oras.SkipNode 跳过；Helm 文档定义的 chart manifest 只有 config、chart 内容层和可选 .prov 层。这是实现行为，文档没有承诺，也没有查到上游对“chart + 其他内容”同制品的规范。ORAS 文档支持多层自定义 mediaType，Flux OCIRepository 提供按 mediaType 的 layerSelector。

来源：
  - <https://github.com/helm/helm/blob/main/pkg/registry/client.go>
  - <https://github.com/helm/helm/blob/main/pkg/registry/generic.go>
  - <https://helm.sh/docs/topics/registries/>
  - <https://oras.land/docs/how_to_guides/pushing_and_pulling/>
  - <https://fluxcd.io/flux/components/source/ocirepositories/>

### 10. （隐含）KubeSphere 仍是活跃的开源对标产品

**结论：已过时**

查到：2025-08-01 KubeSphere 停止开源版下载与免费支持（The Register 报道），kubesphere/kubesphere 的 release 停在 v4.1.3（2025-03-25），master 最近提交为 2026-07-15，kubesphere/console 仓库现返回 404。仓库 LICENSE 为“Apache-2.0 加附加条件”：商用分发、SaaS、去除 logo 需厂商授权，适用于 4.x 及以后。2025-10-09 发布的 Community Edition 免费但需激活许可，单集群超过 128 vCPU 进入只读。

来源：
  - <https://www.theregister.com/2025/08/01/kubesphere_open_source_edition/>
  - <https://github.com/kubesphere/kubesphere/releases>
  - <https://github.com/kubesphere/kubesphere/blob/master/LICENSE>
  - <https://kubesphere.io/news/kubesphere-community-edition-ga-announcement/>

### 11. （隐含）仅凭 CRD OpenAPI schema 就能自动生成可用的列表与表单

**结论：不成立**

查到：列表不靠 schema 也能生成，apiserver 支持 Accept: application/json;as=Table，CRD 用 additionalPrinterColumns 定义列；表单方面 OpenShift console 用 @rjsf/core ^6.11.0 渲染 operand 表单并靠 Operator x-descriptors 生成 uiSchema，mogenius 文档也是“schema 自动生成初始布局后人工整理”。结构化 schema（KEP-2335）下 preserve-unknown-fields 字段没有形状信息，int-or-string 不是标准 JSON Schema 类型。推断：“错”只针对表单，CEL 规则与跨资源引用无法仅凭 schema 表达，需要 UI 提示层和 YAML 兜底；未查到系统性评测。

来源：
  - <https://kubernetes.io/docs/reference/using-api/api-concepts/>
  - <https://kubernetes.io/docs/tasks/extend-kubernetes/custom-resources/custom-resource-definitions/>
  - <https://github.com/openshift/console/blob/main/frontend/packages/operator-lifecycle-manager/src/components/operand/operand-form.tsx>
  - <https://docs.mogenius.com/cluster-management/ui-configs>
  - <https://www.kubernetes.dev/resources/keps/2335/>

## 生态现状

- **Module Federation 2.0 / Rspack / Rsbuild** — @module-federation/enhanced 2.0.0（2026-02-06）起为稳定线，现 2.9.3（2026-11-03）；Rspack 2.0 于 2026-04-22 发布，现 2.3.2（2026-11-10），Rsbuild 2.3.2，v2 要求 Node 20.19+ 或 22.12+。
  - 与本设计的关系：稳定版新增共享依赖 tree shaking、Rust 实现的 manifest 与 AsyncStartup、副作用扫描器、Node 端加载。类型共享靠 dts 插件生成 @mf-types.zip，已逐条打开核对三条 issue：#4133（rspack dev/build 下 TYPE-001 失败）、#4236（Windows 下不生成）、#4197（rsbuild-plugin 类型问题）。
  - <https://module-federation.io/blog/v2-stable-version.html>
  - <https://registry.npmjs.org/@module-federation/enhanced>
  - <https://rspack.rs/blog/announcing-2-0>
  - <https://rsbuild.rs/guide/start/quick-start>
  - <https://github.com/module-federation/core/issues/4133>
  - <https://github.com/module-federation/core/issues/4236>
- **OpenShift Console dynamic plugins** — npm 上 4.23-latest 为 4.23.0（2026-10-16），latest 标签指向 5.1.0-prerelease.1（2026-10-16）；主干 react ^18.3.1、PatternFly ~6.6.2，依赖同时含 webpack ^5.100 与 @rspack/core ^2.1.10。
  - 与本设计的关系：最成熟的 MF 插件参照：共享模块清单随 SDK 发布（meta/shared-modules.json，默认单例且不允许 fallback，元数据含 aliased 与 deprecated），插件用 semver 声明 @console/pluginAPI，资产经 /api/plugins/<name> 同源代理以满足 CSP 'self'。坑是共享依赖大版本升级要求插件同步迁移，4.22 一次升了 React、Router、Redux。
  - <https://github.com/openshift/console/blob/main/frontend/packages/console-dynamic-plugin-sdk/README.md>
  - <https://github.com/openshift/console/blob/main/frontend/packages/console-dynamic-plugin-sdk/src/shared-modules/console-shared-modules.ts>
  - <https://github.com/openshift/console/blob/main/frontend/packages/console-dynamic-plugin-sdk/release-notes/4.22.md>
  - <https://registry.npmjs.org/@openshift-console/dynamic-plugin-sdk>
- **Rancher UI extensions** — Extensions API V3，@rancher/shell 3.0.14（2026-10-15），依赖 vue 3.5.42 与 @vue/cli-service 5.0.8；支持矩阵文档 2026-11-06 更新。
  - 与本设计的关系：扩展是打包成 Vue 3 库的 JS bundle，用 Helm chart 包装，发布到 Helm 仓库或容器 registry，靠 chart 注解 catalog.cattle.io/ui-extensions-version 声明 Extensions API 的 semver 范围。坑：2.7 到 2.10 每个小版本换一代 Shell，Vue 2→3 是要求全部扩展迁移的破坏性变更。
  - <https://extensions.rancher.io/extensions/next/introduction>
  - <https://extensions.rancher.io/extensions/next/support-matrix>
  - <https://extensions.rancher.io/extensions/next/advanced/version-compatibility>
  - <https://extensions.rancher.io/extensions/v2/rancher-2.10-support>
  - <https://registry.npmjs.org/@rancher/shell>
- **Headlamp plugins** — @kinvolk/headlamp-plugin 0.14.0（2026-05-12），0.15.0-alpha.1（2026-11-09）；前端 react ^18.3.1 + MUI ^5.15 + Vite ^6.4。kubernetes/dashboard 已于 2026-01-21 归档，Headlamp 成为 kubernetes-sigs 下仍在维护的通用 UI。
  - 与本设计的关系：不用 MF：共享库通过全局 window.pluginLib 注入，同样同源无隔离。分发走 ArtifactHub + tarball 校验和，文档写明出于安全只允许从 GitHub/GitLab/Bitbucket 下载，插件目录默认只显示官方或白名单插件。
  - <https://headlamp.dev/docs/latest/development/plugins/publishing/>
  - <https://github.com/kubernetes-sigs/headlamp/blob/main/frontend/src/plugin/index.ts>
  - <https://registry.npmjs.org/@kinvolk/headlamp-plugin>
  - <https://github.com/kubernetes/dashboard>
- **Backstage 新前端系统** — Backstage v1.56.5（2026-11-12）；v1.49.0（2026-03）把新前端系统标为 1.0 RC 并设为新建应用默认。v1.50 至 v1.56 的发布说明中未见 1.0 正式版公告，@backstage/frontend-dynamic-feature-loader 仍是 0.1.17（2026-10-20）。
  - 与本设计的关系：官方文档支持把应用构建为 MF host、插件用 yarn build --module-federation 构建为 remote，CLI（Rspack/Webpack 插件）自动解析共享依赖版本。其“扩展点 + 声明式配置”模型可作为插件贡献点 API 的参考。
  - <https://backstage.io/docs/frontend-system/building-apps/module-federation>
  - <https://backstage.io/docs/releases/v1.49.0/>
  - <https://github.com/backstage/backstage/releases>
  - <https://registry.npmjs.org/@backstage/frontend-dynamic-feature-loader>
- **Grafana 插件前端沙箱** — 2026-10-27 宣布弃用：v13.3 弃用并在启动日志告警，v13.4 移除，官方决定不推进到 GA；文档称该功能自 Grafana 11.5 起为 public preview。
  - 与本设计的关系：一个有大量第三方插件的主流项目放弃了“同源 JS 沙箱隔离插件”这条路。文档列出的限制：可能影响部分插件性能、不支持 Angular 插件、Grafana Labs 签名的插件不可沙箱化；公告未给出替代机制。
  - <https://grafana.com/whats-next/2026-10-27-the-plugin-frontend-sandbox-is-now-deprecated-and-will-be-removed-in-grafana-v134/>
  - <https://grafana.com/docs/grafana/latest/administration/plugin-management/plugin-frontend-sandbox/>
- **KubeSphere v4（LuBan）扩展前端** — GitHub release 停在 v4.1.3（2025-03-25），开源版下载与免费支持自 2025-08 中止；4.x 仓库 LICENSE 为带商用限制附加条件的 Apache-2.0，kubesphere/console 仓库返回 404，Community Edition（2025-10-09）需激活许可。
  - 与本设计的关系：用 SystemJS 加载扩展 bundle，扩展与内核共享技术栈、KubeDesign 与 @ks-console/shared，文档明确选择轻量“微模块”而不做 JS 沙箱和样式隔离。对本项目的含义：它已不是 OSI 意义上的开源对标，Apache-2.0 全功能开源是可以明确写出的差异点（后半句为推断）。
  - <https://dev-guide.kubesphere.io/extension-dev-guide/en/overview/frontend-extension-architecture/>
  - <https://github.com/kubesphere/kubesphere/blob/master/LICENSE>
  - <https://github.com/kubesphere/kubesphere/releases>
  - <https://kubesphere.io/news/kubesphere-community-edition-ga-announcement/>
  - <https://www.theregister.com/2025/08/01/kubesphere_open_source_edition/>
- **无样式组件库与 shadcn/ui** — @base-ui/react 1.9.0（2026-10-09）；radix-ui 1.8.1（2026-10-12）；react-aria-components 1.22.1（2026-10-09）；@ark-ui/react 5.40.0（2026-10-29），6.0.0-next.0 在 next 标签。
  - 与本设计的关系：shadcn/ui 2026-07 起默认 Base UI，组件同时提供 Base UI 与 Radix 两套实现，Radix 明确不弃用，是“自有代码 + 可换底座”的现成范式。四个库都在活跃发布，差别在生态默认与 API 取向。
  - <https://ui.shadcn.com/docs/changelog/2026-07-base-ui-default>
  - <https://github.com/mui/base-ui/releases>
  - <https://registry.npmjs.org/radix-ui>
  - <https://registry.npmjs.org/react-aria-components>
  - <https://registry.npmjs.org/@ark-ui/react>
- **OCI 打包与签名工具链** — Helm v4.3.2（2026-11-13），Helm 3 最新 v3.22.1（2026-10-15）；ORAS CLI v1.3.6（2026-10-24）；cosign v3.1.4（2026-10-20），sigstore-go v1.4.0（2026-10-29）；notation 最新正式版仍是 v1.3.2（2025-04-27），v2.0.0-alpha.1 停在 2025-03。
  - 与本设计的关系：Helm 文档支持按 digest 安装 OCI chart，并指向 helm-sigstore 插件为 OCI chart 签名；ORAS 可推多层自定义 mediaType，Flux 用 layerSelector 从多层制品取指定层，OCI image-spec 1.1 的 manifest 与 index 都有 artifactType 和 subject 字段。notation CLI 发布节奏明显慢于 cosign，不宜作为首发的并列方案（推断）。
  - <https://github.com/helm/helm/releases>
  - <https://helm.sh/docs/topics/registries/>
  - <https://oras.land/docs/how_to_guides/pushing_and_pulling/>
  - <https://github.com/sigstore/sigstore-go/releases>
  - <https://github.com/notaryproject/notation/releases>
  - <https://github.com/opencontainers/image-spec/blob/main/manifest.md>
- **基于 OpenAPI / CRD schema 的表单与列表生成** — @rjsf/core 6.11.1（2026-11-05）活跃，OpenShift console 主干在用 ^6.11.0；Kubernetes 的 Table 表示与 CRD additionalPrinterColumns 为稳定 API。
  - 与本设计的关系：列表可直接用 apiserver 的 Table 响应；表单的现有方案都是“schema 生成骨架 + 额外提示层”：OpenShift 用 Operator x-descriptors 生成 uiSchema，mogenius 的 UI Config 是自动生成后人工整理。局限集中在 int-or-string、preserve-unknown-fields、CEL 规则和跨资源引用。
  - <https://registry.npmjs.org/@rjsf/core>
  - <https://github.com/openshift/console/blob/main/frontend/package.json>
  - <https://github.com/openshift/console/blob/main/frontend/packages/operator-lifecycle-manager/src/components/descriptors/reference/reference.md>
  - <https://kubernetes.io/docs/reference/using-api/api-concepts/>
  - <https://docs.mogenius.com/cluster-management/ui-configs>

## 建议

1. **（把握：高）** 在设计里写明插件信任模型分两层：受信插件（签名校验通过、管理员显式启用）走同源 MF；不受信或第三方市场插件只能放在独立源的 sandbox iframe 里，经 postMessage 桥拿最小数据，且桥上的每个特权请求仍由服务端鉴权。删除任何“JS 沙箱隔离”的设想，并写明签名只证明来源、不证明行为。
   - 理由：OWASP 明确载入宿主的远程 JS（含 MF）拥有宿主页权限、较不受信功能应放独立源 iframe，Grafana 在 2026-10-27 决定其前端沙箱不进 GA 并移除。本平台是 impersonation 模型，同源插件即用户（推断）。
2. **（把握：中）** 网关改为 BFF 会话：OIDC token 只留在服务端，浏览器只持有 HttpOnly 会话 cookie 并加 CSRF 防护；插件静态资源只经网关同源路径、按已验签的 OCI digest 提供，CSP script-src 限 'self'。MCP 与高危写操作端点要求独立的用户确认或单独作用域，不能仅凭会话 cookie 调用。
   - 理由：OWASP 建议用 BFF 把上游 token 留在服务端，同时指出 HttpOnly 挡不住同页恶意代码发起已认证请求；OpenShift 也是经 /api/plugins/<name> 同源代理插件资产。对 AI/MCP 入口再加一道确认是基于本设计的推断。
3. **（把握：高）** 把“宿主共享模块清单”定义为版本化的插件 API：随 SDK npm 包发布共享依赖及版本范围（含 deprecated/aliased 标记），插件清单声明对宿主 API 的 semver 范围，安装与升级时由控制器校验并拒绝不兼容插件。把 React、路由、设计系统的主版本升级写进 LTS 与弃用策略（至少一个 LTS 周期的并存或别名垫片）。
   - 理由：OpenShift 的 shared-modules.json + @console/pluginAPI 是已验证做法，其 4.22 一次升级 React/Router/Redux 与 Rancher 的 Vue 3 迁移说明没有这层约定时成本全落在插件作者身上。LTS 订阅是本项目的商业模式，这正好是可售卖的承诺（推断）。
4. **（把握：中）** MF 具体约束写进设计：用 MF 2.x 插件（Rsbuild 用 @module-federation/rsbuild-plugin，Rspack 用 @module-federation/enhanced/rspack）而非 Rspack 内建的 v1.5，remote 不开 output.module，React/路由/设计系统设为 singleton 且由宿主提供、不允许插件 fallback。类型不依赖运行时拉取 @mf-types，改为发布带类型的 SDK npm 包；CI 用“上一个宿主版本 + 当前宿主版本”矩阵测试官方插件。
   - 理由：Rsbuild 文档写明 MF 运行时不支持 ESM 输出；dts 插件有已核对的生成失败与平台相关 issue（#4133、#4236、#4197）。OpenShift、Backstage 都以 npm SDK 包承载类型与 API。
5. **（把握：中）** 设计系统做成自有包并由宿主作为单例共享：组件源码归自己所有，底座库（全新项目可倾向 Base UI，Radix 亦可）封装在包内，不向插件暴露底座 API。补一条插件样式约定：插件要么只用宿主导出的组件与 token，要么自带不含 preflight 的 utilities 产物并锁定与宿主相同的 Tailwind v4 小版本。
   - 理由：shadcn/ui 2026-07 起默认 Base UI 但明确 Radix 不弃用，所以换底座是倾向而非必须；封装后底座可换且不进入插件 API。Nx 的 Tailwind v4 + MF 指南依赖宿主构建期扫描 remote 源码，对运行时插件不成立，后半条约定是推断，需原型验证。
6. **（把握：中）** 扩展包格式改为“一个顶层引用 + 多个标准子制品”：chart 保持标准 Helm OCI 制品（可被 helm 直接拉取），前端产物是带自有 artifactType 的独立制品，用 OCI index 把两者和扩展元数据绑在一个 digest 下，只对顶层 digest 签名和校验。不要把前端产物塞进 chart，也不要把 Helm 跳过未知层这一未文档化行为作为唯一路径。
   - 理由：Helm 文档只定义 config、chart、prov 三种内容，跳过额外层只是 main 分支源码行为（未实测）。OCI image-spec 1.1 为 manifest 与 index 提供 artifactType，ORAS 与 Flux layerSelector 证明多层/多制品可行，但上游没有“chart + UI”的标准。
7. **（把握：中）** 基线工具版本改为 Helm 4 SDK（v4.3.x）与 cosign v3 bundle 格式（控制器内用 sigstore-go v1.4.x 校验）；离线场景使用密钥或私有 trusted root，不依赖公网 Rekor/Fulcio。离线制品仓库的前置检查改为“能存取带 subject/artifactType 的 OCI 1.1 manifest，且镜像同步流程会带走 referrers”，Referrers API 本身列为可选；验证接口做成可插拔，notation 留作后续。
   - 理由：Helm 3 安全修复截止 2027-02-10；cosign 官方称 v4 将移除旧功能；notation CLI 自 2025-04 起没有新的正式版。go-containerregistry 默认开启 referrers tag 回退，所以原先“registry 必须支持 Referrers API”的前提过强，但各 registry 与同步工具的实际行为仍需实测。
8. **（把握：中）** “自动生成列表与表单”拆开写：列表直接用 apiserver 的 Table 响应（CRD additionalPrinterColumns），扩展包可选覆盖列定义；表单为三层：schema 生成骨架（RJSF v6）、扩展包内可选的 UI 提示资源（控件、分组、引用选择器）、YAML 编辑器兜底。校验以 apiserver 的 server-side dry-run 结果为准并回填到表单，设计文档里不要承诺任意 CRD 都有完整表单。
   - 理由：Table 表示是 Kubernetes 稳定 API；OpenShift 用 RJSF + x-descriptors、mogenius 用自动生成后人工整理，都是“骨架 + 提示层”。preserve-unknown-fields、int-or-string、CEL 规则无法仅凭 schema 在前端表达；dry-run 回填是推断，未查到现成参考实现。

## 未决问题

- 首发是否允许非本团队编写的第三方插件？这决定跨域 iframe 桥接是首发必需还是后续工作。
- cosign v3 bundle 在离线常用 registry（Harbor、distribution、zot）上的实际存储路径（Referrers API 还是 sha256-<digest> 回退标签），以及镜像同步工具是否会带走 referrers，需要实测；cosign 是否以默认选项调用 go-containerregistry 也未逐行核对。
- Helm 跳过 chart manifest 中未知层的行为只有 main 分支源码依据，没有文档或 HIP 承诺；Harbor、Flux helm-controller、Artifact Hub 对这类制品的表现未测。
- Tailwind v4 在多个独立构建的 MF remote 共存时的 @property 重复注册与 layer 顺序行为，没有针对运行时插件的权威资料，需要做原型验证。
- Rspack 是否计划内建 MF 2.0 未能确认；Backstage 新前端系统是否已发 1.0 正式版也未能确认（v1.50 至 v1.56 发布说明中未见，仅确认 v1.49.0 为 RC）。
- KubeSphere Community Edition 4.2 的源码是否公开未核实（主仓库 master 最近提交为 2026-07-15，但 release 停在 v4.1.3）。
- React 19 作为共享单例时，计划复用的第三方组件（图表、终端、编辑器等）是否都已兼容，需要按实际依赖清单逐个确认。
- 因 WebSearch 配额耗尽未能核实：Rancher questions.yaml 的表单生成机制、MF 2.0 对 SRI/完整性校验的支持、Grafana 沙箱的底层实现。
