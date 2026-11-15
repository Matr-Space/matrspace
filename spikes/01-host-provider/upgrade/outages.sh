#!/usr/bin/env bash
# 从 probe-api.log（每行“时间 HTTP 码”，每秒一次）里找出 [起, 止] 时间窗内的中断段：连续的非 200 行。
# 用法：outages.sh <probe-api.log> <起 ISO 时间> <止 ISO 时间>
# 输出每段的起止时间与长度（秒，按首个失败到下一个 200 之间的时间算），以及合计。
set -o errexit -o nounset -o pipefail
f="$1"
from="$2"
to="$3"
awk -v from="${from}" -v to="${to}" '
  function sec(t,   a, d) { split(substr(t, 12, 12), a, ":"); d = substr(t, 9, 2); return d * 86400 + a[1] * 3600 + a[2] * 60 + a[3] }
  $1 < from || $1 > to { next }
  {
    s = sec($1)
    if ($2 != "200") {
      if (start == "") { start = $1; ss = s }
      fails++
    } else if (start != "") {
      len = s - ss
      printf "中断 %s → %s  %.1f s（%d 次失败）\n", start, $1, len, fails
      total += len; n++; if (len > max) max = len
      start = ""; fails = 0
    }
    probes++
  }
  END {
    if (start != "") printf "中断 %s → （窗口结束仍未恢复）\n", start
    printf "窗口内探测 %d 次，中断 %d 段，合计 %.1f s，最长 %.1f s\n", probes, n, total, max
  }' "${f}"
