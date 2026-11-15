#!/usr/bin/env python3
"""汇总一次 run.sh 的输出，按 RFC 0002 §9.2 第 1–6 条给出数字。用法：python3 -I analyze.py <RUN 目录>"""
import glob
import json
import os
import re
import statistics
import sys
from collections import Counter, defaultdict

run = sys.argv[1]


def load(p):
    try:
        with open(os.path.join(run, p)) as f:
            return json.load(f)
    except Exception:
        return None


out = {"run": os.path.basename(run)}
params = open(os.path.join(run, "params.txt")).read().split("\n")[0]
out["params"] = params
n = int(re.search(r"clusters=(\d+)", params).group(1))

# 第 1–4 条：主负载的汇总
s = load("load/summary.json")
if s:
    out["load"] = {k: s[k] for k in ("duration", "clusters", "reqOK", "req503", "req502", "reqErr", "reqOther",
                                     "frontendRetry", "crossCluster", "latencyMs", "watch", "probe", "chaosRounds",
                                     "killRecoveryAll", "outages")}
    out["kills"] = s["kills"]
w = load("load-watchonly/summary.json")
if w:
    out["watchOnly"] = {k: w[k] for k in ("duration", "crossCluster", "watch", "probe")}

# 崩溃：supervisor.log 里 rc 不是 137（被 kill-replica 杀）也不是收尾时的 143/0 的退出
exits = []
stop_ts = None
if os.path.exists(os.path.join(run, "stop")):
    stop_ts = os.path.getmtime(os.path.join(run, "stop"))
for line in open(os.path.join(run, "logs/supervisor.log")):
    m = re.match(r"(\S+) (\S+) exited pid=(\d+) rc=(\d+)", line)
    if m:
        exits.append((float(m.group(1)), m.group(2), int(m.group(4))))
during = [e for e in exits if stop_ts is None or e[0] < stop_ts - 1]
out["exits"] = dict(Counter(f"{e[1]} rc={e[2]}" for e in during))
out["crashes"] = [f"{e[1]} rc={e[2]}" for e in during if e[2] not in (137,)]

# 第 5 条：开销
bench = {}
for p in sorted(glob.glob(os.path.join(run, "bench-*.json"))):
    tag = os.path.basename(p)[6:-5]
    try:
        bench[tag] = json.load(open(p))
    except Exception:
        bench[tag] = "unparsable"
out["bench"] = bench


def p99(tag):
    b = bench.get(tag)
    return b.get("P99") if isinstance(b, dict) else None


for phase in ("idle", "load"):
    # 基线在隧道测量的前后各测一次，取两次 P99 的平均
    ds = [x for x in (p99(f"{phase}-direct"), p99(f"{phase}2-direct")) if x is not None]
    d = sum(ds) / len(ds) if ds else None
    t, tp = p99(f"{phase}-tunnel"), p99(f"{phase}-tunnel-plain")
    if d is not None and t is not None:
        out[f"overhead_{phase}_p99_ms"] = round(t - d, 2)
        out[f"baseline_{phase}_p99_ms"] = [round(x, 2) for x in ds]
    if tp is not None and t is not None:
        out[f"innerTLS_{phase}_p99_ms"] = round(t - tp, 2)

# 网关每会话内存：空载时（N 个会话）相对 0 个会话的 RSS 增量 / N
mem = {}
for r in (1, 2, 3):
    z, i, e = load(f"gw-{r}-0sessions.json"), load(f"gw-{r}-idle.json"), load(f"gw-{r}-load.json")
    if z and i:
        mem[f"gw-{r}"] = {"rss0": round(z["proc"]["rssMiB"], 1), "rssIdle": round(i["proc"]["rssMiB"], 1),
                          "rssLoad": round(e["proc"]["rssMiB"], 1) if e else None,
                          "sessionsIdle": i["tunnel"].get("localSessions", i["tunnel"].get("localClusters"))}
out["gatewayMem"] = mem
if mem:
    d_idle = sum(v["rssIdle"] - v["rss0"] for v in mem.values())
    out["gatewayMiBPerSession_idle"] = round(d_idle / n, 3)
    if all(v["rssLoad"] for v in mem.values()):
        d_load = sum(v["rssLoad"] - v["rss0"] for v in mem.values())
        out["gatewayMiBPerSession_load"] = round(d_load / n, 3)

# 资源：samples.tsv 里各进程 RSS 的最大值与 CPU 秒的增量
rss = defaultdict(list)
cpu = defaultdict(list)
pa = []
for line in open(os.path.join(run, "samples.tsv")):
    f = line.rstrip("\n").split("\t")
    if len(f) < 5:
        continue
    if f[1] == "proxy-agents":
        m = re.match(r"n=(\d+)", f[2])
        pa.append({"ts": int(f[0]), "n": int(m.group(1)), "sumKiB": int(f[3]),
                   "cpu": float(f[4][4:]), "max": int(f[5][4:]), "median": int(f[6][7:])})
        continue
    if f[1] == "loadavg":
        continue
    try:
        rss[f[1]].append(int(f[3]))
        cpu[f[1]].append((int(f[0]), float(f[4])))
    except ValueError:
        pass
out["rssMaxMiB"] = {k: round(max(v) / 1024, 1) for k, v in sorted(rss.items())}
if pa:
    out["proxyAgents"] = {
        "nMin": min(x["n"] for x in pa), "nMax": max(x["n"] for x in pa),
        "rssMaxMiB": round(max(x["max"] for x in pa) / 1024, 1),
        "rssMedianMiB_last": round(pa[-1]["median"] / 1024, 1),
        "rssSumMaxMiB": round(max(x["sumKiB"] for x in pa) / 1024, 1),
        "cpuSecondsTotal_last": pa[-1]["cpu"],
    }

# 竞争报告（race 模式）
reports = glob.glob(os.path.join(run, "race", "report.*"))
if reports:
    sites = Counter()
    total = 0
    per_proc = Counter()
    for p in reports:
        txt = open(p, errors="replace").read()
        blocks = txt.split("WARNING: DATA RACE")[1:]
        total += len(blocks)
        per_proc[os.path.basename(p)] += len(blocks)
        for b in blocks:
            frames = re.findall(r"^\s+([\w./\-]+\.\(?\*?[\w]+\)?\.?[\w.]*)\(\)\n\s+(\S+\.go):\d+", b, re.M)
            top = []
            for fn, file in frames:
                if "/src/runtime/" in file or "/src/sync/" in file:
                    continue
                top.append(fn.split("/")[-1])
                if len(top) == 1:
                    break
            # 两个访问各取第一帧
            acc = re.findall(r"^(?:Read|Write|Previous read|Previous write) at .*\n\s+([\w./\-()*]+)\(\)", b, re.M)
            sites[" | ".join(a.split("/")[-1] for a in acc[:2])] += 1
    out["race"] = {"reports": total, "files": len(reports), "bySite": dict(sites.most_common())}
else:
    out["race"] = {"reports": 0, "files": 0}

print(json.dumps(out, indent=2, ensure_ascii=False))
