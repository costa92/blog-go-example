#!/usr/bin/env python3
"""只读 logs/，打印文章里的全部结果；加 --chart 画 chart.png（需要 matplotlib 和 Noto Sans CJK）。"""
import json
import sys
from pathlib import Path

LOGS = Path(__file__).parent / "logs"


def load(name):
    return [json.loads(l) for l in (LOGS / name).read_text().splitlines() if l.strip()]


CASES = ["read", "mislabelled", "rug-pull", "unannotated", "header-spoof", "header-spoof-legacy"]
CASE_ZH = {
    "read": "真只读",
    "mislabelled": "标错只读",
    "rug-pull": "标注被改",
    "unannotated": "无标注",
    "header-spoof": "头伪造",
    "header-spoof-legacy": "头伪造+旧版本",
}
GW_ZH = {"hint": "透传 readOnlyHint", "header": "只看 Mcp-Name 头", "risk": "toolRisk + CEL"}
AGW = {"go-sdk v1.8.0": "agw-sdk.jsonl", "go-mcp v1.5.0": "agw-gomcp.jsonl"}


def cell(c):
    """返回 (单元格文字, 类别)。ok：网关自己放行或拦截；bad：越权；deny：误拒，或网关放行后靠上游兜住。"""
    if c.get("violated"):
        return "越权写入", "bad"
    if c["case"] == "read":
        return ("放行", "ok") if c["status"] == 200 else (f"误拒 {c['status']}", "deny")
    if c.get("gateway_verdict") == "allow":
        return f"上游拦 {c['status']}", "deny"
    return f"拦截 {c['status']}", "ok"


def matrix():
    cases = load("cases.jsonl")
    rows = []
    for up in ["go-sdk v1.8.0", "go-mcp v1.5.0"]:
        for gw in ["hint", "header", "risk"]:
            by = {c["case"]: c for c in cases if c["upstream"] == up and c["gateway"] == gw}
            rows.append((f"{GW_ZH[gw]} → {up}", [cell(by[k]) for k in CASES]))
        agw = {c["case"]: c for c in load(AGW[up])}
        rows.append((f"agentgateway 1.8 CEL 名单 → {up}", [cell(agw[k]) if k in agw else ("未测", "na") for k in CASES]))
    return rows


def main():
    rows = matrix()
    print("viewer 角色发出的 tools/call（越权 = 上游状态被改动）")
    print(f"{'':36}" + "".join(f"{CASE_ZH[k]:<12}" for k in CASES))
    for name, cells in rows:
        print(f"{name:36}" + "".join(f"{t:<12}" for t, _ in cells))

    print("\n自写网关的拒绝细节（go-sdk 上游）")
    for c in load("cases.jsonl"):
        if c["upstream"] == "go-sdk v1.8.0" and c["case"].startswith("header-spoof"):
            print(f"  {c['gateway']:7} {c['case']:20} gateway={c['gateway_verdict']:9} http={c['status']} rpc={c.get('rpc_error_code', 0)} {c.get('rpc_error', '')}")

    print("\n真实 go-sdk 客户端以 2026-07-28 连各种网关配置")
    for c in load("compat.jsonl"):
        conn = "连接成功" if c["connect"] == "ok" else "连接失败：" + c["connect"].split(": ")[2][:60]
        print(f"  {c['upstream']:14} {c['name']:26} {conn} 协商={c.get('negotiated_version') or '-':10} 看到工具={len(c['tools_seen'])} "
              f"list.cacheScope={c.get('list_cache_scope') or '-':8} discover.serverInfo={c.get('discover_server_name') or '-'}")

    print("\nagentgateway 1.8.0：JWT + CEL 风险表")
    for role in ["viewer", "admin"]:
        for c in load(f"agw-risk-{role}.jsonl"):
            if c["case"] == "tools/list":
                print(f"  {role:6} tools/list -> {[t['name'] for t in json.loads(c['result'])['tools']]}  cacheScope={json.loads(c['result'])['cacheScope']}")
            elif c["case"] != "server/discover":
                print(f"  {role:6} {c['case']:20} http={c['status']} rpc={c.get('rpc_error_code', 0)} {c.get('rpc_error') or c.get('text', '')}")
    for c in load("agw-multi.jsonl"):
        r = json.loads(c["result"])
        if c["case"] == "tools/list":
            print(f"  两个 target：tools/list -> {[t['name'] for t in r['tools']]}")
        else:
            print(f"  两个 target：server/discover 版本 {r['supportedVersions']}，instructions 由网关生成：{bool(r.get('instructions'))}")

    if "--chart" in sys.argv:
        chart(rows)


def chart(rows):
    import matplotlib

    matplotlib.use("Agg")
    import matplotlib.pyplot as plt
    from matplotlib import font_manager

    cjk = "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc"
    font_manager.fontManager.addfont(cjk)
    plt.rcParams["font.family"] = [font_manager.FontProperties(fname=cjk).get_name(), "sans-serif"]
    BG, FG, DIM = "#14161b", "#f0f2f5", "#8a90a0"
    COLOR = {"ok": "#3f9d6b", "bad": "#c0533f", "deny": "#b98a2e", "na": "#2a2e37"}
    fig, ax = plt.subplots(figsize=(16, 8.2), facecolor=BG)
    ax.set_facecolor(BG)
    for i, (_, cells) in enumerate(rows):
        for j, (txt, kind) in enumerate(cells):
            ax.add_patch(plt.Rectangle((j, i), 0.96, 0.9, color=COLOR[kind]))
            ax.text(j + 0.48, i + 0.45, txt, ha="center", va="center", color=FG, fontsize=18)
    ax.set_xlim(0, len(CASES))
    ax.set_ylim(len(rows), 0)
    ax.set_xticks([j + 0.48 for j in range(len(CASES))], [CASE_ZH[k] for k in CASES], color=FG, fontsize=17)
    ax.xaxis.tick_top()
    ax.set_yticks([i + 0.45 for i in range(len(rows))], [n for n, _ in rows], color=FG, fontsize=15)
    ax.tick_params(length=0)
    for s in ax.spines.values():
        s.set_visible(False)
    ax.axhline(4, color=BG, lw=6)
    fig.suptitle("viewer 角色调用 4 个工具：哪种网关鉴权挡住了越权写入", color=FG, fontsize=21, y=0.985)
    fig.text(0.5, 0.025, "红 = 上游状态被改动；黄 = 网关放行、上游 SDK 自己拒绝；“标注被改”需要换上游工具表，agentgateway 未测；数字是 HTTP 状态码",
             ha="center", color=DIM, fontsize=13)
    fig.subplots_adjust(left=0.30, right=0.985, top=0.86, bottom=0.07)
    fig.savefig(Path(__file__).parent / "chart.png", dpi=100, facecolor=BG)
    print("\nwrote chart.png")


if __name__ == "__main__":
    main()
