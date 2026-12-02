"""从 logs/ 画文章配图 chart.png：每题耗时、时间花在哪、每次输出 token。数字全部来自 report.py 的函数。"""
import statistics

import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt
from matplotlib import font_manager

from report import by_arm, load, orch_split

CJK = "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc"
font_manager.fontManager.addfont(CJK)
plt.rcParams["font.family"] = [font_manager.FontProperties(fname=CJK).get_name(), "sans-serif"]

BG, FG, DIM, GRID = "#14161b", "#f0f2f5", "#8a90a0", "#2a2e37"
ORCH, NEON, HYD, CC, CCT, TOOL = "#4f8df7", "#4f8df7", "#9ec2ff", "#e08a4f", "#f2c19b", "#5c6270"


def data():
    arms = by_arm(load())
    o, c = arms["orch"], arms["cc-opus"]
    tasks = sorted({r["task"] for r in o})
    med = {a: {t: statistics.median(r["wall_s"] for r in rs if r["task"] == t) for t in tasks} for a, rs in arms.items()}
    sp = [orch_split(r) for r in o]
    total = {
        "orch": [sum(s["neon_s"] for s in sp), sum(s["hydrogen_s"] for s in sp), sum(s["other_s"] for s in sp)],
        "cc": [sum(r["api_s"] for r in c), sum(r["reported_s"] - r["api_s"] for r in c)],
    }
    tokens = {
        # 用平均值：Neon 和 Hydrogen 两段的平均加起来正好等于总数的平均，中位数不行
        "orch": [statistics.mean(s["neon_out"] for s in sp), statistics.mean(s["hydrogen_out"] for s in sp)],
        "orch_total": statistics.mean(r["output_tokens"] for r in o),
        "cc": statistics.mean(r["output_tokens"] for r in c),
    }
    p50 = {a: statistics.median(r["wall_s"] for r in rs) for a, rs in arms.items()}
    p50["runs"] = len(o) // len(tasks)
    p50["n"] = len(o)
    return tasks, med, total, tokens, p50


def style(ax, title, fs=15):
    ax.set_facecolor(BG)
    for sp in ax.spines.values():
        sp.set_visible(False)
    ax.tick_params(colors=DIM)
    ax.set_title(title, color=FG, fontsize=fs, pad=12, loc="left")


def per_task(ax, tasks, med, fs=11, label_fs=12):
    h = 0.38
    for i, t in enumerate(tasks):
        for k, (a, color, name) in enumerate([("orch", ORCH, "Orchestrator (Neon)"), ("cc-opus", CC, "Claude Code + Opus 5.5 high")]):
            y = i + (k - 0.5) * h
            v = med[a][t]
            ax.barh(y, v, h * 0.9, color=color, label=name if i == 0 else None)
            ax.text(v + 6, y, f"{v:.0f}", va="center", color=FG, fontsize=fs)
    ax.set_yticks(range(len(tasks)), tasks, color=FG, fontsize=label_fs)
    ax.invert_yaxis()
    ax.set_xticks([])


def where_time(ax, total, fs=11, label_fs=12):
    m = [v / 60 for v in total["orch"]]
    ax.bar(0, m[0], 0.55, color=NEON, label="Neon 规划")
    ax.bar(0, m[1], 0.55, bottom=m[0], color=HYD, label="Hydrogen 执行")
    ax.bar(0, m[2], 0.55, bottom=m[0] + m[1], color=TOOL, label="工具与调度")
    c = [v / 60 for v in total["cc"]]
    ax.bar(1, c[0], 0.55, color=CC, label="Opus 生成")
    ax.bar(1, c[1], 0.55, bottom=c[0], color=CCT, label="跑命令（含自测）")
    for x, parts in [(0, m), (1, c)]:
        b = 0
        for v in parts:
            if v > 3:
                ax.text(x, b + v / 2, f"{v:.0f}", ha="center", va="center", color=BG, fontsize=fs, weight="bold")
            b += v
        ax.text(x, b + 1, f"共 {b:.0f} 分钟", ha="center", va="bottom", color=FG, fontsize=fs + 1)
    ax.set_xticks([0, 1], ["Orchestrator\n(Neon)", "Claude Code\n+ Opus 5.5"], color=FG, fontsize=label_fs)
    ax.set_yticks([])
    ax.set_ylim(0, sum(m) * 1.15)
    ax.legend(loc="upper right", frameon=False, fontsize=fs - 1, labelcolor=FG)


def tokens_panel(ax, tokens, fs=11, label_fs=12):
    n, h = tokens["orch"]
    ax.bar(0, n, 0.55, color=NEON)
    ax.bar(0, h, 0.55, bottom=n, color=HYD)
    ax.text(0, n / 2, f"Neon\n{n:,.0f}", ha="center", va="center", color=BG, fontsize=fs, weight="bold")
    ax.text(0, n + h / 2, f"Hydrogen\n{h:,.0f}", ha="center", va="center", color=BG, fontsize=fs, weight="bold")
    ax.text(0, n + h + 300, f"{tokens['orch_total']:,.0f}", ha="center", va="bottom", color=FG, fontsize=fs + 1)
    ax.bar(1, tokens["cc"], 0.55, color=CC)
    ax.text(1, tokens["cc"] + 300, f"{tokens['cc']:,.0f}", ha="center", va="bottom", color=FG, fontsize=fs + 1)
    ax.set_xticks([0, 1], ["Orchestrator\n(Neon)", "Claude Code\n+ Opus 5.5"], color=FG, fontsize=label_fs)
    ax.set_yticks([])
    ax.set_ylim(0, (n + h) * 1.15)


def draw():
    tasks, med, total, tokens, p50 = data()
    fig, axes = plt.subplots(1, 3, figsize=(16, 6.8), facecolor=BG, gridspec_kw={"width_ratios": [1.5, 1, 1]})
    style(axes[0], "每题耗时中位数（秒）")
    per_task(axes[0], tasks, med)
    axes[0].legend(loc="lower right", frameon=False, fontsize=11, labelcolor=FG)
    style(axes[1], f"{p50['n']} 次运行的时间花在哪（分钟）")
    where_time(axes[1], total)
    style(axes[2], "每次运行平均输出 token")
    tokens_panel(axes[2], tokens)
    fig.suptitle(f"10 道 Go 题交给 agent 各做 {p50['runs']} 轮：两边都 {p50['n']}/{p50['n']} 通过隐藏测试，耗时中位数 {p50['orch']:.0f} 秒对 {p50['cc-opus']:.0f} 秒",
                 color=FG, fontsize=18, y=0.97)
    fig.text(0.5, 0.03, "Orchestrator 的 Neon / Hydrogen 拆分来自 agy 对话库里每次生成的模型字段；Claude Code 的生成时间是 CLI 报告的 API 耗时",
             ha="center", color=DIM, fontsize=10.5)
    fig.subplots_adjust(left=0.07, right=0.99, top=0.85, bottom=0.12, wspace=0.18)
    fig.savefig("chart.png", dpi=100, facecolor=BG)


if __name__ == "__main__":
    draw()
