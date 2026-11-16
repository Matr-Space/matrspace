"""统计 netprobe.sh 的探测结果（RFC 0004 §10 复核标准第 3 条）。在验证服务器上运行：python3 -I netprobe_analyze.py ...

用法：netprobe_analyze.py <日志目录 logs/p2-R> <起 epoch> <止 epoch> [窗口后延 s，默认 35]

“排空与重入窗口”：节点 N 的 Machine 出现删除时间（timeline.log 的 M 行）起，到之后 N 上新的 echo Pod 第一次 Ready
（net-pods.log）再加后延为止。后延覆盖无头 Service 解析的刷新：kubeadm 的 CoreDNS 给 kubernetes 记录的 TTL 是 30 s，
探测 Pod 每 2 s 解析一次。源或目的节点在窗口内的样本不计入，其余样本即“没有被排空的节点之间”的探测。
中断：同一 (角色, 源, 目的, 方式) 上连续失败，长度从第一次失败到下一次成功（与 outages.sh 相同）；
遇到被排除的样本，当前的连续失败段作废，不跨窗口拼接。
"""

import collections
import datetime
import glob
import os
import re
import sys


def ts(s):
    return datetime.datetime.strptime(s, "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=datetime.timezone.utc).timestamp()


def iso(t):
    return datetime.datetime.fromtimestamp(t, datetime.timezone.utc).strftime("%H:%M:%S")


def main():
    logd, t0, t1 = sys.argv[1], int(sys.argv[2]), int(sys.argv[3])
    margin = int(sys.argv[4]) if len(sys.argv) > 4 else 35

    # 窗口起点：每台 Machine 第一次出现删除时间时所在的节点
    starts = {}
    mline = re.compile(r"^M (\S+) \S+ \S+ node=(\S*) del=(\S*) ")
    for line in open(os.path.join(logd, "timeline.log"), errors="replace"):
        m = mline.match(line)
        if m and m.group(2) and m.group(3):
            starts.setdefault(m.group(1), (m.group(2), ts(m.group(3))))
    # 窗口终点：之后该节点上第一次 Ready 的 echo Pod（按 Ready 的变化时间）
    ready = collections.defaultdict(set)
    for line in open(os.path.join(logd, "net-pods.log"), errors="replace"):
        f = line.split()
        if len(f) == 6 and f[4] == "True":
            ready[f[2]].add(ts(f[5]))
    windows = collections.defaultdict(list)
    for machine, (node, s) in sorted(starts.items(), key=lambda x: x[1][1]):
        later = sorted(r for r in ready[node] if r > s)
        e = (later[0] if later else float("inf")) + margin
        windows[node].append((s, e))
        print(f"窗口 {node:14s} {iso(s)} – {iso(e) if e != float('inf') else '结束'}（{machine}）")

    def excluded(node, t):
        return any(s <= t <= e for s, e in windows.get(node, []))

    samples = collections.defaultdict(list)
    for path in glob.glob(os.path.join(logd, "net", "*", "v01-net", "*.log")):
        role = os.path.basename(path).split("-", 1)[0]
        for line in open(path, errors="replace"):
            f = line.split()
            if len(f) != 6:
                continue
            t = int(f[0])
            if t0 <= t <= t1:
                samples[(role, f[1], f[2], f[3])].append((t, f[5]))

    total = collections.Counter()
    counted = collections.Counter()
    fails = collections.Counter()
    worst = {}
    long_runs = []
    deny_ok_all = collections.Counter()
    deny_ok = []
    deny_ok_win = []
    for key, rows in samples.items():
        role, src, dst, kind = key
        rows.sort()
        run_start = None
        for t, r in rows:
            total[(role, kind)] += 1
            if role == "deny" and r == "OK":
                deny_ok_all[kind] += 1
                if excluded(src, t) or excluded(dst, t):
                    deny_ok_win.append((t, src, dst, kind))
            if excluded(src, t) or excluded(dst, t):
                run_start = None
                continue
            counted[(role, kind)] += 1
            if role == "deny":
                if r == "OK":
                    deny_ok.append((t, src, dst, kind))
                continue
            if r == "FAIL":
                fails[kind] += 1
                if run_start is None:
                    run_start = t
            elif run_start is not None:
                d = t - run_start
                if d > worst.get(kind, (0,))[0]:
                    worst[kind] = (d, src, dst, run_start)
                if d > 5:
                    long_runs.append((run_start, d, src, dst, kind))
                run_start = None
        if role == "allow" and run_start is not None:
            print(f"未结束的失败段：{src} → {dst} {kind} 自 {iso(run_start)}")

    print(f"时间范围 {iso(t0)} – {iso(t1)}，窗口后延 {margin} s")
    for kind in ("pod", "svc"):
        w = worst.get(kind)
        print(
            f"允许组 {kind}：样本 {total[('allow', kind)]}，计入 {counted[('allow', kind)]}，计入的失败 {fails[kind]}，"
            + (f"最长中断 {w[0]} s（{w[1]} → {w[2]}，始于 {iso(w[3])}）" if w else "没有中断")
        )
        print(
            f"拒绝组 {kind}：样本 {total[('deny', kind)]}，计入 {counted[('deny', kind)]}，"
            f"计入的样本里意外放行 {sum(1 for x in deny_ok if x[3] == kind)} 次（全部样本里 {deny_ok_all[kind]} 次）"
        )
    for run in sorted(long_runs):
        print(f"超过 5 s 的中断：{iso(run[0])} {run[2]} → {run[3]} {run[4]} {run[1]} s")
    for x in sorted(deny_ok)[:10]:
        print(f"意外放行：{iso(x[0])} {x[1]} → {x[2]} {x[3]}")
    # 落在排除窗口里的意外放行也列出，并给出离目的节点上新 echo Pod 第一次 Ready 的秒数（负数为 Ready 之前）
    for t, src, dst, kind in sorted(deny_ok_win)[:20]:
        rs = [r for r in ready[dst] if any(s <= r <= e for s, e in windows.get(dst, []))]
        near = min(rs, key=lambda r: abs(r - t)) if rs else None
        rel = f"，距 {dst} 上新 echo Pod Ready {int(t - near):+d} s" if near else ""
        print(f"窗口内的意外放行：{iso(t)} {src} → {dst} {kind}{rel}")


main()
