# 离线包里的许可

MatrSpace @@MATRSPACE_VERSION@@ 的离线包除 MatrSpace 自有代码外，还再分发了下列上游组件。每个组件保留它原来的许可；这个目录收录各组件的许可与 NOTICE 原文，以及编进 MatrSpace 二进制与控制台的第三方依赖的声明。

## MatrSpace 自有代码

| 内容 | 许可 | 文件 |
|---|---|---|
| `bin/matrctl`、`images/matrspace.tar` 里的 matr-apiserver、matr-controller-manager、matr-agent，chart、CRD、脚本与文档 | Apache-2.0 | 包根目录的 `LICENSE` |
| MatrSpace 镜像的基础镜像 `gcr.io/distroless/static-debian13` 里的 Debian 软件包（base-files、netbase、ca-certificates、tzdata 等） | 各自的许可（含 GPL、MPL-2.0） | 清单与源码见 `SOURCES.md`；镜像内 `/usr/share/doc/<软件包>/copyright` |
| 上述二进制编入的 Go 模块（@@GO_MODULES@@ 个）与 Go 工具链 go@@GO_VERSION@@ 的标准库 | Apache-2.0、BSD-3-Clause、MIT、ISC 等，逐个模块见文件 | `go-dependencies.txt` |
| matr-apiserver 镜像里的控制台用到的 npm 包（@@NPM_PACKAGES@@ 个，含设计系统用到的 Radix UI 等） | MIT、ISC、0BSD、Unlicense 等，逐个包见文件 | `console-dependencies.txt` |

镜像内也带同样的两份声明（`/usr/share/matrspace/licenses/`）；控制台的声明另在 matr-apiserver 镜像的 `/usr/share/matrspace/console/THIRD_PARTY_LICENSES.txt`，网关在 `/console/THIRD_PARTY_LICENSES.txt` 提供它。

## 上游组件

| 组件与版本 | 在包里的位置 | 许可 | 许可与 NOTICE |
|---|---|---|---|
| Kubernetes @@KUBERNETES_VERSION@@（kubeadm、kubelet、kubectl 与控制面镜像） | `k8s/`、`images/kubernetes.tar` | Apache-2.0 | `kubernetes-LICENSE` |
| etcd @@ETCD_IMAGE_TAG@@、CoreDNS @@COREDNS_IMAGE_TAG@@、pause（Kubernetes 的镜像） | `images/kubernetes.tar` | Apache-2.0 | `etcd-LICENSE`、`coredns-LICENSE`、`kubernetes-LICENSE` |
| containerd @@CONTAINERD_VERSION@@ | `k8s/containerd.tar.gz` | Apache-2.0 | `containerd-LICENSE`、`containerd-NOTICE` |
| runc @@RUNC_VERSION@@ | `k8s/runc` | Apache-2.0；静态链接 libseccomp @@LIBSECCOMP_VERSION@@（LGPL-2.1）与 GNU C 库（LGPL-2.1 或更新版本） | `runc-LICENSE`、`runc-NOTICE`、`libseccomp-LICENSE`；源码见 `../sources/runc/` |
| CNI 插件 @@CNI_PLUGINS_VERSION@@ | `k8s/cni-plugins.tgz` | Apache-2.0 | `cni-plugins-LICENSE`（压缩包里也有） |
| crictl（cri-tools）@@CRICTL_VERSION@@ | `k8s/crictl.tar.gz` | Apache-2.0 | `cri-tools-LICENSE` |
| Helm @@HELM_VERSION@@ | `bin/helm` | Apache-2.0 | `helm-LICENSE` |
| Cilium @@CILIUM_VERSION@@（chart 与镜像） | `charts/cilium.tgz`、`images/cilium.tar` | Apache-2.0；BPF 程序为 GPL-2.0-only 或 BSD-2-Clause 双许可；镜像以 Ubuntu 为基础，含各自许可（含 GPL）的系统软件包，另含不在 dpkg 记录里的 bpftool（GPL-2.0-only 或 BSD-2-Clause）与 clang、llc（LLVM，Apache-2.0 WITH LLVM-exception） | `cilium-LICENSE`、`cilium-bpf-COPYING`；软件包清单与源码获取见 `SOURCES.md` |
| Envoy @@ENVOY_VERSION@@（cilium-envoy 镜像） | `images/cilium.tar` | Apache-2.0 | `envoy-LICENSE`、`envoy-NOTICE` |

MatrSpace、Kubernetes、etcd、CoreDNS 的镜像以 distroless（Debian）为基础，Cilium 的镜像以 Ubuntu 为基础；镜像里的系统软件包与它们的源码包列在 `SOURCES.md`，每个软件包的版权文件在镜像内的 `/usr/share/doc/<软件包>/copyright`。

上游的 Go 二进制（kubeadm、kubelet、kubectl、containerd、runc、crictl、CNI 插件、Helm）各自编入的第三方 Go 依赖，这个目录只收了各项目顶层的许可；依赖逐项的许可见各上游在所钉版本的仓库（例如 Kubernetes 的 `LICENSES/vendor/`）。这是本版的已知不足，随签名与 SBOM 一起补齐（决定记录 2026-12-10 的跟进项）。

## 源码

- **runc 与 libseccomp**：runc @@RUNC_VERSION@@ 的发布二进制静态链接了 libseccomp @@LIBSECCOMP_VERSION@@ 与 GNU C 库。按 LGPL-2.1，离线包在 `sources/runc/` 附带上游随该版本发布的 runc 源码包与 libseccomp 源码包（各带上游签名 `.asc`），说明见 `sources/runc/STATIC-LINKING.md`。
- **以 GPL 或 LGPL 授权、随镜像分发的其他组件**：见 `SOURCES.md` 的书面承诺与源码位置。
