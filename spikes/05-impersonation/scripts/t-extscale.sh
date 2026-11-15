#!/usr/bin/env bash
# RFC 0003 §8.7 判定标准第 2 条：每个扩展一对回调身份的规模（v05-scale）。
#   基线：agent 只有共用的 console、mcp 两个身份，50 QPS 全部是直接请求。
#   候选 A：20 个扩展各一对回调身份（共 42 个身份），50 QPS，回调与直接各半。
#   用户 64 个组（组清单 1,000 项）；测量点：从 agent 收到请求到成员 apiserver 返回（agent 自己记录）。
#   令牌维护：候选 A 的 agent 持续运行 DUR_TOKENS（默认 20 分钟），按 TokenRequest 计数折算每小时次数。
#   [EXT_CLUSTER=v05-m1] t-extscale.sh <时长，默认 5m>
source "$(dirname "$0")/env.sh"
source "$RUN/cluster-ids.env"
DUR="${1:-5m}"
DUR_TOKENS="${DUR_TOKENS:-20}"
K="$KUBE/${EXT_CLUSTER:-v05-scale}.kubeconfig"   # 集群可用 EXT_CLUSTER 指定
"$BIN" extscale -kubeconfig "$K" -setup -extensions 20 -list 1000
# agent 的 kubeconfig：ext-agent 只能为这 42 个身份取令牌。
server=$(kubectl --kubeconfig "$K" config view --raw -o jsonpath='{.clusters[0].cluster.server}')
ca=$(kubectl --kubeconfig "$K" config view --raw -o jsonpath='{.clusters[0].cluster.certificate-authority-data}')
tok=$(kubectl --kubeconfig "$K" -n matr-scale create token ext-agent --duration=6h)
cat > "$KUBE/agent-ext.kubeconfig" <<EOK
apiVersion: v1
kind: Config
clusters: [{name: c, cluster: {server: "$server", certificate-authority-data: "$ca"}}]
users: [{name: u, user: {token: "$tok"}}]
contexts: [{name: c, context: {cluster: c, user: u}}]
current-context: c
EOK
ids() { # <扩展数>
  local s="console=imp-console,mcp=imp-mcp" e
  for ((e=0; e<$1; e++)); do s="$s,$(printf 'ext:ext%02d:console=imp-ext%02d-console,ext:ext%02d:mcp=imp-ext%02d-mcp' $e $e $e $e)"; done
  echo "$s"
}
stats() { curl -s --noproxy "*" --cacert "$RUN/pki/ca.crt" --cert "$RUN/pki/tunnel-client.crt" --key "$RUN/pki/tunnel-client.key" \
  --resolve "$ID_M1.agent.matr.invalid:20514:127.0.0.1" "https://$ID_M1.agent.matr.invalid:20514/debug/stats"; }
run_agent() { # <身份串>
  if [ -f "$RUN/agent-ext.pid" ]; then kill "$(cat "$RUN/agent-ext.pid")" 2>/dev/null || true; fi; sleep 1
  nohup "$BIN" agent -cluster-id "$ID_M1" -pki "$RUN/pki" -inner-listen 127.0.0.1:20514 -kubeconfig "$KUBE/agent-ext.kubeconfig" \
    -namespace matr-scale -identities "$1" -mode constrained -path member > "$RUN/agent-ext.log" 2>&1 &
  echo $! > "$RUN/agent-ext.pid"; sleep 5
}
echo "== 基线（2 个身份）"
run_agent "$(ids 0)"
stats > "$OUT/extscale-baseline-idle.json"
"$BIN" extscale -pki "$RUN/pki" -cluster-id "$ID_M1" -agent 127.0.0.1:20514 -qps 50 -duration "$DUR" -groups 64 -list 1000 -extensions 20 -callback-share 0 -out "$OUT/extscale-baseline.json" | tail -n 3
echo "== 候选 A（42 个身份）"
run_agent "$(ids 20)"
start=$(date +%s)
stats > "$OUT/extscale-a-t0.json"
"$BIN" extscale -pki "$RUN/pki" -cluster-id "$ID_M1" -agent 127.0.0.1:20514 -qps 50 -duration "$DUR" -groups 64 -list 1000 -extensions 20 -callback-share 0.5 -out "$OUT/extscale-a.json" | tail -n 3
# 令牌维护：负载结束后 agent 继续运行，到 DUR_TOKENS 分钟时取 TokenRequest 计数。
while [ $(( $(date +%s) - start )) -lt $((DUR_TOKENS*60)) ]; do sleep 30; done
stats > "$OUT/extscale-a-t${DUR_TOKENS}m.json"
kill "$(cat "$RUN/agent-ext.pid")" 2>/dev/null
echo "完成"
