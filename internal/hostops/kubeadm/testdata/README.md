# CABPK 引导数据金样

`TestGoldens` 遍历本目录下的每一组金样。一组是一个子目录，里面有三种 CABPK 输出（lc §9.6）：

| 子目录 | 内容 |
|---|---|
| `init-cp/` | 首台控制面的 `kubeadm init` |
| `join-cp/` | 其余控制面的 `kubeadm join` |
| `join-worker/` | 工作节点的 `kubeadm join` |

每种输出三个文件：

- `bootstrap-data.yaml`：引导数据 Secret 的 `value`，逐字节保留（CABPK 的模板在块标量末尾留下只有空格的行，
  本目录的 `.editorconfig` 让编辑器不删它们）。证书与私钥的位置写 `@@PEM <文件>@@`（`<文件>` 是
  `ca.crt`、`etcd/ca.key`、`sa.pub` 这样相对 `/etc/kubernetes/pki` 的名字），测试运行时换成新生成的测试密钥；
  仓库里不放私钥（`TestNoPrivateKeysInTestdata` 检查）。
- `case.yaml`：补全的参数（主机 ID、节点名、节点 IP、标签与污点、版本、etcd tag）与期望的模式、端点。
- `completed.yaml`：补全后的 kubeadm 配置。改了补全规则就用 `go test ./internal/hostops/kubeadm -run TestGoldens -update`
  重写，再在评审里看差异。

`provisional/` 是暂定的一组（见其中的 `PROVISIONAL`）：按 CABPK v1.15.0 的模板源码与 lc §7.6.3 的集群模板手工渲染。
X1-14 在 kind 的 hub 上采集真实输出（lc §13.3 K2）后放进 `cabpk-v1.15/`，把 PEM 换成占位，补上 `case.yaml`、
用 `-update` 生成 `completed.yaml`，然后删掉 `provisional/`。适配器的允许清单（`config.go`）在那之后冻结：
之后加任何一项，都要有一组金样里出现它（`TestAllowlistsBackedByGoldens`）。
