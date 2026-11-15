#!/usr/bin/env bash
# 验证 4 原型的运行脚本。在这台机器（macOS 或 Linux）上跑，只要 Go 与 envtest 资产。
#
#   ./run.sh suite          两个库的正确性场景（各约 40 秒）
#   ./run.sh load [时长]     两个库的负载场景，默认 10m（RFC 0001 §8.2 第 4 条）
#   ./run.sh load-fsync [时长]  只跑 authelia 的负载场景，etcd 不带 --unsafe-no-fsync（envtest 默认带），结果在 load-fsync.*
#
# envtest 资产：KUBEBUILDER_ASSETS，默认取仓库根目录的 bin/k8s/1.37.0-<os>-<arch>（make envtest）。
# authelia.com/provider/oauth2 v0.4.3 要求 go >= 1.27.0，它的模块用 GOTOOLCHAIN=auto 切到 go.mod 里的 toolchain；
# zitadel 与共用代码用本机的 Go 1.26（GOTOOLCHAIN=local）。结果写到 results/<库>/。
set -euo pipefail
cd "$(dirname "$0")"
root=$(git rev-parse --show-toplevel)
os=$(go env GOOS); arch=$(go env GOARCH)
export KUBEBUILDER_ASSETS=${KUBEBUILDER_ASSETS:-$root/bin/k8s/1.37.0-$os-$arch}
export GOPROXY=${GOPROXY:-https://goproxy.cn,direct} GOFLAGS=-mod=mod GOWORK=off
export GOPRIVATE=matrspace.com GONOSUMDB=matrspace.com GONOPROXY=matrspace.com

mode=${1:-suite}
case "$mode" in
suite)
  GOTOOLCHAIN=local go test ./zitadelas -run 'TestKidSelection|TestSuite' -count=1 -v -timeout 30m | tee results-zitadel-suite.txt
  (cd authelia && GOTOOLCHAIN=auto go test ./autheliaas -run 'TestKidSelection|TestGlobalSecret|TestSuite' -count=1 -v -timeout 30m) | tee results-authelia-suite.txt
  ;;
load)
  export SPIKE_LOAD_DURATION=${2:-10m}
  GOTOOLCHAIN=local go test ./zitadelas -run 'TestLoad' -count=1 -v -timeout 60m | tee results-zitadel-load.txt
  (cd authelia && GOTOOLCHAIN=auto go test ./autheliaas -run 'TestLoad' -count=1 -v -timeout 60m) | tee results-authelia-load.txt
  ;;
load-fsync)
  export SPIKE_LOAD_DURATION=${2:-10m} SPIKE_ETCD_FSYNC=1
  (cd authelia && GOTOOLCHAIN=auto go test ./autheliaas -run 'TestLoad' -count=1 -v -timeout 60m) | tee results-authelia-load-fsync.txt
  ;;
*)
  echo "usage: $0 suite|load|load-fsync [duration]" >&2; exit 2 ;;
esac
