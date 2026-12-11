# runc 的静态链接说明

离线包里的 `k8s/runc` 是 runc @@RUNC_VERSION@@ 上游发布的 `runc.amd64`，原样再分发。按上游发布页的 “Static Linking Notices”，这个二进制静态链接了以 GNU LGPL-2.1 授权的 libseccomp @@LIBSECCOMP_VERSION@@；它也静态链接了 GNU C 库（LGPL-2.1 或更新版本）。

为满足这些许可，这个目录附带上游随同一版本发布的源码包：

| 文件 | 内容 |
|---|---|
| `runc-@@RUNC_VERSION@@.tar.xz`、`.asc` | runc 的源码与上游签名（与 `runc.amd64` 同一次发布） |
| `libseccomp-@@LIBSECCOMP_VERSION@@.tar.gz`、`.asc` | libseccomp 的源码与上游签名 |

libseccomp 的许可原文在 `../../licenses/libseccomp-LICENSE`。GNU C 库的源码见 `../../licenses/SOURCES.md`（书面承诺与 Debian 源码包位置）。

用这些源码可以按 runc 仓库的 `script/release_build.sh` 重新构建并链接 runc。
