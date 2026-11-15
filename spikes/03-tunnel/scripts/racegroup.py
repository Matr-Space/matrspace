#!/usr/bin/env python3
"""按两个访问各自的第一帧（跳过 runtime、sync）给 Go 的竞争报告分组（复核意见 r03-3）。

用法：python3 -I racegroup.py <日志文件...>
输出每组的报告数、涉及的文件数与“访问一 vs 访问二”的源码位置。同一对位置的两种先后顺序分开列出。
"""
import collections
import re
import sys

cnt = collections.Counter()
files = collections.defaultdict(set)
for fn in sys.argv[1:]:
    txt = open(fn, errors="replace").read()
    for rep in txt.split("WARNING: DATA RACE")[1:]:
        rep = rep.split("==================")[0]
        keys = []
        for sec in re.split(r"\n(?=(?:Read|Write|Previous read|Previous write) at )", rep):
            if not re.match(r"\s*(Read|Write|Previous read|Previous write) at", sec):
                continue
            for line in sec.split("\n\n")[0].splitlines():
                if ".go:" in line and "/src/runtime/" not in line and "/src/sync/" not in line:
                    keys.append(re.search(r"([\w.\-]+\.go:\d+)", line).group(1))
                    break
        k = " vs ".join(keys[:2])
        cnt[k] += 1
        files[k].add(fn)
for k, v in cnt.most_common():
    print(v, len(files[k]), k)
print("total", sum(cnt.values()), "files", len(set().union(*files.values())) if files else 0)
