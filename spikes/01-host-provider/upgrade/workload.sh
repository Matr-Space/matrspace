#!/usr/bin/env bash
# 第二段在工作负载集群里放的东西：默认本地卷驱动 local-path-provisioner、挂本地卷的单副本 StatefulSet
# （RFC 0004 §16 的测试定义）、一个负向用例用的独立 PVC，以及 Service 连通性探测。在验证服务器上运行。
# 用法：workload.sh <运行标记> <子命令>
#   install     装 local-path（v0.0.37 清单，未改动）与测试负载，等 Ready，写入数据并记录校验和
#   record      记录 Pod 的 UID、所在节点、重启次数，PV 与 PVC，主机上的数据目录（追加到 workload.log）
#   check       核对数据校验和、PV/PVC 数量、主机上的数据目录
#   probe-log   取出探测 Pod 的日志，统计失败次数与最长连续失败
#   del-scratch 删除负向用例的 Pod 与 PVC（在重入窗口内执行）
set -o errexit -o nounset -o pipefail
. "$(dirname "$0")/../run/lib.sh"

R="$1"
CMD="$2"
NS="v01-${R}"
C="wl-${R}"
. "${SPIKE}/upgrade/hosts.${R}"
LOGD="${V01}/logs/p2-${R}"
mkdir -p "${LOGD}"
exec > >(tee -a "${LOGD}/workload.log") 2>&1
log "==== workload ${R} ${CMD}"
WK="${V01}/kubeconfig-${C}"
k() { KUBECONFIG="${WK}" kubectl "$@"; }
md_ip() { echo "${md}" | cut -d, -f1 | cut -d= -f2; }

case "${CMD}" in
  install)
    k apply -f "${V01}/manifests/local-path-storage.yaml"
    cat <<'EOF' | k apply -f -
apiVersion: v1
kind: Namespace
metadata:
  name: v01-app
---
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: data
  namespace: v01-app
spec:
  serviceName: data
  replicas: 1
  selector:
    matchLabels: {app: data}
  template:
    metadata:
      labels: {app: data}
    spec:
      terminationGracePeriodSeconds: 5
      containers:
      - name: c
        image: docker.io/library/busybox:1.37.0
        imagePullPolicy: Never
        command: ["sh", "-c"]
        args:
        - |
          if [ ! -f /data/blob ]; then
            dd if=/dev/urandom of=/data/blob bs=1M count=20 2>/dev/null
            sha256sum /data/blob > /data/blob.sha256
            echo "written $(date -u +%FT%TZ) on $NODE" > /data/origin
          fi
          echo "start $(date -u +%FT%TZ) on $NODE" >> /data/starts
          exec sleep 2147483647
        env:
        - name: NODE
          valueFrom: {fieldRef: {fieldPath: spec.nodeName}}
        volumeMounts:
        - {name: d, mountPath: /data}
  volumeClaimTemplates:
  - metadata: {name: d}
    spec:
      accessModes: ["ReadWriteOnce"]
      storageClassName: local-path
      resources: {requests: {storage: 1Gi}}
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: scratch
  namespace: v01-app
spec:
  accessModes: ["ReadWriteOnce"]
  storageClassName: local-path
  resources: {requests: {storage: 1Gi}}
---
apiVersion: v1
kind: Pod
metadata:
  name: scratch
  namespace: v01-app
spec:
  terminationGracePeriodSeconds: 5
  containers:
  - name: c
    image: docker.io/library/busybox:1.37.0
    imagePullPolicy: Never
    command: ["sh", "-c", "echo scratch > /s/marker; exec sleep 2147483647"]
    volumeMounts:
    - {name: s, mountPath: /s}
  volumes:
  - name: s
    persistentVolumeClaim: {claimName: scratch}
---
apiVersion: apps/v1
kind: DaemonSet
metadata:
  name: echo
  namespace: v01-app
spec:
  selector:
    matchLabels: {app: echo}
  template:
    metadata:
      labels: {app: echo}
    spec:
      terminationGracePeriodSeconds: 2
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
metadata:
  name: echo
  namespace: v01-app
spec:
  selector: {app: echo}
  ports:
  - {port: 8080, targetPort: 8080}
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: client
  namespace: v01-app
spec:
  replicas: 1
  selector:
    matchLabels: {app: client}
  template:
    metadata:
      labels: {app: client}
    spec:
      terminationGracePeriodSeconds: 2
      containers:
      - name: c
        image: docker.io/library/busybox:1.37.0
        imagePullPolicy: Never
        command: ["sh", "-c"]
        args:
        - |
          # 每秒经 ClusterIP 访问一次 echo（后端分布在所有节点上），记录成败
          while true; do
            t=$(date -u +%FT%TZ)
            if r=$(wget -q -T 1 -O - http://echo.v01-app.svc:8080/ 2>/dev/null); then echo "$t OK $r"; else echo "$t FAIL"; fi
            sleep 1
          done
EOF
    k -n v01-app rollout status sts/data --timeout=600s
    k -n v01-app wait --for=condition=Ready pod/scratch --timeout=600s
    k -n v01-app rollout status ds/echo --timeout=600s
    k -n v01-app rollout status deploy/client --timeout=600s
    sleep 5
    k -n v01-app exec data-0 -- sh -c 'cat /data/blob.sha256 /data/origin /data/starts'
    ;;
  record)
    k -n v01-app get pods -o custom-columns=NAME:.metadata.name,UID:.metadata.uid,NODE:.spec.nodeName,RESTARTS:.status.containerStatuses[0].restartCount,PHASE:.status.phase,START:.status.startTime
    k get pv -o custom-columns=NAME:.metadata.name,CLAIM:.spec.claimRef.name,STATUS:.status.phase,NODE:.spec.nodeAffinity.required.nodeSelectorTerms[0].matchExpressions[0].values[0],PATH:.spec.local.path,HOSTPATH:.spec.hostPath.path
    k -n v01-app get pvc
    vmssh "$(md_ip)" 'sudo find /opt/local-path-provisioner -maxdepth 2 2>/dev/null | sort' || true
    ;;
  check)
    k -n v01-app get pods -o wide
    k -n v01-app exec data-0 -- sh -c 'cd /data && sha256sum -c blob.sha256 && cat origin starts'
    echo "PV 数: $(k get pv --no-headers | wc -l)；PVC 数: $(k -n v01-app get pvc --no-headers | wc -l)"
    k get pv
    vmssh "$(md_ip)" 'sudo find /opt/local-path-provisioner -maxdepth 2 2>/dev/null | sort' || true
    ;;
  probe-log)
    pod="$(k -n v01-app get pods -l app=client -o jsonpath='{.items[0].metadata.name}')"
    k -n v01-app logs "${pod}" >"${LOGD}/probe-svc-${pod}.log"
    # 最长中断 = 相邻两次成功之间的最大间隔（时间戳精确到秒）
    awk '{split(substr($1,12,8),a,":"); s=a[1]*3600+a[2]*60+a[3]; n++}
      $2=="FAIL"{f++; next}
      {if(last!="" && s-last>gap){gap=s-last; at=$1} last=s}
      END{printf "探测 %d 次，失败 %d 次，相邻两次成功的最大间隔 %d s（结束于 %s）\n", n, f, gap, at}' "${LOGD}/probe-svc-${pod}.log"
    grep FAIL "${LOGD}/probe-svc-${pod}.log" | head -n 3 || true
    grep FAIL "${LOGD}/probe-svc-${pod}.log" | tail -n 3 || true
    ;;
  del-scratch)
    k -n v01-app delete pod scratch --wait=false --ignore-not-found  # 排空时裸 Pod 可能已被删掉
    k -n v01-app delete pvc scratch --wait=false
    k -n v01-app get pvc,pods
    k get pv
    ;;
  *) echo "不认识的子命令 ${CMD}" >&2; exit 2 ;;
esac
