#!/usr/bin/env python3
"""把 matrix.sh 的原始输出汇总成 Markdown 表（验证 10 报告里的表由它生成）。

用法：python3 -I summarize.py <OUT 目录>
"""
import glob
import json
import os
import re
import sys

OUT = sys.argv[1]


def load(name):
    p = os.path.join(OUT, name)
    try:
        with open(p) as f:
            return json.load(f)
    except Exception as e:  # noqa: BLE001
        return {"_error": f"{type(e).__name__}: {e}"}


def short(d):
    return d.split(":")[1][:12] if d and ":" in d else (d or "")


print("## ① 直接推送、签名、读回\n")
print("| 仓库 | index 推送后 digest 不变 | 读回的 artifactType | Referrers API | 回退标签 | 签名从哪里取到 | 公钥验签 | 私有 CA 验签 | 目录索引验签 | 标签分页（n=1） |")
print("|---|---|---|---|---|---|---|---|---|---|")
for r in ["zot", "zot21", "dist", "reg2", "harbor"]:
    b = load(f"build-direct-{r}.json")
    ins = load(f"direct-{r}-inspect-0.6.0.json")
    vk = load(f"direct-{r}-verify-key.json")
    vc = load(f"direct-{r}-verify-ca.json")
    vcat = load(f"direct-{r}-verify-cat.json")
    tp = load(f"direct-{r}-tagspage.json")
    built = (b.get("direct/widgets:0.6.0") or {}).get("digest")
    got = (ins.get("descriptor") or {}).get("digest")
    man = ins.get("manifest") or {}
    rr = ins.get("referrers") or {}
    pages = tp.get("pages")
    print(f"| {r} | {'是' if built and built == got else '否'} ({short(got)}) | `{man.get('artifactType', '')}` | "
          f"HTTP {rr.get('apiStatus')} | {'有' if rr.get('fallbackFound') else '无'} | {ins.get('source', '')} | "
          f"{vk.get('verified')} | {vc.get('verified')} | {vcat.get('verified')} | "
          f"{len(pages) if pages else 0} 页 {tp.get('error') if tp.get('error') not in (None, 'None', '<nil>') else ''} |")

print("\n## ② 镜像后对照（顶层 digest、子项与层、referrer）\n")
print("| 格子 | 全部通过 | 标签 | digest 相同 | 子项与层（取到/总数） | 源 referrer 数 | 目标 referrer 数 | 缺的 referrer | 目标上签名从哪里取到 |")
print("|---|---|---|---|---|---|---|---|---|")
for p in sorted(glob.glob(os.path.join(OUT, "compare-*.json"))):
    name = os.path.basename(p)[len("compare-"):-5]
    d = load(os.path.basename(p))
    if "_error" in d:
        print(f"| {name} | 输出无法解析：{d['_error']} | | | | | | | |")
        continue
    for pair, rows in d.items():
        if pair == "allOK":
            continue
        for c in rows:
            print(f"| {name} `{pair}` | {d.get('allOK')} | {c['tag']} | {c.get('digestEqual')} | "
                  f"{c.get('childrenFetched')}/{c.get('childrenTotal')} | {len(c.get('srcReferrers') or [])} | "
                  f"{len(c.get('dstReferrers') or [])} | {len(c.get('missingReferrers') or [])} | "
                  f"{c.get('dstReferrerSource')} (API {c.get('dstReferrersAPIStatus')}) {c.get('error', '')} |")

print("\n## ③ 断网验签\n")
print("| 位置 | 符合预期 | 不符合预期 | 出网探测 |")
print("|---|---|---|---|")
for p in sorted(glob.glob(os.path.join(OUT, "offline-*.txt"))):
    name = os.path.basename(p)[len("offline-"):-4]
    s = open(p).read()
    ok = len(re.findall(r"expect=\S+ rc=0", s))
    bad = re.findall(r"^(.*expect=\S+ rc=[1-9].*)$", s, re.M)
    eg = " ".join(re.findall(r"egress-\S+ rc=\d+", s))
    print(f"| {name} | {ok} | {len(bad)} {'; '.join(bad)} | {eg} |")

print("\n## ④ Helm\n")
for p in sorted(glob.glob(os.path.join(OUT, "helm-*.txt"))):
    name = os.path.basename(p)[len("helm-"):-4]
    s = open(p).read()
    print(f"- {name}: " + " ".join(re.findall(r"(?:pull|show)[^\n]*rc=\d+", s)))

print("\n## 代码签名用途与证书身份\n")
p = os.path.join(OUT, "eku.txt")
if os.path.exists(p):
    rows = {}
    for line in open(p):
        m = re.match(r"(\S+) leaf=(\S+) trust=(\S+) mode=(\S+) verified=(\S+) err=(.*)$", line.strip())
        if m:
            b, leaf, trust, mode, ver, err = m.groups()
            rows.setdefault((leaf, trust, mode), {})[b] = (ver, err)
    print("| 叶证书 | 信任根 | 方式 | v1.4.0 | v1.3.0 | 错误（v1.4.0） |")
    print("|---|---|---|---|---|---|")
    for (leaf, trust, mode), v in rows.items():
        a = v.get("ocisign", ("", ""))
        b = v.get("ocisign-sg130", ("", ""))
        print(f"| {leaf} | {trust} | {mode} | {a[0]} | {b[0]} | {a[1][:110]} |")
