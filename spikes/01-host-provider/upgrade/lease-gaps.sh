#!/usr/bin/env bash
# 读 localproxy.sh probe 的输出，列出工作节点 Lease 的各次续约时间与相邻两次续约的间隔（kubelet 默认每 10 s 续约一次），
# 以及 Ready 不为 True 的采样次数。用法：lease-gaps.sh <输出文件>
f="$1"
grep -o 'lease=[^ ]*' "${f}" | cut -d= -f2 | grep -v err | sort -u |
  awk '{split(substr($1,12,12),a,":"); s=a[1]*3600+a[2]*60+a[3]; if (l != "") printf "%s 间隔 %.1f s\n", $1, s - l; l = s}'
echo "采样 $(grep -c . "${f}") 次，Ready=True $(grep -c 'ready=True' "${f}") 次，读不到 $(grep -c 'ready=err' "${f}") 次，其余 $(grep -vcE 'ready=(True|err)' "${f}") 次"
