#!/bin/sh
# 主机 agent 的最小原型（只为判定 S3）：出站轮询管理集群里本主机的一个 ConfigMap（类比 RFC 0004 的 HostTask），
# 序号增加且操作为 reset 时执行本机的清理脚本，把完成的序号写回。不监听任何端口，不需要 SSH。
# 配置在 /etc/v01-hostagent/：server（管理集群 apiserver 地址）、resolve（curl --resolve 的值）、ca.crt、token、
# name（ConfigMap 名）。
set -u
D=/etc/v01-hostagent
NSP=v01-hosts
STATE=/var/lib/v01-hostagent/done-seq
mkdir -p /var/lib/v01-hostagent
[ -f "${STATE}" ] || echo 0 >"${STATE}"
SERVER="$(cat ${D}/server)"
NAME="$(cat ${D}/name)"
api() { curl -fsS --resolve "$(cat ${D}/resolve)" --cacert "${D}/ca.crt" -H "Authorization: Bearer $(cat ${D}/token)" "$@"; }
URL="${SERVER}/api/v1/namespaces/${NSP}/configmaps/${NAME}"
while true; do
  cm="$(api "${URL}" 2>/dev/null)" || { sleep 5; continue; }
  seq="$(printf '%s' "${cm}" | sed -n 's/.*"seq": *"\([0-9]*\)".*/\1/p')"
  op="$(printf '%s' "${cm}" | sed -n 's/.*"op": *"\([a-z]*\)".*/\1/p')"
  done_seq="$(cat "${STATE}")"
  if [ -n "${seq}" ] && [ "${seq}" -gt "${done_seq}" ]; then
    echo "$(date -u +%FT%TZ) 任务 seq=${seq} op=${op}" >>/var/log/v01-hostagent.log
    result=unknown-op
    if [ "${op}" = reset ]; then
      V01_CLEANUP_BY=hostagent /usr/local/sbin/v01-cleanup.sh && result=ok || result="failed-$?"
    fi
    echo "${seq}" >"${STATE}"
    api -X PATCH -H 'Content-Type: application/merge-patch+json' \
      -d "{\"data\":{\"doneSeq\":\"${seq}\",\"result\":\"${result}\",\"at\":\"$(date -u +%FT%TZ)\"}}" "${URL}" >/dev/null &&
      echo "$(date -u +%FT%TZ) 已回报 seq=${seq} result=${result}" >>/var/log/v01-hostagent.log
  fi
  sleep 3
done
