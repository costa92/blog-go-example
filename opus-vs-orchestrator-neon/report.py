"""只读 logs/runs.jsonl，打印文章里的全部数字。"""
import collections
import json
import statistics
from pathlib import Path

LOG = Path(__file__).parent / "logs" / "runs.jsonl"
ARMS = ["orch", "cc-opus"]
NAME = {"orch": "Orchestrator (Neon)", "cc-opus": "Claude Code + Opus 5.5 high"}


def load():
    return [json.loads(l) for l in LOG.read_text().splitlines() if l.strip()]


def pct(xs, q):
    xs = sorted(xs)
    return xs[min(len(xs) - 1, round(q * (len(xs) - 1)))]


def handoffs(models):
    """规划模型 → 执行模型算一次交出，执行模型 → 规划模型算一次交回。"""
    seq = [m for m in models if m.startswith("gemini-4-")]
    back = sum(1 for a, b in zip(seq, seq[1:]) if a.endswith("hydrogen") and b.endswith("neon"))
    return seq.count("gemini-4-neon"), seq.count("gemini-4-hydrogen"), back


def gens(r):
    """一次 Orchestrator 运行的每次生成：(模型, 步骤)。

    事件流里每个 DONE 的 agent_response 对应对话库里的一次生成，按顺序配对。"""
    raw = LOG.parent / "raw" / "orch" / f"{r['task']}-{r['run']}.jsonl"
    steps = [e["step_update"] for e in map(json.loads, raw.read_text().splitlines())
             if e.get("step_update", {}).get("step_type") == "agent_response" and e["step_update"].get("state") == "DONE"]
    assert len(steps) == len(r["gen_models"]), (r["task"], r["run"])
    return list(zip(r["gen_models"], steps))


def orch_split(r):
    """一次 Orchestrator 运行里 Neon / Hydrogen 各自的生成耗时和输出 token；其余算工具和调度。"""
    s = collections.Counter()
    for m, st in gens(r):
        k = m.removeprefix("gemini-4-")
        s[k + "_s"] += st.get("duration_seconds", 0)
        s[k + "_out"] += st.get("usage", {}).get("output_tokens", 0)
        s[k + "_think"] += st.get("usage", {}).get("thinking_tokens", 0)
    s["other_s"] = r["reported_s"] - s["neon_s"] - s["hydrogen_s"]
    return s


def by_arm(rows):
    d = collections.defaultdict(list)
    for r in rows:
        d[r["arm"]].append(r)
    return d


def main():
    rows = load()
    arms = by_arm(rows)
    tasks = sorted({r["task"] for r in rows})

    print("每题：全过次数（每个测试三遍都过）| 耗时中位数 s")
    print(f"{'':12}" + "".join(f"{a:>24}" for a in ARMS))
    for t in tasks:
        cells = []
        for a in ARMS:
            rs = [r for r in arms[a] if r["task"] == t]
            ok = sum(r["grade"] == "ok" for r in rs)
            med = statistics.median(r["wall_s"] for r in rs) if rs else 0
            cells.append(f"{ok}/{len(rs)} {med:7.0f}s")
        print(f"{t:12}" + "".join(f"{c:>24}" for c in cells))

    print("\n汇总")
    for a in ARMS:
        rs = arms[a]
        if not rs:
            continue
        w = [r["wall_s"] for r in rs]
        out = [r["output_tokens"] or 0 for r in rs]
        # agy 的 input_tokens 不含缓存读，Claude Code 这边 run.py 已经把缓存读写加进去了
        tin = [(r["input_tokens"] or 0) + (r.get("cache_read_tokens") or 0 if a == "orch" else 0) for r in rs]
        tools = [sum(r["tools"].values()) for r in rs]
        print(f"{NAME[a]:30} 全过 {sum(r['grade'] == 'ok' for r in rs)}/{len(rs)} "
              f"测试 {sum(r['passed'] for r in rs)}/{sum(r['tests'] for r in rs)} "
              f"耗时 p50 {statistics.median(w):.0f}s p90 {pct(w, .9):.0f}s max {max(w):.0f}s 合计 {sum(w) / 60:.0f}min | "
              f"输出 token p50 {statistics.median(out):,.0f} 平均 {statistics.mean(out):,.0f} 总输入（含缓存）p50 {statistics.median(tin):,.0f} | 工具调用 p50 {statistics.median(tools):.0f}")
        if a == "cc-opus":
            c = [r["cost_usd"] for r in rs if r.get("cost_usd") is not None]
            print(f"{'':30} CLI 报的 API 等价成本 合计 ${sum(c):.2f} 每次 p50 ${statistics.median(c):.3f}")
        if a == "orch":
            th = [r.get("thinking_tokens") or 0 for r in rs]
            print(f"{'':30} 其中思考 token p50 {statistics.median(th):,.0f}")

    print("\n没全过的运行")
    for r in rows:
        if r["grade"] != "ok":
            print(f"  {r['arm']:9} {r['task']:12} run{r['run']} {r['passed']}/{r['tests']} {r['grade']} "
                  f"失败测试 {r.get('failed_tests')} {r.get('stderr', '')[:200]}")

    print("\nOrchestrator 的分工（对话库里每次生成实际响应的模型）")
    tot = collections.Counter()
    for r in sorted(arms["orch"], key=lambda r: (r["task"], r["run"])):
        n, h, back = handoffs(r.get("gen_models", []))
        tot.update(neon=n, hydrogen=h, back=back, runs=1, any_back=int(back > 0))
        print(f"  {r['task']:12} run{r['run']} Neon {n:2} 次  Hydrogen {h:3} 次  交回 Neon {back}")
    if tot["runs"]:
        print(f"  合计 Neon {tot['neon']} / Hydrogen {tot['hydrogen']}，"
              f"Neon 占 {tot['neon'] / (tot['neon'] + tot['hydrogen']):.0%}；"
              f"{tot['any_back']}/{tot['runs']} 次运行出现交回")

    print("\n时间花在哪（秒，全部运行合计 / 每次中位数）")
    print(f"  Orchestrator agy 自报总耗时 {sum(r['reported_s'] for r in arms['orch']):.0f}（文中百分比的分母）")
    sp = [orch_split(r) for r in arms["orch"]]
    for k, label in [("neon", "Neon 生成"), ("hydrogen", "Hydrogen 生成")]:
        print(f"  Orchestrator {label:14} 合计 {sum(s[k + '_s'] for s in sp):6.0f}  中位数 {statistics.median(s[k + '_s'] for s in sp):5.0f}  "
              f"输出 token 合计 {sum(s[k + '_out'] for s in sp):,}（思考 {sum(s[k + '_think'] for s in sp):,}）"
              f" 中位数 {statistics.median(s[k + '_out'] for s in sp):,.0f} 平均 {statistics.mean(s[k + '_out'] for s in sp):,.0f}")
    print(f"  Orchestrator 工具与调度      合计 {sum(s['other_s'] for s in sp):6.0f}")
    neon = [[st for m, st in gens(r) if m.endswith("neon")] for r in arms["orch"]]
    two = [n for n in neon if len(n) == 2]
    print(f"  Neon 只出场 2 次的运行 {len(two)}/{len(neon)}：第 1 次生成中位数 {statistics.median(n[0]['duration_seconds'] for n in two):.1f}s，"
          f"第 2 次（写计划）中位数 {statistics.median(n[1]['duration_seconds'] for n in two):.0f}s、"
          f"思考 token 中位数 {statistics.median(n[1]['usage'].get('thinking_tokens', 0) for n in two):,.0f}")
    xs = [st["usage"].get("output_tokens", 0) for n in neon for st in n]
    ys = [st["duration_seconds"] for n in neon for st in n]
    slope, icpt = statistics.linear_regression(xs, ys)
    print(f"  Neon 每次生成 耗时与输出 token 相关系数 {statistics.correlation(xs, ys):.3f}，约 {1 / slope:.0f} token/s，固定开销约 {icpt:.0f}s")
    tps = [x / y for x, y in zip(xs, ys) if x > 1000]
    print(f"  其中输出超过 1000 token 的 {len(tps)} 次，单次吞吐 {min(tps):.0f}–{max(tps):.0f} token/s")
    print(f"  去掉 Neon 后每次运行（Hydrogen + 工具调度）中位数 {statistics.median(r['reported_s'] - s['neon_s'] for r, s in zip(arms['orch'], sp)):.0f}s")
    work = [sum(v for t, v in r["tools"].items() if t not in ("update_steps", "exit_plan_mode", "enter_plan_mode")) for r in arms["orch"]]
    print(f"  Orchestrator 写文件、跑命令的工具调用中位数 {statistics.median(work):.0f}")
    for a in ARMS:
        rounds = sorted({r["run"] for r in arms[a]})
        print(f"  {NAME[a]:30} 最短 {min(r['wall_s'] for r in arms[a]):.0f}s，各轮耗时中位数 "
              + " / ".join(f"{statistics.median(r['wall_s'] for r in arms[a] if r['run'] == i):.0f}" for i in rounds))
    cc = arms["cc-opus"]
    api = [r["api_s"] for r in cc]
    print(f"  Claude Code 模型 API         合计 {sum(api):6.0f}  中位数 {statistics.median(api):5.0f}")
    print(f"  Claude Code 工具与其他       合计 {sum(r['reported_s'] for r in cc) - sum(api):6.0f}")
    print(f"  Claude Code CLI 自报耗时中位数 {statistics.median(r['reported_s'] for r in cc):.0f}s（与上面「去掉 Neon」同口径）")
    for r in sorted(cc, key=lambda r: -r["reported_s"])[:2]:
        print(f"    最慢：{r['task']} run{r['run']} 总 {r['reported_s']:.0f}s，其中 API {r['api_s']:.0f}s，{r['num_turns']} 轮，{r['tools']}")

    print("\n各组自己写测试、跑测试的情况")
    for a in ARMS:
        rs = arms[a]
        top = collections.Counter()
        for r in rs:
            top.update(r["tools"])
        print(f"  {NAME[a]:30} {dict(top.most_common(8))}")


if __name__ == "__main__":
    main()
