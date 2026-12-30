#!/usr/bin/env python3
"""汇总 results/ 下的 JSONL，输出中位数、P95 和范围。"""
import collections
import json
import pathlib
import statistics

R = pathlib.Path(__file__).parent / "results"


def load(name):
    return [json.loads(line) for line in (R / f"{name}.jsonl").read_text().splitlines()]


def q(rows, key):
    v = sorted(r[key] for r in rows)
    p95 = v[max(0, -(-len(v) * 95 // 100) - 1)]
    return f"{key:14} n={len(v):<4} p50={statistics.median(v):8.1f} p95={p95:8.1f} min={v[0]:8.1f} max={v[-1]:8.1f}"


print("新建 Pod"); [print(" ", q(load("pod"), k)) for k in ("scheduled_ms", "ms")]
print("恢复 actor"); [print(" ", q(load("resume"), k)) for k in ("ms", "warm_ms")]
size = load("size")
for mb in sorted({r["mb"] for r in size}):
    print(f"状态 {mb} MiB")
    [print(" ", q([r for r in size if r["mb"] == mb], k)) for k in ("suspend_ms", "ms", "sum_ms", "sum_again_ms")]
full = load("full")
for case in ("never", "freed_after_2s"):
    rows = [r for r in full if r["case"] == case]
    print("池满", case, dict(collections.Counter(r["status"] for r in rows))); print(" ", q(rows, "ms"))
mux = load("multiplex")
used = collections.defaultdict(set)
for r in mux:
    used[r["actor"]].add(r["worker"])
print("复用", dict(collections.Counter(r["status"] for r in mux)),
      "计数正确", sum(r["count"] == str(r["want"]) for r in mux), "/", len(mux),
      "换过 worker 的 actor", sum(len(v) > 1 for v in used.values()), "/", len(used))
print(" ", q(mux, "ms"))
