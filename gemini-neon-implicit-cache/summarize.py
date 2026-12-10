"""从 logs/*.jsonl 汇总文中的数字：每组的逐次命中、第一次命中出现在第几次请求、预热后隔数小时是否命中、费用，以及 agy 旁证。"""
import datetime as dt
import json
import pathlib
from collections import defaultdict

LOGS = pathlib.Path(__file__).parent / "logs"
rows = []
for f in sorted(LOGS.glob("probe*.jsonl")):
    for line in f.open():
        r = json.loads(line)
        if "error" in r:
            continue
        r.setdefault("run", f"b-{r['case']}-0")  # longgap 启动时还没有 run 字段
        rows.append(r)

runs = defaultdict(list)
for r in rows:
    runs[r["run"]].append(r)

ts = lambda r: dt.datetime.fromisoformat(r["ts"])
print(f"{'run':<20}{'case':<14}{'#':>3}{'距上一次':>10}{'输入':>8}{'命中':>8}{'未命中':>8}{'输入费用$':>11}")
for run, rs in runs.items():
    for i, r in enumerate(rs):
        gap = int((ts(r) - ts(rs[i - 1])).total_seconds()) if i else 0
        print(f"{run:<20}{r['case']:<14}{i + 1:>3}{gap:>9}s{r['input_tokens']:>8}{r['cached_tokens']:>8}"
              f"{r['uncached_tokens']:>8}{r['input_usd']:>11.4f}")

# 前缀在组内不变的实验：第一次命中出现在第几次请求（预热组的探测请求不算）
print("\n前缀不变的各组，第一次命中出现在第几次请求：")
for run, rs in runs.items():
    if rs[0]["case"] in ("ts_in_system", "small"):
        continue
    seq = [r for r in rs if not r["step"].startswith("probe")]
    first = next((i for i, r in enumerate(seq, 1) if r["cached_tokens"] > 0), None)
    print(f"  {run:<20}{rs[0]['case']:<14}请求 {len(seq)} 次，" + (f"第 {first} 次命中" if first else "都没命中"))

print("\n预热到命中后，隔一段时间再请求：")
for run, rs in runs.items():
    probe = [r for r in rs if r["step"].startswith("probe")]
    if not probe:
        continue
    hit = next(r for r in rs if r["cached_tokens"] > 0)
    h = (ts(probe[0]) - ts(hit)).total_seconds() / 3600
    print(f"  {run:<20}隔 {h:.1f} 小时：命中 {probe[0]['cached_tokens']}")

hits = [r for r in rows if r["cached_tokens"] > 0]
cold = [r for r in rows if r["cached_tokens"] == 0 and r["input_tokens"] > 50_000]
print(f"\n命中 {len(hits)} 次，未命中部分 {min(r['uncached_tokens'] for r in hits)}"
      f"~{max(r['uncached_tokens'] for r in hits)} token")
avg = lambda xs, k: sum(x[k] for x in xs) / len(xs)
print(f"约 57k 前缀：冷请求输入费用均值 ${avg(cold, 'input_usd'):.4f}，命中时 ${avg(hits, 'input_usd'):.4f}，"
      f"为冷请求的 {avg(hits, 'input_usd') / avg(cold, 'input_usd'):.1%}")
total_in = sum(r["input_usd"] for r in rows)
total_out = sum(r["output_tokens"] for r in rows) * 15 / 1e6
print(f"共 {len(runs)} 组 {len(rows)} 次请求，按标价折算输入 ${total_in:.2f}，输出 ${total_out:.2f}")

# agy 的 usage 是整段对话的累计值，按相邻两轮的差看这一轮新增了多少
agy = LOGS / "agy.jsonl"
if agy.exists():
    print("\nagy 旁证（每轮新增的 input / cache_read）：")
    conv = defaultdict(list)
    for line in agy.open():
        r = json.loads(line)
        conv[r["conversation"]].append(r)
    for c, rs in conv.items():
        prev = {"input_tokens": 0, "cache_read_tokens": 0}
        cells = []
        for r in rs:
            cells.append(f"{r['step']} +{r['input_tokens'] - prev['input_tokens']}/+{r['cache_read_tokens'] - prev['cache_read_tokens']}")
            prev = r
        print(f"  {c}  " + "  ".join(cells))
