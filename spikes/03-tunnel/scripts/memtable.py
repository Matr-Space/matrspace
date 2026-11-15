#!/usr/bin/env python3
"""把 memsplit.py 的输出整理成报告第 5.5 节的表（三个副本相加，MiB）。

用法：python3 -I memtable.py <a|b> <列名>=<memsplit 的 JSON> ...
(a) 与 (b) 的归类不同：(a) 公共端口上的 HTTP/1.1 连接都是 agent 的隧道连接；(b) 公共端口上的 HTTP/2 连接
都是 (b1) 的 gRPC 流。GC 余量按存活内存的比例分摊，是近似。
"""
import json, sys
impl = sys.argv[1]
S = lambda *ks: [k for k0 in ks for k in (k0, k0 + "(stacks)")]
if impl == "a":
    ROWS = [
        ("T", "隧道库 remotedialer", S("remotedialer")),
        ("T", "隧道库 gorilla/websocket", S("websocket")),
        ("T", "隧道：公共端口上 agent 连接的 HTTP/1.1 缓冲（升级前由 net/http 分配，升级后沿用）", S("http1-server")),
        ("T", "包装层 rdtunnel", S("rdtunnel")),
        ("P", "原型网关：前端与反向代理", S("frontend", "gateway-main")),
        ("P", "原型网关：内层 TLS 与 HTTP/2 连接池", S("inner", "http-client")),
        ("P", "原型网关：面向用户的 HTTP/2 服务端", S("http2-server")),
        ("O", "其他：运行时、初始化", S("runtime", "init", "other")),
    ]
else:
    ROWS = [
        ("T", "隧道：(b1) 转发 anptunnel", S("anptunnel")),
        ("T", "隧道：公共端口上 agent 的 HTTP/2 连接（net/http 服务端）", S("http2-server", "http1-server")),
        ("T", "隧道：konnectivity-client 与 gRPC", S("konnectivity", "grpc")),
        ("P", "原型网关：前端与反向代理", S("frontend", "gateway-main")),
        ("M", "原型网关的内层连接池，混有 (b1) 转发到 proxy-server 的 HTTP/2 客户端", S("inner", "http-client")),
        ("O", "其他：运行时、初始化", S("runtime", "init", "other", "remotedialer", "websocket", "rdtunnel")),
    ]
cols = [(a.split("=", 1)[0], json.load(open(a.split("=", 1)[1]))) for a in sys.argv[2:]]
print("| 部分 | " + " | ".join(l for l, _ in cols) + " |")
print("|---|" + "---|" * len(cols))
grp = {l: {"T": 0.0, "P": 0.0, "M": 0.0, "O": 0.0} for l, _ in cols}
for g, name, keys in ROWS:
    vals = []
    for l, d in cols:
        v = sum(d["total"]["byCategoryMiB"].get(k, 0) for k in keys)
        grp[l][g] += v
        vals.append(v)
    print(f"| {name} | " + " | ".join(f"{v:.0f}" for v in vals) + " |")
print("| 运行时与 GC 余量（RSS 减去存活对象与协程栈） | " + " | ".join(f"{d['total']['runtimeAndGCSlackMiB']:.0f}" for _, d in cols) + " |")
print("| **合计 RSS** | " + " | ".join(f"**{d['total']['rssMiB']:.0f}**" for _, d in cols) + " |")
print("| 每会话：RSS 增量（上表的算法） | " + " | ".join(f"{d['perSessionMiB']['rssIncrement(report formula)']:.2f}" for _, d in cols) + " |")
print("| 每会话：隧道一侧的存活内存 | " + " | ".join(f"{grp[l]['T']/500:.2f}" for l, _ in cols) + " |")
print("| 每会话：原型网关的存活内存" + ("（(b) 含混在一起的一行）" if impl == "b" else "") + " | " + " | ".join(f"{(grp[l]['P']+grp[l]['M'])/500:.2f}" for l, _ in cols) + " |")
out = []
for l, d in cols:
    t = d["total"]; live = t["heapLiveMiB"] + t["stacksMiB"]
    inc = d["perSessionMiB"]["rssIncrement(report formula)"] * 500
    share = grp[l]["T"] / live
    out.append(f"{(grp[l]['T'] + (inc - live) * share)/500:.2f}")
print("| 每会话：隧道一侧，加上按存活内存比例分摊的 GC 余量（推断） | " + " | ".join(out) + " |")
