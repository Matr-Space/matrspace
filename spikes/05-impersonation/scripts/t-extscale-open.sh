#!/usr/bin/env bash
# 组不限名时的回调规模（v05-scale；与 RFC 0001 §16 的组限名结论对应），随后补测 impersonation 过滤器的直方图 P99。
# 运行时用过的就是这份脚本（当时放在服务器的 run/ext-open.sh）。
source "$(dirname "$0")/env.sh"
K="$KUBE/v05-scale.kubeconfig"
"$BIN" extscale -kubeconfig "$K" -setup -open-groups -extensions 20 -list 1000
server=$(kubectl --kubeconfig "$K" config view --raw -o jsonpath="{.clusters[0].cluster.server}")
ca=$(kubectl --kubeconfig "$K" config view --raw -o jsonpath="{.clusters[0].cluster.certificate-authority-data}")
tok=$(kubectl --kubeconfig "$K" -n matr-scale create token ext-agent --duration=6h)
printf "apiVersion: v1\nkind: Config\nclusters: [{name: c, cluster: {server: \"%s\", certificate-authority-data: \"%s\"}}]\nusers: [{name: u, user: {token: \"%s\"}}]\ncontexts: [{name: c, context: {cluster: c, user: u}}]\ncurrent-context: c\n" "$server" "$ca" "$tok" > "$KUBE/agent-ext-scale.kubeconfig"
AGENT_KC="$KUBE/agent-ext-scale.kubeconfig" TAG=-open ROUNDS=5 bash "$SRC/scripts/t-extscale-lat.sh"
"$BIN" latency -kubeconfig "$K" -lists 5000 -groups 16,64,100,256 -scenarios cold -samples 600 -rounds 6 -out "$OUT/latency-hist.json"
echo 全部完成
