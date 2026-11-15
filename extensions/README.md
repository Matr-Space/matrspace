# extensions

一方扩展：以扩展包交付的可选能力（如可观测、GitOps、AI 助手、AI 算力套件），与第三方扩展用同一套扩展契约。

- 阶段一还没有扩展框架后端，不能安装扩展包；基础监控、GPU 监控、集群创建向导先作为仓库内的内置模块，按扩展点编写，随内核发布，阶段二起改造成扩展（总体设计 3.2 交付形态表）。
- 集群生命周期（Cluster API 与已有主机 provider）是系统扩展，provider 代码在 `providers/host/`，它的 CRD 生成到 `providers/host/config/crd/bases/`，不与内核的 CRD 混放。
- TODO(总体设计第 6 节、4.7、4.9；RFC 0003 §3.2)：应用交付、助手、算力套件的 API 类型与 CRD 放在各自的扩展目录（如 `extensions/<名>/api`），随扩展包交付，不进内核的 api module（`api/` 只有内核六组）。资源名按总体设计第 6 节只列名字，范围与字段等各自的扩展设计：
  - `app.matrspace.com`（应用交付扩展）：Application、Release、AppTemplate；
  - `ai.matrspace.com`（助手扩展）：ModelProvider、Assistant、Runbook；（算力套件）GPU 模式的声明、推理服务的自有 API。

设计依据：

- 总体设计 3.2（交付形态）、4.7（扩展框架）、4.9（AI 原生层）、第 6 节（`app`、`ai` 组归属扩展）。
- RFC 0003（扩展契约）：第 3 节（扩展包格式）、第 5 节（生命周期对象）、第 7 节（后端权限）、第 12 节（交付形态）。
