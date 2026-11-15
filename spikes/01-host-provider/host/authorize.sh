#!/usr/bin/env bash
# 在本机（Mac）运行：把服务器上 v01 的专用公钥加进虚拟机 matr 的 authorized_keys，
# 并把这些虚拟机的 known_hosts 行（hack/lab 预生成的主机密钥）写到服务器的 $V01/keys/known_hosts。
# 这对应“入网时由平台管理员把平台入网专用的公钥临时放进 authorized_keys”（RFC 0004 §5.4）。
# 用法：MATR_LAB_SSH=<user@host> LAB=<hack/lab/lab.sh 的路径> authorize.sh <虚拟机名>...
# 加 --revoke：反过来把这把公钥从 authorized_keys 删掉（验证“SSH 凭据撤销之后能否清理”）。
set -o errexit -o nounset -o pipefail

: "${MATR_LAB_SSH:?}" "${LAB:?}"
KEY="${MATR_LAB_KEY:-$HOME/.ssh/matrspace-lab_ed25519}"
SSHS=(ssh -i "${KEY}" -o IdentitiesOnly=yes -o BatchMode=yes "${MATR_LAB_SSH}")

revoke=0
if [ "${1:-}" = --revoke ]; then revoke=1; shift; fi

pub="$("${SSHS[@]}" 'cat ~/validations/v01/keys/v01-capi_ed25519.pub')"
case "${pub}" in ssh-ed25519\ *\ v01-capi) ;; *) echo "公钥格式不对" >&2; exit 1 ;; esac

for vm in "$@"; do
  if [ "${revoke}" = 1 ]; then
    "${LAB}" ssh "${vm}" "sed -i '/ v01-capi\$/d' ~/.ssh/authorized_keys; grep -c . ~/.ssh/authorized_keys"
    echo "${vm}：已撤销 v01-capi"
    continue
  fi
  printf '%s\n' "${pub}" | "${LAB}" ssh "${vm}" 'grep -qxF "$(cat)" ~/.ssh/authorized_keys 2>/dev/null && echo 已有 || true'
  "${LAB}" ssh "${vm}" "grep -q ' v01-capi\$' ~/.ssh/authorized_keys || echo '${pub}' >> ~/.ssh/authorized_keys; grep -c . ~/.ssh/authorized_keys"
  line="$("${LAB}" known-hosts "${vm}")"
  ip="${line%% *}"
  "${SSHS[@]}" "touch ~/validations/v01/keys/known_hosts; sed -i '/^${ip//./\\.} /d' ~/validations/v01/keys/known_hosts; echo '${line}' >> ~/validations/v01/keys/known_hosts"
  echo "${vm}（${ip}）：已授权 v01-capi，known_hosts 已更新"
done
