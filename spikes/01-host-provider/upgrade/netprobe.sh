#!/usr/bin/env bash
# RFC 0004 §10 复核标准第 3 条的探测：升级期间，在没有被排空的节点之间每秒探测一次 Pod 到 Pod 与 Pod 到 Service
# 的连通，另加 NetworkPolicy 的允许与拒绝各一组。在验证服务器上运行。
# 布置（命名空间 v01-net）：
#  - 每个节点一个 echo（Deployment，钉在该节点），各配一个无头 Service pod-<节点>（解析出 Pod IP，用于 Pod 到 Pod）
#    与一个 ClusterIP Service svc-<节点>（Pod 到 Service，后端只有这一个 Pod）；
#  - NetworkPolicy 只允许带 role=allow 的 Pod 访问 echo 的 8080；
#  - 两个 DaemonSet probe-allow、probe-deny：每个节点上每秒并发访问其他每个节点的 echo（Pod IP 与 ClusterIP 各一次，
#    超时 1 s），结果追加到主机的 /var/tmp/v01-net/（重入的清理不删这个目录，节点被删除后记录也留得下）。
#    Pod IP 由后台每 2 s 解析一次无头 Service 得到，解析失败时沿用上一次的值，探测本身不依赖 DNS 是否可用。
# 用法：netprobe.sh <运行标记> install|podwatch start|podwatch stop|collect
#   podwatch  后台每 3 s 记录 echo Pod 的节点、IP、Ready 与 Ready 的变化时间（net-pods.log，分析时用来定窗口）
#   collect   从各主机取回记录到 $LOGD/net/<地址>/
set -o errexit -o nounset -o pipefail
. "$(dirname "$0")/../run/lib.sh"

R="$1"
CMD="$2"
shift 2
NS="v01-${R}"
C="wl-${R}"
. "${SPIKE}/upgrade/hosts.${R}"
LOGD="${V01}/logs/p2-${R}"
mkdir -p "${LOGD}"
WK="${V01}/kubeconfig-${C}"
k() { KUBECONFIG="${WK}" kubectl "$@"; }
all_ips() { echo "${cp},${md}" | tr ',' '\n' | cut -d= -f2; }
all_names() { echo "${cp},${md}" | tr ',' '\n' | cut -d= -f1; }

probe_script() {
  cat <<'EOF'
f=/out/${ROLE}-${NODE}.log
( while true; do
    for n in ${NODES}; do
      [ "${n}" = "${NODE}" ] && continue
      ip=$(nslookup "pod-${n}.v01-net.svc.cluster.local" 2>/dev/null | awk '/^Address/{a=$NF} END{print a}')
      case "${ip}" in *:53 | "") ;; *) echo "${ip}" >"/tmp/ip-${n}" ;; esac
    done
    sleep 2
  done ) &
while true; do
  t=$(date +%s)
  pids=""
  for kv in ${SVCS}; do
    n=${kv%%=*}
    s=${kv#*=}
    [ "${n}" = "${NODE}" ] && continue
    p=$(cat "/tmp/ip-${n}" 2>/dev/null || echo 127.0.0.1)
    ( if wget -q -T 1 -O /dev/null "http://${p}:8080/" 2>/dev/null; then r=OK; else r=FAIL; fi; echo "${t} ${NODE} ${n} pod ${p} ${r}" >>"${f}" ) &
    pids="${pids} $!"
    ( if wget -q -T 1 -O /dev/null "http://${s}:8080/" 2>/dev/null; then r=OK; else r=FAIL; fi; echo "${t} ${NODE} ${n} svc ${s} ${r}" >>"${f}" ) &
    pids="${pids} $!"
  done
  sleep 1
  wait ${pids}
done
EOF
}

case "${CMD}" in
  install)
    k create namespace v01-net --dry-run=client -o yaml | k apply -f - >/dev/null
    for n in $(all_names); do
      cat <<EOF | k apply -f - >/dev/null
apiVersion: apps/v1
kind: Deployment
metadata: {name: echo-${n}, namespace: v01-net}
spec:
  replicas: 1
  selector:
    matchLabels: {app: echo, node: ${n}}
  template:
    metadata:
      labels: {app: echo, node: ${n}}
    spec:
      terminationGracePeriodSeconds: 1
      nodeSelector: {kubernetes.io/hostname: ${n}}
      tolerations:
      - {key: node-role.kubernetes.io/control-plane, operator: Exists, effect: NoSchedule}
      containers:
      - name: c
        image: docker.io/library/busybox:1.37.0
        imagePullPolicy: Never
        command: ["sh", "-c", "mkdir -p /w && hostname > /w/index.html && exec httpd -f -p 8080 -h /w"]
        readinessProbe:
          httpGet: {path: /, port: 8080}
          periodSeconds: 2
---
apiVersion: v1
kind: Service
metadata: {name: pod-${n}, namespace: v01-net}
spec:
  clusterIP: None
  selector: {app: echo, node: ${n}}
  ports: [{port: 8080, targetPort: 8080}]
---
apiVersion: v1
kind: Service
metadata: {name: svc-${n}, namespace: v01-net}
spec:
  selector: {app: echo, node: ${n}}
  ports: [{port: 8080, targetPort: 8080}]
EOF
    done
    cat <<'EOF' | k apply -f - >/dev/null
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: echo-allow-only, namespace: v01-net}
spec:
  podSelector:
    matchLabels: {app: echo}
  policyTypes: [Ingress]
  ingress:
  - from:
    - podSelector:
        matchLabels: {role: allow}
    ports:
    - {port: 8080, protocol: TCP}
EOF
    nodes="$(all_names | tr '\n' ' ')"
    svcs=""
    for n in $(all_names); do svcs="${svcs} ${n}=$(k -n v01-net get svc "svc-${n}" -o jsonpath='{.spec.clusterIP}')"; done
    script="$(probe_script | sed 's/^/          /')"
    for role in allow deny; do
      cat <<EOF | k apply -f - >/dev/null
apiVersion: apps/v1
kind: DaemonSet
metadata: {name: probe-${role}, namespace: v01-net}
spec:
  selector:
    matchLabels: {app: probe, role: ${role}}
  template:
    metadata:
      labels: {app: probe, role: ${role}}
    spec:
      terminationGracePeriodSeconds: 1
      tolerations:
      - {operator: Exists}
      containers:
      - name: c
        image: docker.io/library/busybox:1.37.0
        imagePullPolicy: Never
        env:
        - name: NODE
          valueFrom: {fieldRef: {fieldPath: spec.nodeName}}
        - {name: ROLE, value: "${role}"}
        - {name: NODES, value: "${nodes}"}
        - {name: SVCS, value: "${svcs# }"}
        command: ["sh", "-c"]
        args:
        - |
${script}
        volumeMounts:
        - {name: out, mountPath: /out}
      volumes:
      - name: out
        hostPath: {path: /var/tmp/v01-net, type: DirectoryOrCreate}
EOF
    done
    for n in $(all_names); do k -n v01-net rollout status "deploy/echo-${n}" --timeout=300s; done
    k -n v01-net rollout status ds/probe-allow --timeout=300s
    k -n v01-net rollout status ds/probe-deny --timeout=300s
    k -n v01-net get pods -o wide
    k -n v01-net get svc
    ;;
  podwatch)
    if [ "$1" = start ]; then
      nohup bash -c "
        while true; do
          t=\$(date -u +%FT%TZ)
          KUBECONFIG=${WK} kubectl -n v01-net get pods -l app=echo --request-timeout=3s -o jsonpath='{range .items[*]}{.metadata.name}{\" \"}{.spec.nodeName}{\" \"}{.status.podIP}{\" \"}{.status.conditions[?(@.type==\"Ready\")].status}{\" \"}{.status.conditions[?(@.type==\"Ready\")].lastTransitionTime}{\"\n\"}{end}' 2>/dev/null | sed \"s/^/\${t} /\"
          sleep 3
        done" >>"${LOGD}/net-pods.log" 2>&1 </dev/null &
      echo $! >"${LOGD}/podwatch.pid"
      log "podwatch pid $(cat "${LOGD}/podwatch.pid")"
    else
      kill "$(cat "${LOGD}/podwatch.pid")" 2>/dev/null || true
    fi
    ;;
  collect)
    for ip in $(all_ips); do
      mkdir -p "${LOGD}/net/${ip}"
      vmssh "${ip}" 'sudo tar -C /var/tmp -cf - v01-net' | tar -xf - -C "${LOGD}/net/${ip}"
      log "取回 ${ip}：$(cat "${LOGD}/net/${ip}"/v01-net/*.log | wc -l) 行"
    done
    ;;
  *) echo "不认识的子命令 ${CMD}" >&2; exit 2 ;;
esac
