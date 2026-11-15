# 验证 4：内嵌授权服务器用哪个库（原型）

总体设计 11.1 第 4 项、RFC 0001 §16 验证 4。报告在主分支的 `docs/validations/04-authserver-lib.md`。

## 结构

| 目录 | 内容 |
|---|---|
| `config/crds.yaml` | 原型用的三个 CRD：`OAuthAuthorizationCode`、`OAuthGrant`、`Revocation`（RFC 0001 §8.2 候选 B、§8.3，暂名） |
| `internal/kstore` | CRD 落点：直读、比较并交换、判定表、软上限、TTL 回收；`lagged.go` 是对照实验用的“落后的缓存” |
| `internal/keys` | 密钥环：按用途分环、三种状态、签名只经 `crypto.Signer` |
| `internal/creds` | 网关自己签发的凭据：会话 cookie、集群断言、直连令牌、扩展身份凭据；验证方矩阵用的核对函数 |
| `internal/selfx` | 网关自己实现的令牌交换（直连令牌与助手委托令牌，两个库都用），挂在库之前；库原生的令牌交换只在探测里经 `X-Spike-Native` 使用 |
| `internal/harness` | envtest、ResourceQuota 控制器的替身、副本进程、OAuth 客户端、全部场景与结果记录 |
| `zitadelas` | `github.com/zitadel/oidc/v3` 的适配层与测试（Go 1.26） |
| `authelia` | 单独的 module（`authelia.com/provider/oauth2` 要求 go ≥ 1.27.0）：`autheliaas` 适配层与测试（`secret_test.go` 是授权码 HMAC 全局密钥的共享与轮换） |
| `results/` | 最近一次运行的结果（每个场景一个 `.json` 与 `.txt`） |

## 运行

```sh
./run.sh suite        # 两个库的正确性场景
./run.sh load 10m     # 两个库的负载场景（每秒 20 次登录 + 50 次刷新）
./run.sh load-fsync 10m   # 只跑 authelia，etcd 不带 envtest 默认的 --unsafe-no-fsync=true
```

需要 Go 1.26 与 envtest 资产（仓库根目录 `make envtest`，或设 `KUBEBUILDER_ASSETS`）。authelia 的 module 用
`GOTOOLCHAIN=auto` 切到 go.mod 里写的 go1.27.4。每个场景起 3 个副本进程（重新执行测试二进制），共用一套 envtest。
