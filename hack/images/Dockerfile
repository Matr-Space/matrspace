# Copyright 2026 The MatrSpace Authors.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# 各二进制共用的开发镜像（make images 调用，总体设计 10.2 的 make dev）。
#
# 容器里不编译：Go 在宿主机上交叉编译（make build-linux，带 -trimpath），容器里不跑 go mod download，
# 所以不必把 GOPRIVATE 等变量带进 docker build（hack/README.md）。构建上下文是 make images 准备的
# bin/images/<二进制>/，只含 rootfs/：
#
#   rootfs/usr/local/bin/<二进制>            交叉编译好的二进制
#   rootfs/usr/local/bin/entrypoint         指向它的相对符号链接（distroless 没有 shell，ENTRYPOINT 不能展开 ARG）
#   rootfs/usr/share/matrspace/console/     只有 matr-apiserver：console/apps/shell/dist（网关 --console-assets-dir 的默认值）
#
# 基础镜像按 digest 钉死（总体设计 4.10：制品按 digest 校验）：distroless static 的 nonroot 变体，
# uid/gid 65532，与 charts/ 的 securityContext 一致。digest 是 2026-11-15 查到的多架构索引；
# 升级时改这里，并在 hack/README.md 记下日期。访问不了 gcr.io 时用 make images BASE_IMAGE_MIRROR=<前缀>，
# Makefile 从这一行读出引用、只换仓库地址后以 --build-arg 传入，所以这一行保持 gcr.io/...@sha256:... 的形式。
#
# TODO(总体设计 10.2、4.10)：发布用的多架构镜像、SBOM 与签名另走发布流水线，沿用同一组构建参数
# （-trimpath、SOURCE_DATE_EPOCH）。
ARG BASE_IMAGE=gcr.io/distroless/static-debian13:nonroot@sha256:aafe993665bf6200db38a02c11a9351e782a84b6a45e7f33b6695638c88e3931
FROM ${BASE_IMAGE}

COPY rootfs/ /

USER 65532:65532
ENTRYPOINT ["/usr/local/bin/entrypoint"]
