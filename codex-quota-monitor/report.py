"""只读 events.csv，打印文章里的数字，并写 logs/windows.csv（每个周窗口一行）。"""
import csv
import statistics
from collections import Counter, defaultdict
from datetime import datetime

GAP = 600  # 相邻两个快照隔 10 分钟以上，中间的百分比变化不归到本机头上
WEEK = 7 * 86400


def load():
    rows = list(csv.DictReader(open("events.csv")))
    for r in rows:
        r["t"] = datetime.fromisoformat(r["ts"].replace("Z", "+00:00")).timestamp()
        for k in ("d_input", "d_cached", "d_output", "d_total"):
            r[k] = int(r[k])
        for k in ("h5_pct", "wk_pct"):
            r[k] = float(r[k]) if r[k] else None
    rows.sort(key=lambda r: r["t"])
    return rows


def weekly_windows(rows):
    """按周窗口的重置时刻分组；同一窗口的 resets_at 会有几秒抖动，取整到 10 分钟。"""
    wins = defaultdict(list)
    for r in rows:
        if r["wk_reset"]:
            wins[round(int(r["wk_reset"]) / 600) * 600].append(r)
    return dict(sorted(wins.items()))


def window_stats(reset, rs):
    local = away = tok = fresh = 0
    for a, b in zip(rs, rs[1:]):
        d = b["wk_pct"] - a["wk_pct"]
        if b["t"] - a["t"] < GAP:
            local += d
            tok += b["d_total"]
            fresh += b["d_input"] - b["d_cached"] + b["d_output"]
        else:
            away += d
    peak = max(r["wk_pct"] for r in rs)
    hit = next((r["t"] for r in rs if r["wk_pct"] >= 90), None)
    return {
        "start": datetime.fromtimestamp(reset - WEEK).strftime("%Y-%m-%d"),
        "plan": max(r["plan"] for r in rs) or "?",
        "model": Counter(r["model"] for r in rs).most_common(1)[0][0],
        "events": len(rs),
        "peak_pct": peak,
        "local_pct": local,
        "away_pct": away,
        "tokens_m": round(tok / 1e6, 1),
        "tok_per_pct_m": round(tok / local / 1e6, 2) if local >= 5 else "",
        "fresh_per_pct_k": round(fresh / local / 1e3) if local >= 5 else "",
        "days_to_90": round((hit - (reset - WEEK)) / 86400, 1) if hit else "",
    }


def main():
    rows = load()
    used = [r for r in rows if r["d_total"] > 0]
    total = sum(r["d_total"] for r in rows)
    cached = sum(r["d_cached"] for r in rows)
    print(f"事件 {len(rows)}，有 token 增量的请求 {len(used)}，会话 {len({r['session'] for r in rows})}")
    print(f"时间范围 {rows[0]['ts'][:10]} ~ {rows[-1]['ts'][:10]}")
    print(f"总 token {total / 1e9:.2f}B，其中缓存命中的输入 {cached / total:.1%}，输出 {sum(r['d_output'] for r in rows) / 1e6:.1f}M")
    print(f"单次请求 token 中位数 {statistics.median(r['d_total'] for r in used):,.0f}")

    stats = [window_stats(k, rs) for k, rs in weekly_windows(rows).items() if len(rs) >= 100 and rs[0]["plan"] != "free"]
    with open("logs/windows.csv", "w", newline="") as f:
        w = csv.DictWriter(f, fieldnames=list(stats[0]))
        w.writeheader()
        w.writerows(stats)
    print(f"\n周窗口（至少 100 个快照）{len(stats)} 个 -> logs/windows.csv")
    for s in stats:
        print("  ", *s.values(), sep="\t")
    for plan in ("plus", "prolite"):
        v = [s["tok_per_pct_m"] for s in stats if s["plan"] == plan and s["tok_per_pct_m"]]
        f = [s["fresh_per_pct_k"] for s in stats if s["plan"] == plan and s["fresh_per_pct_k"]]
        print(f"{plan}: 每 1% 周额度 = {min(v)}M ~ {max(v)}M token（中位数 {statistics.median(v)}M），"
              f"只算未缓存输入+输出 = {min(f)}k ~ {max(f)}k")
    local = sum(s["local_pct"] for s in stats)
    away = sum(s["away_pct"] for s in stats)
    print(f"百分比涨幅：本机活跃时段 {local:.0f} 点，本机空闲时段 {away:.0f} 点（占 {away / (local + away):.0%}）")
    print("撞到 90% 的窗口：", [(s["start"], s["days_to_90"]) for s in stats if s["days_to_90"] != ""])

    d5 = dw = 0
    for a, b in zip(rows, rows[1:]):
        if a["h5_reset"] and a["h5_reset"] == b["h5_reset"] and a["wk_reset"] == b["wk_reset"] and b["t"] - a["t"] < GAP:
            d5 += b["h5_pct"] - a["h5_pct"]
            dw += b["wk_pct"] - a["wk_pct"]
    h5 = [r for r in rows if r["h5_reset"]]
    full = {r["h5_reset"] for r in h5 if r["h5_pct"] >= 90}
    print(f"\n5 小时窗口：{len({r['h5_reset'] for r in h5})} 个，其中 {len(full)} 个用到 90% 以上；"
          f"最后一次出现 {h5[-1]['ts'][:10]}")
    print(f"周额度每涨 1 点，5 小时额度涨 {d5 / dw:.1f} 点 -> 一个 5 小时窗口约等于周额度的 {100 * dw / d5:.0f}%")

    busy = defaultdict(set)
    for r in used:
        busy[int(r["t"] // GAP)].add(r["session"])
    multi = sum(len(v) >= 2 for v in busy.values())
    print(f"\n10 分钟时间片 {len(busy)} 个，同时有 2 个以上会话的 {multi} 个（{multi / len(busy):.0%}），最多 {max(map(len, busy.values()))} 个")


if __name__ == "__main__":
    main()
