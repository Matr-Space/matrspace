# 项目官网

MatrSpace 的项目官网与随版本发布的文档，线上由 GitHub Pages 在 https://matr-space.github.io/matrspace/ 提供（站点在子路径 `/matrspace/` 下），同时随离线包与官网包离线交付。纯 HTML + CSS + 少量原生 JS，不引任何外部资源（字体、脚本、统计、图片外链），断网可用；站内链接都用相对路径，构建结果直接用 `file://` 打开也能浏览。这个文件是站点的开发说明，不进构建结果。

## 结构

```
website/
├── index.html                    首页：定位、差异化、核心能力、架构图、三步上手、当前状态
├── download.html                 发行物、校验方法、主机要求、内含的上游组件
├── roadmap.html                  三个阶段的交付范围，标出本预览版已有的部分
├── community.html                DCO、RFC 流程、安全问题报告、许可
├── 404.html                      页面不存在
├── docs/
│   ├── index.html                文档首页
│   ├── quick-start.html          快速开始
│   ├── install.html              安装指南
│   ├── concepts.html             概念
│   ├── architecture.html         架构
│   └── user-guide.html           控制台使用
├── releases/
│   └── v0.3.0-alpha.1.html       发行说明
└── assets/
    ├── site.css                  全站共用样式
    └── site.js                   代码块的“复制”按钮
```

## 约定

- 每页的页头（品牌、主导航）、预览版横幅与页脚逐字一致，只有相对路径前缀（`../`）与当前项的 `aria-current="page"` 不同。改其中一处时，所有页面一起改。
- 文档页（`docs/` 与 `releases/`）另有左侧的文档目录，同样逐页一致。
- 颜色、圆角、间距与字体取自控制台的设计令牌 `console/packages/ui/src/styles/tokens.css`，变量名照抄在 `assets/site.css` 开头；改令牌时两边一起改。深色模式跟随系统（`prefers-color-scheme`）。
- 架构图是内联 SVG，颜色用 `site.css` 里的类与变量，随深色模式切换。
- 中文为主（`lang="zh-CN"`）。写法：简洁的技术中文，不用营销腔，不用感叹号；不写没有依据的数字、用户、评价与承诺。内容的依据是总体设计（`docs/design/00-overall-design.md`）与本版的发行物说明。
- 链接到某个目录时写明 `index.html`：`file://` 不会自动取 `index.html`。
- `404.html` 可能出现在站点下任意深度的路径上（GitHub Pages 对不存在的路径都返回它）。它的 `<head>` 里有一段内联脚本，在 http(s) 下插入 `<base>`：`*.github.io` 的项目站点取第一段路径（`/matrspace/`），其他托管取 `/`，并把页内锚点改成本页的完整地址；`file://` 下不处理。部署到其他主机的子路径下时要改这段脚本。
- 页脚的“私下报告安全问题”直接链到 GitHub 的私有漏洞报告页。

## 占位符

正文里出现版本号、日期与下载地址的地方写占位符，构建时替换：

| 占位符 | 替换为 |
|---|---|
| `@@VERSION@@` | 版本，例如 `v0.3.0-alpha.1` |
| `@@DATE@@` | 日期 `YYYY-MM-DD`：取环境变量 `SOURCE_DATE_EPOCH`（UTC），没有就取当天（UTC） |
| `@@RELEASE_URL@@` | 发布页地址，缺省 `https://github.com/Matr-Space/matrspace/releases/tag/<版本>` |

发行说明的文件名（`releases/v0.3.0-alpha.1.html`）与指向它的链接写的是确切版本，不用占位符。发新版本时新增一页发行说明，并把页头横幅、页脚、文档目录与首页里指向它的链接改过去；构建时没有与版本同名的发行说明会打印警告。

## 构建

```sh
hack/build-website.sh <输出目录> <版本> [发布地址]
# 例如
hack/build-website.sh /tmp/matrspace-site v0.3.0-alpha.1
```

脚本把本目录复制到输出目录（不含这个 README），替换占位符，然后检查：

1. 输出里不再有 `@@`；
2. 所有 HTML 的 `href`、`src` 与 CSS 的 `url()`、`@import`：站内引用是相对路径且指向存在的文件，带 `#片段` 的目标页里有这个 `id`；资源不来自外部（`data:` 除外）。

任何一项失败都报错退出。输出目录须不存在、为空，或者是这个脚本以前的输出（会先清空）。

## 本地预览

直接用浏览器打开构建结果里的 `index.html`，或者起一个本地静态服务：

```sh
python3 -m http.server --directory <输出目录> 8000
# 浏览器打开 http://localhost:8000/
```

编辑时也可以直接打开本目录里的页面预览，只是占位符还没有替换。
