# 源码获取说明

## 书面承诺

本离线包（MatrSpace @@MATRSPACE_VERSION@@，@@DATE@@ 发布）随镜像与二进制再分发了一些以 GNU GPL 或 LGPL 授权的组件，列在下面。对这些组件，MatrSpace 项目的维护者自本版本发布之日起三年内，应任何第三方的请求，提供对应源码的完整机器可读副本，只收取不高于实际提供成本的费用。请在 <https://github.com/Matr-Space/matrspace/issues> 提出请求，注明离线包的版本与需要的组件。

在此之前，也可以直接从下面列出的上游位置取得同样的源码。

## 源码位置

| 组件 | 源码 |
|---|---|
| runc @@RUNC_VERSION@@ 及其静态链接的 libseccomp @@LIBSECCOMP_VERSION@@ | 随包附带：`sources/runc/`；上游 <https://github.com/opencontainers/runc/releases/tag/@@RUNC_VERSION@@> |
| runc 静态链接的 GNU C 库 | runc 的发布二进制在 Debian 13（trixie）的构建镜像里编译；源码包见 <https://sources.debian.org/src/glibc/> 的 trixie 版本 |
| Cilium @@CILIUM_VERSION@@（含 GPL-2.0-only 或 BSD-2-Clause 双许可的 BPF 程序） | <https://github.com/cilium/cilium/tree/v@@CILIUM_VERSION@@> |
| cilium-envoy（Envoy @@ENVOY_VERSION@@ 与 Cilium 的代理扩展） | <https://github.com/cilium/proxy/tree/dee711ff0e84b106edd0abcdd71961af1b870359>（镜像标签所指的提交）；Envoy 见 <https://github.com/envoyproxy/envoy/tree/v@@ENVOY_VERSION@@> |
| Cilium 镜像里不在 dpkg 记录中的 `/usr/local/bin/bpftool`（GPL-2.0-only 或 BSD-2-Clause）、`clang` 与 `llc`（LLVM，Apache-2.0 WITH LLVM-exception） | 由 <https://github.com/cilium/image-tools> 构建；bpftool 源码见 <https://github.com/libbpf/bpftool>，LLVM 源码见 <https://github.com/llvm/llvm-project>；同在上面的书面承诺之内 |
| Cilium 镜像里的 Ubuntu 软件包 | 按下表的源码包名与版本，从 <https://launchpad.net/ubuntu/+source/> 或 Ubuntu 软件源的 `deb-src` 取得 |
| MatrSpace、Kubernetes、etcd、CoreDNS 镜像里的 distroless（Debian）软件包 | 按下表的源码包名与版本，从 <https://sources.debian.org/> 或 <https://snapshot.debian.org/> 取得 |

## 镜像里的系统软件包

下表由 `hack/release/notices.py` 从离线包里的镜像（`images/matrspace.tar`、`images/kubernetes.tar`、`images/cilium.tar`）的 dpkg 记录生成。

