#!/usr/bin/env bash
# 拉起验证 5 的 kind 集群（默认四个）：v05-hub、v05-m1（受限 impersonation 开）、v05-m2（特性门控关）、v05-scale（规模与差分测试）。
source "$(dirname "$0")/env.sh"
for c in ${CLUSTERS:-v05-hub v05-m1 v05-m2 v05-scale}; do
  mkdir -p "$V05_DIR/audit/$c"
  sed "s|@V05_DIR@|$V05_DIR|g" "$SRC/kind/$c.yaml.in" > "$RUN/kind-$c.yaml"
  if kind get clusters 2>/dev/null | grep -qx "$c"; then echo "已存在：$c"; continue; fi
  kind create cluster --name "$c" --config "$RUN/kind-$c.yaml" --kubeconfig "$KUBE/$c.kubeconfig" --wait 180s
done
