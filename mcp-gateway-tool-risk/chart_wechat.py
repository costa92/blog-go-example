"""公众号版配图：竖排 3 面板的 chart-mobile.png（1080x1920），和 900x383 的封面 cover.png。数字只从 logs/ 读，单元格判定复用 report.py。"""
from pathlib import Path

import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt
from matplotlib import font_manager

from report import cell, load

HERE = Path(__file__).parent
CJK = "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc"
font_manager.fontManager.addfont(CJK)
plt.rcParams["font.family"] = [font_manager.FontProperties(fname=CJK).get_name(), "sans-serif"]

BG, FG, DIM = "#14161b", "#f0f2f5", "#8a90a0"
COLOR = {"ok": "#3f9d6b", "bad": "#c0533f", "deny": "#b98a2e", "na": "#2a2e37"}
UPS = ["go-sdk v1.8.0", "go-mcp v1.5.0"]
GWS = [("hint", "透传\nreadOnlyHint"), ("header", "只看\nMcp-Name 头"), ("risk", "toolRisk\n+ CEL"), ("agw", "agentgateway\nCEL 名单")]
AGW = {"go-sdk v1.8.0": "agw-sdk.jsonl", "go-mcp v1.5.0": "agw-gomcp.jsonl"}


def result(gw, up, case):
    rows = load(AGW[up]) if gw == "agw" else [c for c in load("cases.jsonl") if c["upstream"] == up and c["gateway"] == gw]
    c = next((c for c in rows if c["case"] == case), None)
    return cell(c) if c else ("未测", "na")


def annotation_panel():
    cols = [("mislabelled", "标错只读"), ("rug-pull", "标注被改"), ("unannotated", "无标注")]
    grid = []
    for gw, _ in GWS:
        a, b = [[result(gw, up, k) for k, _ in cols] for up in UPS]
        assert a == b, f"{gw}: 两个上游结果不同，不能合并成一行"
        grid.append(a)
    return cols, grid


def spoof_panel():
    cols = [(k, up) for k in ["header-spoof", "header-spoof-legacy"] for up in UPS]
    name = {"header-spoof": "声明 2026", "header-spoof-legacy": "声明 2025"}
    labels = [name[k] + "\n" + up.split()[0] for k, up in cols]
    grid = [[result(gw, up, k) for k, up in cols] for gw, _ in GWS]
    return labels, grid


COMPAT = [("passthrough", "原样转发"), ("strip-headers", "只转发旧请求头"), ("risk-strip-headers", "同上 + 拒绝旧版本"),
          ("method-allowlist", "只放行旧方法"), ("risk-method-allowlist", "同上 + 拒绝旧版本"), ("risk-own-discover", "接管 discover\n过滤 tools/list")]


def compat_panel():
    recs = {(c["name"], c["upstream"]): c for c in load("compat.jsonl")}
    grid = []
    for name, _ in COMPAT:
        row = []
        for up in UPS:
            c = recs[(name, up)]
            if c["connect"] != "ok":
                row.append(("连接失败", "bad"))
            elif c["negotiated_version"] != "2026-07-28":
                row.append((f"降级到\n{c['negotiated_version']}", "deny"))
            else:
                extra = f"\n看到 {len(c['tools_seen'])} 个工具" if name == "risk-own-discover" else ""
                row.append(("2026-07-28" + extra, "ok"))
        grid.append(row)
    return grid


def draw(ax, title, xlabels, ylabels, grid, fs=16):
    ax.set_facecolor(BG)
    for i, row in enumerate(grid):
        for j, (txt, kind) in enumerate(row):
            ax.add_patch(plt.Rectangle((j, i), 0.94, 0.88, color=COLOR[kind]))
            ax.text(j + 0.47, i + 0.44, txt, ha="center", va="center", color=FG, fontsize=fs, linespacing=1.1)
    ax.set_xlim(0, len(xlabels))
    ax.set_ylim(len(grid), -0.05)
    ax.set_xticks([j + 0.47 for j in range(len(xlabels))], xlabels, color=FG, fontsize=15, linespacing=1.1)
    ax.xaxis.tick_top()
    ax.set_yticks([i + 0.44 for i in range(len(grid))], ylabels, color=FG, fontsize=15, linespacing=1.1)
    ax.tick_params(length=0)
    for sp in ax.spines.values():
        sp.set_visible(False)
    ax.set_title(title, color=FG, fontsize=19, pad=62, loc="left", weight="bold")


def mobile():
    fig, axes = plt.subplots(3, 1, figsize=(7.2, 12.8), facecolor=BG, gridspec_kw={"height_ratios": [4, 4, 6]})
    cols, grid = annotation_panel()
    draw(axes[0], "一、标注不可信：只读角色调写工具", [l for _, l in cols], [l for _, l in GWS], grid)
    labels, grid = spoof_panel()
    draw(axes[1], "二、伪造头：头写只读工具，body 删分支", labels, [l for _, l in GWS], grid, fs=15)
    draw(axes[2], "三、新客户端经过网关后协商到的版本", ["go-sdk 上游", "go-mcp 上游"], [l for _, l in COMPAT], compat_panel(), fs=15)
    fig.text(0.5, 0.975, "viewer 只读角色过 4 种网关：红 = 越权写入或连不上", ha="center", color=FG, fontsize=18, weight="bold")
    fig.text(0.5, 0.008, "绿 = 网关拦下或正常连上；黄 = 上游兜住或悄悄降级；数字是 HTTP 状态码", ha="center", color=DIM, fontsize=12)
    fig.subplots_adjust(left=0.27, right=0.98, top=0.855, bottom=0.03, hspace=0.62)
    fig.savefig(HERE / "chart-mobile.png", dpi=150, facecolor=BG)


def cover():
    # 2.35:1 头图；分享卡片从中间裁 1:1（383x383），文字都放在中间
    fig = plt.figure(figsize=(9, 3.83), dpi=100, facecolor=BG)
    fig.text(0.5, 0.72, "readOnlyHint", ha="center", color="#9ec2ff", fontsize=24, weight="bold")
    fig.text(0.5, 0.45, "不是权限", ha="center", color=FG, fontsize=40, weight="bold")
    fig.text(0.5, 0.18, "只读角色删了分支", ha="center", color="#e08a4f", fontsize=22, weight="bold")
    fig.savefig(HERE / "cover.png", facecolor=BG)


if __name__ == "__main__":
    mobile()
    cover()
