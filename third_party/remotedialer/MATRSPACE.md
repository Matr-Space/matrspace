# remotedialer v0.6.2 的 MatrSpace 补丁版

本目录是 [github.com/rancher/remotedialer](https://github.com/rancher/remotedialer) v0.6.2
（`h1:H3NpVN5kSFK1GbNNlqphfLtJXnRbGp+5wowqo8mSwVI=`）加上两处补丁，根模块的 `go.mod` 用
`replace github.com/rancher/remotedialer => ./third_party/remotedialer` 接入。这是 RFC 0002 §9.2 写明的备选
“在 (a) 的基础上由 B 线维护补丁分支”：验证 3 之后的做法是不改库、只用会话层，复核又查出一处包装层绕不开的
库内缺陷（补丁 1），只能改库。

- 只收根包、`metrics` 子包、上游的测试、`go.mod`、`go.sum`、`LICENSE` 与 `README.md`；`client/`、`server/`、
  `dummy/` 三个示例程序与 `docs/`、`.github/`、`Makefile`、`VERSION.md` 不收。
- 除下面列出的补丁文件与本项目加的文件外，每个文件都与上游 v0.6.2 逐字节相同。`make verify-remotedialer-fork`
  （`mk/tunnel.mk`，在 `make ci-go` 里）核对这一点，并以 `-race` 跑本目录的测试；本目录是嵌套的模块，根模块的
  `./...` 不含它。
- 许可：Apache License 2.0，`LICENSE` 原样保留；改过的文件在改动处标“MatrSpace patch N”（Apache 2.0 §4(b)）。
  发行包的第三方声明（`hack/release/notices.py`）从本目录取 `LICENSE`。

## 补丁

| 补丁 | 文件 | 内容 |
|---|---|---|
| 1 反压 | `back_pressure.go` | 上游每条流只有一个 `paused`：本端接收缓冲超过 `MaxBuffer`（2 MiB）时 `Pause` 置它并通知对端，对端要求暂停时 `OnPause` 也置它，而 `connection.Write` 只等它。接收方的缓冲一越线，接收方自己的写也停住；只在输出被读走时才读输入的应用（回显、cat、请求/响应式的端口转发、经 exec 的 rsync）再也读不到 256 KiB 的恢复线以下，两个方向永久停住，会话却一直在。补丁把两者分开记：`paused` 只记对端的要求（`OnPause`、`OnResume`），`Write` 只等它；`pauseSent` 只记本端发出的要求（`Pause`、`Resume`），只决定要不要发 `Resume` |
| 2 写超时 | `connection.go`、`back_pressure.go` | ① `Write` 返回时停止盯截止时间：上游只在等过对端时才取消，写成功的连接到了截止时间照样被关闭；② `backPressure.Wait` 不再在第一次被唤醒后丢掉截止时间，截止时间管到整个 `Write`；③ `Pause`、`Resume` 在锁里读写截止时间（上游直接读字段，与 `SetWriteDeadline` 竞争；crypto/tls 发 close_notify 时会设写截止时间） |

本项目加的文件：`MATRSPACE.md`（本文）、`matrspace_patch_test.go`（每处补丁的回归用例，在上游 v0.6.2 上都失败或
停住）。包装层的端到端回归用例是 `internal/tunnel/remote/backpressure_test.go`（两个方向各 16 MiB，本副本与
peer 链路两条路径）。

## 没有改的上游问题

以下仍由包装层处理（`internal/tunnel/remote`），库里不改：

- ping、pong 处理函数在读协程里设写超时的竞争：包装层换掉处理函数（`wsconn.go`）；
- issue #269（`Session.pingCancel`）、#254：包装层的调用顺序规避（`race_test.go`、`upstream_repro_test.go`）；
- 单条消息没有大小上限（`syncConnections` 的 `io.ReadAll`、`Data` 整条拷进接收缓冲）：包装层在每条 WebSocket
  上设读上限（`maxTunnelMessage`）。
- `Pause` 只是建议：对端不理会时，接收缓冲仍然没有上限。读上限只挡住单条大消息，持有有效证书的恶意 agent
  仍能对一条读得慢的流连续送小消息，让网关为它多占内存（网关的会话级限额不在本补丁的范围内）。

## 换上游版本

1. 把新版本的上述文件原样复制进来，更新本文开头的版本与哈希、`mk/tunnel.mk` 的 `REMOTEDIALER_UPSTREAM` 与
   `REMOTEDIALER_UPSTREAM_SUM`；
2. 看上游是否已经修了补丁 1、2（`matrspace_patch_test.go` 在新版本上全过即已修）。修了的补丁删掉，并从
   `REMOTEDIALER_PATCHED` 里去掉文件；都修了就删掉本目录与 `go.mod` 里的 `replace`；
3. 没修的重新打上，`make verify-remotedialer-fork test-race-tunnel`。
