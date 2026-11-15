# 验证 10 的原型：扩展包与签名在仓库间的往返

总体设计 11.1 第 10 项；RFC 0003 §3.1、§3.2、§4、§17；RFC 0002 §7.3、§17。报告在主仓库的 `docs/validations/10-oci-signing.md`。

这是限时验证的原型，不是产品代码：不进根 `go.work`，自成一个 module（`spike.local/ocisign`），构建时带 `GOWORK=off`。

## 内容

| 路径 | 做什么 |
|---|---|
| `cmd/ocisign` | 命令行：`build`（按 RFC 0003 §3.1、§3.2 构建扩展包与目录制品）、`sign`（用 sigstore-go 生成 cosign v3 形状的 bundle 并作为 referrer 推送）、`mirror`（`matrctl ext mirror` 最小形态）、`compare`（镜像前后对照）、`verify`（控制器验签路径）、`inspect`、`tags`、`tagspage`、`pki` |
| `internal/oci/build.go` | 顶层 index（`artifactType: application/vnd.matrspace.extension.v1`）+ 五类子项；目录索引与撤销制品。构建是确定的：同样的输入得到同样的 digest |
| `internal/oci/mirror.go` | 复制 index 与全部子项、层，探测目标的 Referrers API，再复制全部 referrer；目标没有 API 时由 oras-go 写回退标签 |
| `internal/oci/repo.go` | 发现：先查 Referrers API，再查回退标签，两条路的结果都记下 |
| `internal/oci/verify.go` | 验签：sigstore-go，`WithCurrentTime()` 或 `WithNoObserverTimestamps()`；公钥（带 `notBefore`/`notAfter`）与私有 CA 两种信任根；控制器侧的身份与代码签名用途核对；谓词类型核对 |
| `internal/oci/sign.go` | 不经 cosign 命令行的签名（与 cosign v3.1.4 相同的 bundle 与 referrer 形状），备用 |
| `internal/oci/pki.go` | 测试用私有 CA：根、中间、八类叶证书（代码签名、只有 serverAuth、没有 EKU、anyExtendedKeyUsage、别的 SAN、已过期、只有 DNS SAN、不受信的根） |
| `lab/` | 在验证服务器上跑的脚本：`pull.sh`（按上游 digest 拉镜像）、`up-registries.sh`、`harbor.sh`、`up-sync.sh`、`matrix.sh`（全部阶段）、`summarize.py`（汇总成表）、`followup.sh`（复核后的补充实验）、`cfg/`（zot 与 distribution 的配置） |
| `results/` | 一次完整运行的原始输出（主机路径已换成 `$WORK`），报告里的数字出自这里；`summary.md` 是 `summarize.py` 的输出，`run.log` 是各阶段的摘要行 |
| `results/followup/` | `followup.sh` 的输出：`zotreval-*.txt`（zot 内置校验何时重新判定旧签名）、`helmrepeat-*.txt`（Helm 按标签重复拉取）、`egress-ip.txt`（出网探测），`run.log` 是摘要行 |

## results 里各文件的来历

`results/` 不是一次 `matrix.sh` 调用的输出，是同一个 `out/matrix` 目录里几次调用的累积。`run.log` 按实际执行的先后追加，阶段的先后是：`setup publish direct offsign mirror sync harbor eku zottrust helm offline attest`，之后两条手工命令，最后 `zottrust2`。下面三个文件要特别说明：

- `zottrust-restart.txt`：不是分支里的脚本产生的，来自 `zottrust` 之后约 36 分钟（源 zot 上传 pub1 之后）的一条手工命令：先查 `ext/widgets:0.6.0`，`docker restart v10-zot`，再查 `ext/widgets:0.6.0` 与 `ext/widgets:0.6.1`，三行依次是这三次查询（命令本身没有留下，查的是哪个镜像按每行的签名个数推断）。
- `zottrust2.txt`：在上面那次手工重启之后约 2 分钟运行，所以其中 `before restart: ext/widgets:0.6.0` 已是 `IsTrusted: true`——旧签名是在那次重启时被重新判定的，不是 `zottrust2` 自己的重启。`zottrust2` 的“重启前”一行取决于 `zottrust` 之后 zot 有没有重启过；按上面“复现”的命令连续运行时，它紧接 `zottrust` 运行，看到的会是 `false`。要观察“上传公钥之后旧签名多久不重新判定”，用 `followup.sh zotreval`，它从空仓库开始、按时间记录，并且已进分支。
- `egress-ip.txt`：按 IP 连接的出网探测与路由表，来自一条手工命令（`offline` 阶段里每组只按域名探测）。可复现的版本是 `followup.sh egress`，输出在 `results/followup/egress-ip.txt`。

## 两个 go.mod

- `go.mod`：sigstore-go v1.4.0。它要求 Go 1.27.0，所以这份 module 写 `go 1.27.0`，用 go1.27.4 工具链构建。
- `go.sg130.mod`：sigstore-go v1.3.0（要求 Go 1.25.8），用仓库的 Go 1.26.1 构建：`go build -modfile go.sg130.mod`。两份构建跑同一组用例，用来确认结论不依赖 v1.4.0。

## 复现

服务器上（`$WORK` 默认 `~/validations/v10`，源码同步到 `$WORK/src/spike`）：

```bash
export GOPROXY=https://goproxy.cn,direct GOWORK=off GOFLAGS=-mod=mod CGO_ENABLED=0
GOTOOLCHAIN=go1.27.4 go build -o $WORK/bin/ocisign ./cmd/ocisign
GOTOOLCHAIN=local    go build -modfile go.sg130.mod -o $WORK/bin/ocisign-sg130 ./cmd/ocisign
# cosign v3.1.4 与 helm v4.3.2 用 go install 从源码构建到 $WORK/bin、$WORK/helm432
lab/pull.sh
lab/up-registries.sh && lab/harbor.sh up
lab/matrix.sh setup publish direct offsign mirror sync harbor eku attest zottrust zottrust2 helm offline
python3 -I lab/summarize.py $WORK/out/matrix
```

复核后的补充实验（不需要 Harbor，约 17 分钟；`zotreval` 与 `helmrepeat` 可以同时跑，`helmrepeat` 会等 `zotreval` 在 zot 上建好 `ext/widgets`）：

```bash
lab/followup.sh up
lab/followup.sh zotreval &      # 上传 pub1 后观察 15 分钟，再重启 zot
lab/followup.sh helmrepeat egress
wait
lab/followup.sh down
```

清理：`docker rm -f $(docker ps -aq --filter name=v10-)`，`lab/harbor.sh down`，`docker network rm v10-net v10-offline`。
