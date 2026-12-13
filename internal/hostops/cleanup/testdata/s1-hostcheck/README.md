# 补测 S1 的 hostcheck 记录（残留扫描的判定用例）

这里的 `*.txt` 取自分支 `spike/01-host-provider` 的 `spikes/01-host-provider/supplement/results/`：原型
`host/hostcheck.sh` 在 Cilium 主机上、按清理第 4 版（`v01-cleanup.v4.sh`）清理之后的输出。

| 文件 | 出处 | 内容 |
|---|---|---|
| `dc-after-delete.txt` | `dc/hostcheck-after-delete.txt` | A-4 的 Cilium 对照（Debian 13），删除集群后四台 |
| `dc2-after-delete.txt` | `dc2/hostcheck-after-delete.txt` | S-5 的计数运行（Debian 13），删除集群后四台 |
| `dc2-idle.txt` | `dc2/hostcheck-idle.txt` | 同上，缩到 1 时两台空闲主机清理后 |
| `rc-after-delete.txt` | `rc/hostcheck-after-delete.txt` | S-5 的计数运行（Rocky 9），删除集群后四台 |
| `rc-idle.txt` | `rc/hostcheck-idle.txt` | 同上，缩到 1 时两台空闲主机清理后 |

只做了两处改写，其余逐字保留（行尾空格也保留，见 `.editorconfig`）：

- 每台主机只留标题行与“清理”“Cilium”两节（残留扫描移植的就是这两节，lifecycle §17）；“S2 探针”“引导”
  “SSH”三节去掉。
- 实验室虚拟机的主机名按出现顺序换成 `host-1`、`host-2`……；两节里没有 IP 地址（VIP 一行只是个数）。

这些记录里唯一的残留是 CRI 里已停止的 Pod 沙箱（`dc` 一台、`rc` 两台）：清理第 4 版只在 kubeadm reset
之前删一遍 Pod，kubelet 停下之前又重建了静态 Pod 的沙箱。`Run` 在 kubelet 停下之后再删一遍；残留扫描对
这几台判出 `cri-sandbox`（`residue_test.go`）。
