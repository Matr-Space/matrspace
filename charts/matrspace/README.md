# matrspace（内核 chart）

在已有集群上安装 MatrSpace 内核：`matr-apiserver`（网关）与 `matr-controller-manager` 两个 Deployment，控制台静态资源在网关镜像里（总体设计 3.2）。`matrctl` 引导 hub 时也用它安装内核（总体设计 4.6）。

脚手架阶段：模板齐全、能通过 `helm lint` 与 `helm template`；controller-manager 的 RBAC 取自 `+kubebuilder:rbac` 标记生成的规则，网关的 RBAC 还是占位；二进制只响应健康检查（网关另提供控制台静态资源）。

## 安装

```sh
# 开发期：CRD 先手工装（原因见下文“为什么 CRD 不在 crds/ 目录”），分两步：
# 1. 内核的 CRD（六个内核组，含 ops 组的四个 CRD）
kubectl apply --server-side -f config/crd/bases/
# 2. 只在需要自建集群时：集群生命周期系统扩展的 CRD（RFC 0004 §17.2 第 7 步；只纳管的用户不装）
kubectl apply --server-side --field-manager=matr-extension -f providers/host/config/crd/bases/

helm install matrspace charts/matrspace \
  --namespace matr-platform --create-namespace \
  --set global.imageRegistry=<内置仓库或自带仓库的地址> \
  --set apiserver.tls.secretName=<网关证书所在的 kubernetes.io/tls Secret> \
  --set apiserver.externalURL=https://<hub 的对外入口地址>
```

本地 kind 开发用 `make dev`（或 `make deploy-dev`），取值见 [ci/kind-hub-values.yaml](ci/kind-hub-values.yaml)。

- 对象名与 ServiceAccount 名是固定的（`matr-apiserver`、`matr-controller-manager`，RFC 0001 §9.1），集群级对象名是 `matr:apiserver`、`matr:controller-manager`，所以一个集群只装一份。
- 内核在 hub 上装在平台命名空间 `matr-platform`（RFC 0001 §14 的命名空间表，决定 H-5）；本地 kind 开发同样，`hack/kind-up.sh` 会建好它。不要装进 `matr-system`：它在所有集群（含 hub）上只作 agent 一侧的命名空间（RFC 0002 §7.1）。

## 内核依赖

总体设计 3.2 的交付形态表：内置仓库与 cert-manager 是“内核依赖”，用 Helm 装在已有集群上时由用户自备，本 chart 不安装、也不声明为子 chart 依赖。

| 依赖 | 本 chart 里的对应取值 |
|---|---|
| 内置仓库（zot），或用户自带的仓库 | `global.imageRegistry`（各组件可用 `<组件>.image.registry` 覆盖）。离线安装时填 hub 初始化时固定的仓库地址（总体设计 4.10） |
| cert-manager | `apiserver.tls.certManager.enabled` 为 `true` 时渲染一个 `Certificate`，由 `issuerRef` 指定的签发器签发网关证书；用户自带证书时改设 `apiserver.tls.secretName` |

两者都不设时渲染失败：网关是 hub 的唯一入口，承载会话 cookie、API 令牌与 OAuth 授权码，默认值不能是明文。二进制同样在没有证书时拒绝启动。只有显式设 `apiserver.tls.insecurePlaintext: true`（传 `--insecure-serve-plaintext`）才以明文 HTTP 提供服务，只用于开发与测试。

开发环境同样走 TLS：`make dev-pki` 用 `hack/devpki` 生成开发 CA 与网关证书（`hack/.pki/`），`make deploy-dev` 把证书写成 Secret `matr-apiserver-tls`，`ci/kind-hub-values.yaml` 设 `apiserver.tls.secretName` 指向它；agent 经 `hub.caBundle`（`--hub-ca-file`）信任开发 CA。

## 端口

二进制的默认端口与本 chart 一致；chart 也会把端口经命令行参数显式传给二进制。

| 组件 | 端口 | 用途 | 命令行参数 |
|---|---|---|---|
| matr-apiserver | 8443 | 业务（HTTPS），经 Service `matr-apiserver` 的 443 暴露。业务端口上没有 `/healthz` 与 `/readyz` | `--bind-address` |
| matr-apiserver | 8081 | 健康检查（HTTP）：`/healthz`（存活）、`/readyz`（就绪） | `--health-probe-bind-address` |
| matr-controller-manager | 8081 | 健康检查（HTTP）：`/healthz`、`/readyz` | `--health-probe-bind-address` |
| matr-controller-manager | 8443 | 指标（HTTPS，经 TokenReview 认证、SubjectAccessReview 授权）：`/metrics`。抓取方绑定 ClusterRole `matr:metrics-reader`；Service `matr-controller-manager-metrics` 默认不建（`controllerManager.metrics.service.enabled`） | `--metrics-bind-address` |

其余参数：`--leader-elect`（控制器管理器，取 `controllerManager.leaderElection`）；`--agent-certificate-validity`（控制器管理器，取 `controllerManager.agentCertificateValidity`）；`--tls-cert-file`、`--tls-private-key-file`（网关，配置了证书时传，路径为 `/etc/matrspace/tls/tls.crt` 与 `tls.key`，Secret 以 `0440` 挂载）；`--insecure-serve-plaintext`（只在 `apiserver.tls.insecurePlaintext` 为 true 时）；`--external-url`（取 `apiserver.externalURL`）。参数一律经 `quote` 输出。两个组件的 `/tmp` 是 emptyDir，上限 `tmpSizeLimit`（默认 64Mi）。

## 为什么 CRD 不在 crds/ 目录

总体设计 4.6“CRD 生命周期”：CRD schema 的演进等同于数据库迁移，所以 CRD 由平台控制器（`matr-controller-manager`）安装和升级，并自带存储版本迁移器，不放在 Helm 的 `crds/` 目录里。

- Helm 只在首次安装时创建 `crds/` 里的 CRD，之后既不升级也不删除它们，内核升级时 schema 会停在旧版本。
- 存储版本迁移要在升级 CRD 的同一个流程里编排，Helm 做不到；Kubernetes 内置的 StorageVersionMigration 到 1.37 才 GA，以 1.36 为基线时不能依赖它。
- 把 CRD 改成普通模板放进 `templates/` 也不行：`helm uninstall` 会连带删除 CRD 和全部平台对象（hub 的 etcd 就是全平台唯一的数据库）。

控制器接管之前，开发期手工安装（`make install-crds`；需要自建集群时另加 `make install-provider-crds`）。内核 CRD 的安装与存储版本迁移在 `matr-controller-manager` 里的落点是 `internal/controllers/crds`（目前只有接口与占位）。

## 主要取值

完整的取值与注释见 [values.yaml](values.yaml)，取值的类型由 [values.schema.json](values.schema.json) 校验。

| 取值 | 默认 | 说明 |
|---|---|---|
| `global.imageRegistry` | 空（必填） | 镜像仓库地址；为空时渲染失败。本地 kind 开发用 `ci/kind-hub-values.yaml` 的 `localhost:5001` |
| `global.imagePullSecrets` | `[]` | 拉取镜像用的 Secret |
| `<组件>.image.repository` / `tag` / `digest` | `matr-apiserver` 等 / 空（取 `appVersion`）/ 空 | 设了 `digest` 就按 digest 引用 |
| `apiserver.service.type` / `port` / `nodePort` | `ClusterIP` / `443` / 空 | 本地 kind 的 hub 用 `NodePort` 与 `30443`（见 `test/e2e/kind/hub.yaml`） |
| `apiserver.tls.*` | 空（必填其一） | `secretName` 或 `certManager`；都不设时渲染失败，除非显式 `insecurePlaintext: true`（只用于开发与测试）。见上文“内核依赖” |
| `apiserver.externalURL` | 空 | hub 的对外入口地址，传 `--external-url`（允许的 Origin 由它推出） |
| `controllerManager.metrics.service.enabled` | `false` | 是否建指标的 Service |
| `tmpSizeLimit` | `64Mi` | `/tmp` 的 emptyDir 上限 |
| `controllerManager.leaderElection` | `true` | 选主 |
| `controllerManager.agentCertificateValidity` | `720h` | 平台级的 agent 证书有效期，传 `--agent-certificate-validity`；只收整小时，`168h`–`2160h`（7–90 天，schema 校验）。单个集群可经 `spec.agent.certificateValidity` 再缩短；最长可容忍离线时间是它的一半（RFC 0002 §4.4） |
| `admission.requireReauth` | `false` | 为真时，经网关吊销 agent 证书、改特权档位、把已有集群的批准方式由 `Manual` 改成 `Automatic`（此后凭令牌的入网请求不经人工核对就批准）、批准或拒绝 Enrollment 另要求本次操作的重新认证（附加信息 `matrspace.com/reauth=true`，RFC 0001 §6.10）。默认假是决定 K-39 的退路：网关的重新认证（计划 P3.4）落地前设为真，这些操作经网关一律被拒；P3.4 落地后默认改为真。本地管理员（`system:masters`、`kubeadm:cluster-admins`，决定 XK-48）不受约束；网关签发 join 令牌与恢复令牌的端点不论取值都只收会话（决定 K-17） |
| `rbac.create` | `true` | 是否创建两个组件的 RBAC。controller-manager 的集群规则取自生成的 `files/controller-manager-rules.yaml`；另有 ClusterRole `matr:metrics-reader` |
| `<组件>.resources` | 请求 100m / 128Mi，内存上限 512Mi | 总体设计 3.2 的目标：两个 Deployment 空载内存合计不超过 1 GiB |

本地 kind 开发时的一组取值见 [ci/kind-hub-values.yaml](ci/kind-hub-values.yaml)。

## 待补

- RBAC：网关的权限以 RFC 0001 §9.1 的表为准，见 `apiserver-rbac.yaml` 里的 TODO；控制器的权限由 `+kubebuilder:rbac` 标记生成（`files/controller-manager-rules.yaml`），写权限随各控制器的实现补标记。
- hub 侧两个 impersonator（`matr-platform` 里的 `matr-hub-impersonator-console`、`matr-hub-impersonator-mcp`，RFC 0001 §9.1）与网关按名字取令牌的绑定。
- 网关所在命名空间的 NetworkPolicy（RFC 0002 §9）、多副本与 PodDisruptionBudget（RFC 0001 §7.2）。
- 入口证书改为已定的落点：由服务端中间 CA 经 `matr-pki-server` 里的命名空间级签发器签出，Secret 为 `matr-ingress-tls`，1 年，剩余 1/3 时续签，ECDSA P-256（RFC 0002 §4.3，决定 H-3），随网关实现改。
- 认证源的主机名（RFC 0001 §6.10、RFC 0004 §17.2，决定 H-2）：用 Helm 安装时与入口地址一样由安装参数给出，必填，首装时固定，安装不提供关掉认证源的选项。它是与入口不同的另一个域名或另一个 IP，不能用入口的地址换端口代替；认证源与入口共用一张入口证书，主体备用名含这两个主机名，用户自带证书时同样要含。网关二进制还没有对应参数，随网关实现补上取值与参数；在此之前用 `certManager` 时把两个主机名都写进 `apiserver.tls.certManager.dnsNames`（用 IP 时写进 `ipAddresses`）。见 `values.yaml` 里 `apiserver.externalURL` 上方的 TODO。
- hub 进入 (h1) 的确认的初值（RFC 0001 §9.3、RFC 0002 §8.1 与 §13.3，决定 H-7）：hub 自身平台 Cluster 的 `spec.impersonation.mode` 可以在 chart 取值里给初值 `HubLegacyScoped`。它只对 `spec.type: Hub` 有效；只是允许，集群控制器连续判定受限 impersonation 不可用才切到 (h1)，每次切换都写事件并告警；由集群控制器在首次创建 `Hub` Cluster 时写入；之后要设为 `HubLegacyScoped`，只能用本地 `matrctl` 与 hub 的管理员 kubeconfig 写，经网关写不进。随集群控制器实现补上取值，见 `values.yaml` 里 `controllerManager` 上方的 TODO。
- 发布形态：OCI chart，随版本元组签名并附 SBOM（总体设计 10.2、10.4）。

设计依据：总体设计 3.2（组件清单与交付形态）、4.6（hub 自身：引导与 CRD 生命周期）、7.1（Kubernetes 版本）、10.1；RFC 0001 §6.10、§9.1、§9.3、§14；RFC 0002 §4.3、§7.1、§8.1、§13.3；RFC 0004 §17.2。
