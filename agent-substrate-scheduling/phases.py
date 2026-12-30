#!/usr/bin/env python3
"""从 atelet 日志取出每次挂起 / 恢复的服务端耗时。

用法：python3 phases.py results/size-phases.jsonl 日志文件...
日志由 Substrate 仓库的 benchmarking/analysis/collect_logs.sh 收集。
"""
import collections
import json
import pathlib
import statistics
import sys

rows = []
for path in sys.argv[2:]:
    for line in open(path):
        if "timing breakdown" not in line:
            continue
        r = json.loads(line[line.index("{"):])
        name = r.get("ate.actor.name", "")
        for op in ("checkpoint", "restore"):
            total = r.get(f"ate.actor.{op}.duration.total")
            if total is not None and name.startswith("size-"):
                rows.append({"mb": int(name[5:]), "op": op, "total_ms": round(total * 1000, 1)})

pathlib.Path(sys.argv[1]).write_text("".join(json.dumps(r) + "\n" for r in rows))
groups = collections.defaultdict(list)
for r in rows:
    groups[r["op"], r["mb"]].append(r["total_ms"])
for (op, mb), v in sorted(groups.items()):
    print(f"{op:10} {mb:4} MiB n={len(v)} p50={statistics.median(v):.1f} min={min(v)} max={max(v)}")
