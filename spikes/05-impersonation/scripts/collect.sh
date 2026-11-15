#!/usr/bin/env bash
# 把 out/ 里的结果整理到 out/results/（差分测试与审计关联只留统计、不一致项与少量样本），供提交到分支。
# 结果里不应出现服务器地址、用户名与本机路径；这里再按 $HOME 统一替换一次。
source "$(dirname "$0")/env.sh"
R="$OUT/results"; rm -rf "$R"; mkdir -p "$R"
cd "$OUT"
grep -v "^+" extlat-open.log > extlat-open.txt 2>/dev/null || true
for f in *.txt latency-*.json latency-*.log extlat-*.json extlat.log extscale-*.json extscale.log probe-*.json; do [ -f "$f" ] && cp "$f" "$R/"; done
python3 - "$R" <<'PY'
import json, sys, glob, os
r = sys.argv[1]
for f in glob.glob("difftest-*.json"):
    d = json.load(open(f))
    out = {"seed": d["seed"], "stats": d["stats"], "mismatch": d["mismatch"], "sampleCases": d["cases"][:40]}
    json.dump(out, open(os.path.join(r, f), "w"), ensure_ascii=False, indent=1)
for f in glob.glob("audit-*.json"):
    d = json.load(open(f))
    rows = d["rows"]
    out = {"stats": d["stats"],
           "notFound": [x for x in rows if not x["found"]],
           "deniedAtImpersonation": [x for x in rows if x["found"] and not x["impersonatedUser"]][:20],
           "sampleRows": [x for x in rows if x["found"] and x["impersonatedUser"]][:30]}
    json.dump(out, open(os.path.join(r, f), "w"), ensure_ascii=False, indent=1)
PY
grep -rl "$HOME" "$R" | xargs -r sed -i "s|$HOME|\$HOME|g"
ls -la "$R"
