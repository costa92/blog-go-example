"""画文章配图 chart.png：左边是每 1% 周额度对应的 token 数，右边是 11 月 9 日那个窗口的走势。"""
import csv
from datetime import datetime

import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt
from matplotlib import font_manager

from quota import RULES, WEEK, states
from report import load, weekly_windows

CJK = "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc"  # Debian/Ubuntu 的 fonts-noto-cjk
font_manager.fontManager.addfont(CJK)
plt.rcParams["font.family"] = [font_manager.FontProperties(fname=CJK).get_name(), "sans-serif"]

BG, FG, GRID = "#14161b", "#d8dbe2", "#2a2e37"
COLORS = {"plus": "#4f8df7", "prolite": "#e08a4f", "?": "#8f96a3"}
LABELS = {"plus": "Plus", "prolite": "prolite（日志原文）", "?": "日志未记录套餐"}


def style(ax, title):
    ax.set_facecolor(BG)
    ax.set_title(title, color=FG, fontsize=15, pad=12, loc="left")
    ax.tick_params(colors=FG, labelsize=11)
    ax.grid(axis="y", color=GRID, linewidth=0.8)
    ax.set_axisbelow(True)
    for s in ax.spines.values():
        s.set_visible(False)


def draw():
    fig, (a, b) = plt.subplots(1, 2, figsize=(16, 6.8), facecolor=BG, gridspec_kw={"width_ratios": [1.15, 1]})

    rows = [r for r in csv.DictReader(open("logs/windows.csv")) if r["tok_per_pct_m"]]
    style(a, "周额度每涨 1 个百分点，本机实际跑掉的 token（百万）")
    seen = set()
    for i, r in enumerate(rows):
        v = float(r["tok_per_pct_m"])
        a.bar(i, v, 0.72, color=COLORS[r["plan"]], label=None if r["plan"] in seen else LABELS[r["plan"]])
        seen.add(r["plan"])
        a.text(i, v, f"{v:.1f}", ha="center", va="bottom", color=FG, fontsize=10)
    a.set_xticks(range(len(rows)), [r["start"][5:] for r in rows], rotation=60, fontsize=10)
    a.set_xlabel("周窗口起始日（2026 年）", color=FG, fontsize=11)
    a.legend(facecolor=BG, edgecolor=GRID, labelcolor=FG, fontsize=11, loc="upper left")

    wins = weekly_windows(load())
    reset = next(k for k in wins if datetime.fromtimestamp(k - WEEK).strftime("%m-%d") == "11-09")
    pts = [(r["t"], r["wk_pct"]) for r in wins[reset]]
    days = lambda t: (t - (reset - WEEK)) / 86400
    style(b, "11 月 9 日开始的周窗口：2.4 天用到 90%")
    b.step([days(t) for t, _ in pts], [u for _, u in pts], where="post", color="#e08a4f", linewidth=2.2, label="已用百分比")
    b.plot([0, 7], [0, 100], color="#8f96a3", linestyle="--", linewidth=1.4, label="配速线（匀速用完）")
    alarm = next(t for t, s in states(pts, reset) if RULES["超配速线 30 点"](s))
    hit = next(t for t, u in pts if u >= 90)
    for t, text, dy in ((alarm, "报警：超配速线 30 点", 12), (hit, "用到 90%", -14)):
        u = next(u for ts, u in pts if ts == t)
        b.annotate(text, (days(t), u), (days(t) + 0.9, u + dy), color=FG, fontsize=12,
                   arrowprops={"arrowstyle": "->", "color": FG})
    b.set_xlim(0, 7)
    b.set_ylim(0, 105)
    b.set_xlabel("窗口开始后的天数", color=FG, fontsize=11)
    b.legend(facecolor=BG, edgecolor=GRID, labelcolor=FG, fontsize=11, loc="lower right")

    fig.tight_layout(pad=2)
    fig.savefig("chart.png", dpi=100, facecolor=BG)


if __name__ == "__main__":
    draw()
