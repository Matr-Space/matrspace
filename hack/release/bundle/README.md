# MatrSpace 离线包（linux/amd64）

这是 MatrSpace 的离线安装包：一台全新的 x86_64 主机，解包后一条命令装出单节点的 hub，全程不联网。

> **预览版（alpha）**：API 为 `v1alpha1`，不承诺就地升级到下一版本，不建议承载生产负载。

## 一键部署

```sh
sudo ./install.sh
```

完成后终端会打印控制台地址（默认 `https://<本机地址>:30443/console/`）、管理员用户名 `admin` 与初始口令所在的文件（`/etc/matrspace/admin-password`，只有 root 可读）。浏览器提示证书不受信任时，导入 `/etc/matrspace/pki/ca.crt`。

常用参数（`./install.sh --help` 列出全部）：

| 参数 | 说明 |
|---|---|
| `--advertise-address <IP>` | 本机对外的地址，默认取默认路由所在网卡的地址 |
| `--external-url <URL>` | 控制台与 API 的入口地址，默认 `https://<地址>:30443` |
| `--extra-sans <名,...>` | 入口证书额外的主机名或 IP |
| `--node-port <端口>` | 入口的 NodePort，默认 30443 |
| `--admin-password-file <文件>` | 管理员的初始口令，不给时随机生成 |
| `--kubeconfig <文件>` | 装到已有的 Kubernetes（≥ 1.36）上，不装 Kubernetes |
| `-y`、`--yes` | 不询问 |

## 主机要求

- x86_64；Ubuntu 24.04、Rocky Linux 9、AlmaLinux 9（本版没有实测）或 Debian 13
- 内核 ≥ 5.10，cgroup v2
- ≥ 2 核 CPU、≥ 4 GiB 内存（建议 8 GiB）、`/var/lib` 至少 15 GiB 可用（建议 40 GiB 磁盘）
- root；主机上没有已装的 Kubernetes、Docker 或 containerd；有 `curl`（Debian 的最小安装可能要先装）

预检不通过时脚本会列出原因并退出，不改动主机。预检通过后，全新主机模式会改动主机：关闭 swap（注释 `/etc/fstab` 的 swap 行，原文件备份为 `/etc/fstab.matrspace.bak`）、SELinux 改为 permissive、停用 firewalld、在 `/etc/hosts` 写入节点名。卸载不恢复 swap、SELinux 与 firewalld 的改动，并删除 `/root/.kube/config`；`/etc/matrspace`（根 CA 与管理员口令）默认保留，`--purge` 才删。

## 已有集群

```sh
./install.sh images push --registry harbor.example.com/matrspace   # 用 docker、podman 或 nerdctl 推送镜像
./install.sh --kubeconfig ~/.kube/config --registry harbor.example.com/matrspace
```

已有集群模式要求 Kubernetes ≥ 1.36、本机有 `curl`，并在可写的目录里运行；管理员口令写在当前目录的 `matrspace-admin-password`，根 CA 在当前目录的 `matrspace-pki/`；不自动跑端到端自检，可以手动运行 `tools/smoke-hub.sh`。

## 卸载

```sh
sudo ./uninstall.sh            # 全新主机模式：连同 Kubernetes 一起拆除，数据不能恢复
./uninstall.sh --kubeconfig ~/.kube/config   # 已有集群模式：只删 MatrSpace，CRD 默认保留
```

## 包里有什么

| 路径 | 内容 |
|---|---|
| `install.sh`、`uninstall.sh` | 一键部署与卸载 |
| `bin/` | `matrctl`（用户与证书管理）、`helm` |
| `k8s/` | kubeadm、kubelet、kubectl、containerd、runc、CNI 插件、crictl |
| `images/` | Kubernetes 控制面、Cilium 与 MatrSpace 的镜像（`images.txt` 是清单） |
| `charts/` | MatrSpace 内核与 agent 的 chart、Cilium 的 chart |
| `manifests/` | MatrSpace 的 CRD、Cilium 的取值 |
| `tools/smoke-hub.sh` | 端到端自检（安装时自动跑一遍，之后也可以手动再跑） |
| `docs/` | 项目官网与文档（离线可读，打开 `docs/index.html`） |
| `licenses/`、`sources/` | 第三方许可、NOTICE、依赖声明、源码获取说明；runc 与 libseccomp 的源码 |
| `versions.env` | 各组件的版本 |
| `SHA256SUMS` | 包内每个文件的校验和，安装时自动核对 |

许可：MatrSpace 自有代码以 Apache License 2.0 发布（`LICENSE`）。包内的上游组件各自保留原许可，大多为 Apache-2.0，但不全是：runc 静态链接了 LGPL-2.1 的 libseccomp 与 GNU C 库，runc 与 libseccomp 的源码随包附带在 `sources/runc/`，GNU C 库的源码位置见 `licenses/SOURCES.md`；Cilium 的 BPF 程序为 GPL-2.0-only 或 BSD-2-Clause 双许可，Cilium 的镜像以 Ubuntu 为基础，含各自许可（含 GPL）的系统软件包。逐个组件的许可、NOTICE 原文、编进 MatrSpace 二进制与控制台的第三方依赖声明，以及 GPL 组件的源码获取说明，见 `licenses/README.md` 与 `licenses/SOURCES.md`。
