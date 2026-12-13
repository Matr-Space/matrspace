# test/integration/supplychain

供应链的集成测试（实现规格 supplychain §17.2；计划 v0.3.0 检查点 1 的 CI job `supplychain`，SC-W16 提前做的一部分）。
测试文件带构建标签 `integration`，默认的 `go test ./...` 不编译它们；`make ci-go` 只对它们做导入检查、vet 与 lint
（`verify-integration-supplychain`），运行在 CI 的 `supplychain` job 里。

## 运行

```sh
make test-integration-supplychain        # 先 make cosign，再 go test -tags integration ./test/integration/supplychain/... -v
```

要 docker（Linux 容器；Docker Desktop、colima 都行）。第一次运行要拉两个镜像。zot 的回收用例最费时：至少等 4 分钟，
还要等平台那边每个仓库都在内容满 1 分钟之后被回收扫过一次（zot 一轮扫描里每个仓库之前有至多 30 秒的随机延迟，十几个
仓库一轮要几分钟），本地实测 5–6.5 分钟，上限 15 分钟；其余用例与它并行，整套本地约 6.5 分钟。docker 不可用、找不到 cosign 时用例跳过；设
`MATR_REQUIRE_INTEGRATION=1` 时改为失败（CI 设了）。

| 环境变量 | 默认 | 说明 |
|---|---|---|
| `MATR_REQUIRE_INTEGRATION` | 空 | 为 `1` 时 docker 或 cosign 不可用就失败而不是跳过 |
| `MATR_INTEGRATION_DOCKER` | PATH 里的 `docker` | make 传入 `DOCKER` |
| `MATR_INTEGRATION_COSIGN` | `<仓库根>/bin/cosign` | cosign v3.1.6；make 传入 `COSIGN` |
| `MATR_INTEGRATION_IMAGE_MIRROR` | 空 | ghcr.io 的镜像站前缀（如 `ghcr.m.daocloud.io`）；digest 不变，docker 按 digest 校验 |

make 一侧另有 `COSIGN_DOWNLOAD_BASE`（cosign 发布资产的镜像站，sha256 不变）。测试进程被杀、来不及删的容器：

```sh
docker rm -f -v $(docker ps -aq --filter label=com.matrspace.test=supplychain-integration)
```

## 钉住的上游

| 组件 | 钉法 | 来源 |
|---|---|---|
| zot v2.1.24 | `ghcr.io/project-zot/zot@sha256:d8e10654…`（多架构索引） | ghcr.io 对标签 `v2.1.24` 的 manifest 应答（`Docker-Content-Digest`，与内容的 sha256 一致） |
| distribution 3.1.4 | `ghcr.io/distribution/distribution@sha256:94008c39…`（多架构索引） | ghcr.io 对标签 `3.1.4` 的 manifest 应答 |
| cosign v3.1.6 | 四个平台二进制的 sha256（`mk/supplychain-integration.mk`） | 上游随版本发布的 `cosign_checksums.txt` |

完整的 digest 与说明在 `registries_test.go` 与 `mk/supplychain-integration.mk` 的注释里。

## 用例

| 用例 | 内容 |
|---|---|
| `TestMirrorPushVerify` | 夹具版本（基础包与两个离线软件源包，含 docker schema 2 的上游镜像、系统镜像包 index、SBOM 与签名）经 `mirror.Push` 推进 zot 与 distribution，再深度 `mirror.Verify`：zot 上用只读的 `matr-reader`，签名经 Referrers API 找到；distribution 上经回退标签。重复推送不上传；仓库作为源推回 layout 也核对通过 |
| `TestExtMirrorChain` | 样例扩展（顶层 index 加五个子项）在 zot 上由平台的 Go 签名器签名，经 `oci.MirrorRepository` zot → distribution → zot 往返，每一跳顶层 digest 不变、子项齐全、签名按目标能力存放并验签通过 |
| `TestCosignInterop` | 双向互通（§6，决定 K-94），zot 与 distribution 各一遍，三种 subject（OCI 镜像、OCI index、docker schema 2 镜像）：Go 签名器签 → `cosign verify` 通过、换钥匙失败；`cosign sign` → `sigverify` 通过（谓词类型、来源）、换钥匙为 SignatureInvalid；钥匙格式两个方向（`sign.GenerateKey` 的加密私钥给 cosign 用，`cosign generate-key-pair` 的私钥给 `sign.LoadKey` 用）；`SHA256SUMS` 的 bundle 与 DER 签名（`cosign verify-blob`、`cosign sign-blob` → `sigverify.VerifyBlob`、`openssl dgst`） |
| `TestZotRetentionGC` | 渲染的配置只把 `gcDelay`、`gcInterval`、`retention.delay` 缩到 1 分钟。推送后至少 4 分钟、且 zot 日志表明每个仓库都在最后一次写入满 1 分钟之后被回收处理过：版本里的每个 manifest、index 子项、referrer 与 blob（回收前走图得到的完整清单）都还在，深度核对通过；未打标签的 manifest、被抢走标签的 index 与它的子项也还在。对照组（同样的配置去掉保留策略）里后面这些被回收；两边无引用的 blob 都被回收，证明回收确实在跑 |
| `TestZotRenderedConfig` | 渲染的配置在 zot 上的认证与访问控制：匿名与错误口令 401（Basic 质询），`matr-reader` 只读、`matr-import` 读写 `matrspace/**`，两者都不能删除、碰不到前缀之外 |
| `TestZotDockerSchema2Compat` | 决定 K-108 的两面：未经改动的渲染结果带 `http.compat ["docker2s2"]`，`matr-import` 推得进 docker schema 2 manifest，`matr-reader` 读回的媒体类型、digest 与字节不变；去掉这一项时 zot 回 415（见下） |

## cosign 的确切写法（v3.1.6，离线）

实现规格 §3.4 要求互通测试之后记下确切的参数。测试里 cosign 的 `HTTP(S)_PROXY` 指向一个不可连接的本机端口，只放行
回环地址：下面这些命令都不联网（不取 TUF 根、不上传透明日志、不取时间戳）。

```sh
cosign signing-config create --out signing-config.json            # 不带任何服务
COSIGN_PASSWORD=… cosign sign --key release.key --signing-config signing-config.json --yes \
  --registry-cacert ca.crt <仓库>/<路径>@sha256:…
cosign verify --key release.pub --insecure-ignore-tlog=true --registry-cacert ca.crt <仓库>/<路径>@sha256:…
cosign verify-blob --key root.pub --bundle SHA256SUMS.sigstore.json --insecure-ignore-tlog=true SHA256SUMS
COSIGN_PASSWORD=… cosign sign-blob --key root.key --signing-config signing-config.json \
  --bundle SHA256SUMS.sigstore.json --yes SHA256SUMS
openssl dgst -sha256 -verify root.pub -signature SHA256SUMS.sig SHA256SUMS
```

仓库凭据经 `DOCKER_CONFIG` 下的 `config.json` 给出，不用 `--registry-password`（口令不进进程参数）。

## 配置不改动

`startZot` 把 `registry.RenderZotConfig` 的输出原样写进容器：只有用例明写的改动（回收用例的对照组去掉保留策略，
`TestZotDockerSchema2Compat` 的对照去掉 `http.compat`）才会改配置，测试不替产品补任何一项。渲染结果有缺陷时用例失败，
而不是被测试悄悄修好、CI 绿着生产却出错。

## 发现的问题

- 本套测试第一次运行时发现 `registry.RenderZotConfig`（`internal/hostops/registry/zot.go`）没有写
  `http.compat ["docker2s2"]`：zot v2.1.24 不带它时对 docker schema 2 manifest 与 docker manifest list 的 PUT 回 415。
  版本里的上游镜像原样保留（决定 K-100），`hack/release/images.lock` 里的 coredns、etcd 就是 docker manifest list、
  子项是 docker schema 2，install.sh 第 5 步的 `mirror push` 因此会失败。已按决定 K-108 改正：渲染结果总是带这一项，
  `registry` 的金样与单元测试固定它，`TestZotDockerSchema2Compat` 在真实的 zot 上核对有它能推、没它被拒。

## 没做的

- zot 内置校验（imagetrust，§17.2 最后一条，验证 10 ⑥）：只作参考、不是门禁，平台不依赖它；要开 search 扩展。
- `make release-dev` 的真实迷你版本：发布工具（P2.11）还没有，这里用 `manifesttest` 的夹具，形状与 §4、§5、§8 一致。
- 实验室虚拟机与 kind 上的步骤（§17.3、§17.4）在 `hack/lab/e2e-supplychain.sh`（P4.3）。
