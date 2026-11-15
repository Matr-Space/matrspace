#!/usr/bin/env python3
"""把网关的内存拆成隧道一侧与原型网关一侧（复核意见 r03-2）。

用法：python3 -I memsplit.py <RUN 目录> <标签> [会话数，默认 500]
读 run.sh 的 snapshot 在 $RUN/prof/ 下留的 gw-<r>-<标签>.heap / .goroutine / .stats.json。

做法：
  - 堆：`go tool pprof -traces -sample_index=inuse_space -unit=B`，每个分配栈从叶到根找第一个能归类
    的帧（下表 RULES），按类别累加。inuse_space 是最近一次 GC 时仍存活的对象，不含 GC 余量。
  - 协程栈：goroutine 剖析按同样的规则数每类协程的个数，再按个数比例分摊 runtime/metrics 的
    /memory/classes/heap/stacks（各协程的栈大小不同，按个数分摊是近似，报告里标推断）。
  - RSS 里其余部分（堆的空闲与未归还部分、运行时元数据、程序文本等）单列为“运行时与 GC 余量”。
"""
import collections
import json
import os
import re
import subprocess
import sys

run, tag = sys.argv[1], sys.argv[2]
nsess = int(sys.argv[3]) if len(sys.argv) > 3 else 500

# (帧里包含的子串, 类别)。从叶到根逐帧检查，第一个命中的决定类别。
RULES = [
    ("spikes/03-tunnel/inner.", "inner"),
    ("spikes/03-tunnel/rdtunnel.", "rdtunnel"),
    ("rancher/remotedialer.", "remotedialer"),
    ("gorilla/websocket.", "websocket"),
    ("spikes/03-tunnel/anptunnel.", "anptunnel"),
    ("konnectivity-client", "konnectivity"),
    ("google.golang.org/grpc", "grpc"),
    ("net/http/httputil.", "frontend"),
    ("main.(*feProxy)", "frontend"),
    ("main.", "gateway-main"),
    # 标准库的 HTTP：客户端一侧只有内层连接池（与开销测量的直连客户端）在用；服务端一侧分 HTTP/2（面向用户
    # 的 h2c 前端；(b) 时还有公共端口上 agent 的 gRPC 流）与 HTTP/1.1（(a) 的隧道升级前、拉取）。
    ("ClientConn", "http-client"),
    ("clientConn", "http-client"),
    ("clientStream", "http-client"),
    ("persistConn", "http-client"),
    ("net/http.(*Transport)", "http-client"),
    ("serverConn", "http2-server"),
    ("http2responseWriter", "http2-server"),
    ("net/http.(*conn)", "http1-server"),
    ("net/http.(*response)", "http1-server"),
    ("net/http.(*Server)", "http1-server"),
    # 运行时自身（协程描述符、M、GC）与包初始化
    ("runtime.malg", "runtime"),
    ("runtime.allocm", "runtime"),
    ("runtime.gcBgMarkWorker", "runtime"),
    ("runtime.doInit", "init"),
]

GROUP = {
    "remotedialer": "tunnel", "websocket": "tunnel", "rdtunnel": "tunnel",
    "anptunnel": "tunnel", "konnectivity": "tunnel", "grpc": "tunnel",
    "inner": "prototype", "http-client": "prototype", "frontend": "prototype",
    "http2-server": "prototype", "gateway-main": "prototype",
    "http1-server": "shared", "other": "shared", "runtime": "shared", "init": "shared",
}


# 这几类先在整条栈上找：(b1) 的转发与 konnectivity-client 用的是标准库的 ReverseProxy、Transport 与 gRPC，
# 只按叶端的帧会被算进原型网关。转发的 Transport 自己起的读协程栈上没有它们的帧，仍会落进 http-client
# （与内层连接池混在一起），报告里注明。
ANYWHERE = [
    ("spikes/03-tunnel/anptunnel.", "anptunnel"),
    ("konnectivity-client", "konnectivity"),
]


def classify(frames):
    for sub, cat in ANYWHERE:
        if any(sub in f for f in frames):
            return cat
    for f in frames:
        for sub, cat in RULES:
            if sub in f:
                return cat
    return "other"


def traces(path, index):
    args = ["go", "tool", "pprof", "-traces"]
    if index:
        args += ["-sample_index=" + index, "-unit=B"]
    out = subprocess.run(args + [path], capture_output=True, text=True, check=True).stdout
    blocks = out.split("-----------+-------------------------------------------------------")[1:]
    for b in blocks:
        val, frames = None, []
        for line in b.splitlines():
            if not line.strip() or re.match(r"^\s+\w+:\s", line):  # 空行与标签行（bytes: 32kB）
                continue
            m = re.match(r"^\s*([0-9.]+)(B?)\s+(\S.*)$", line)
            if val is None and m:
                val = float(m.group(1))
                frames.append(m.group(3).strip())
            elif val is not None:
                frames.append(line.strip())
        if val is not None:
            yield val, frames


res = {"tag": tag, "sessions": nsess, "replicas": {}}
tot = collections.Counter()
tot_g = collections.Counter()
tot_rss = tot_stacks = tot_objects = tot_rss0 = 0.0
for r in (1, 2, 3):
    base = os.path.join(run, "prof", f"gw-{r}-{tag}")
    if not os.path.exists(base + ".heap"):
        continue
    st = json.load(open(base + ".stats.json"))
    mc = st["proc"].get("memClasses", {})
    heap = collections.Counter()
    for v, fr in traces(base + ".heap", "inuse_space"):
        heap[classify(fr)] += v / (1 << 20)
    gor = collections.Counter()
    for v, fr in traces(base + ".goroutine", None):
        gor[classify(fr)] += v
    stacks = mc.get("heapStacks", 0) + mc.get("osStacks", 0)
    ng = sum(gor.values()) or 1
    stack_by = {k: stacks * n / ng for k, n in gor.items()}
    rss = st["proc"]["rssMiB"]
    z = os.path.join(run, f"gw-{r}-0sessions.json")
    if os.path.exists(z):
        tot_rss0 += json.load(open(z))["proc"]["rssMiB"]
    rep = {
        "rssMiB": round(rss, 1),
        "heapObjectsMiB(memClasses)": round(mc.get("heapObjects", 0), 1),
        "heapInuseByCategoryMiB": {k: round(v, 1) for k, v in heap.most_common()},
        "goroutinesByCategory": dict(gor.most_common()),
        "stacksMiB": round(stacks, 1),
        "sessions": st["tunnel"].get("localSessions", st["tunnel"].get("localClusters")),
    }
    res["replicas"][f"gw-{r}"] = rep
    for k, v in heap.items():
        tot[k] += v
    for k, v in stack_by.items():
        tot[k + "(stacks)"] += v
    for k, v in gor.items():
        tot_g[k] += v
    tot_rss += rss
    tot_stacks += stacks
    tot_objects += sum(heap.values())

by_group = collections.Counter()
for k, v in tot.items():
    by_group[GROUP.get(k.replace("(stacks)", ""), "shared")] += v
rest = tot_rss - tot_objects - tot_stacks
res["total"] = {
    "rssMiB": round(tot_rss, 1),
    "heapLiveMiB": round(tot_objects, 1),
    "stacksMiB": round(tot_stacks, 1),
    "runtimeAndGCSlackMiB": round(rest, 1),
    "byCategoryMiB": {k: round(v, 1) for k, v in tot.most_common()},
    "byGroupMiB": {k: round(v, 1) for k, v in by_group.most_common()},
    "goroutines": dict(tot_g.most_common()),
}
res["perSessionMiB"] = {
    "rssIncrement(report formula)": round((tot_rss - tot_rss0) / nsess, 3) if tot_rss0 else None,
    "rss": round(tot_rss / nsess, 3),
    **{k: round(v / nsess, 3) for k, v in by_group.most_common()},
    "runtimeAndGCSlack": round(rest / nsess, 3),
}
print(json.dumps(res, indent=2, ensure_ascii=False))
