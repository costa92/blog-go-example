"""本地配额监控：读 Codex 会话日志里最新的周窗口快照，给出配速判断和分流建议。

python3 quota.py [--now 2026-11-11T12:00:00+08:00]   当前（或指定时刻）状态
python3 quota.py --replay                             用 events.csv 回放历史，比较几条报警规则
"""
import bisect
import glob
import json
import os
import sys
import time
from datetime import datetime

WEEK = 7 * 86400
DAY = 86400

# 报警规则候选。s.used 已用百分比，s.pace 匀速使用此刻应到的百分比，
# s.burn 近 24 小时涨的点数，s.left 距重置的天数
RULES = {
    "超配速线 15 点": lambda s: s.used - s.pace >= 15,
    "超配速线 30 点": lambda s: s.used - s.pace >= 30,
    "按近 24 小时速度撑不到重置": lambda s: s.used + s.burn * s.left >= 100,
    "已用过半且撑不到重置": lambda s: s.used >= 50 and s.used + s.burn * s.left >= 100,
}

# 自上而下第一条命中的生效
POLICY = [
    ("余量不足 10%", lambda s: s.used >= 90, "后台任务全部改走备用模型，Codex 只留给交互任务"),
    ("超配速线 30 点", RULES["超配速线 30 点"], "新开的后台任务改走备用模型"),
    ("配速正常", lambda s: True, "照常使用"),
]


class State:
    def __init__(self, used, now, reset, burn):
        self.used, self.burn = used, burn
        self.left = (reset - now) / DAY
        self.pace = max(0.0, min(100.0, 100 * (now - (reset - WEEK)) / WEEK))


def states(points, reset):
    """points: 同一个周窗口内按时间排序的 (时间, 已用百分比)。逐点算出 State。"""
    ts = [t for t, _ in points]
    for t, used in points:
        day_ago = points[bisect.bisect_left(ts, t - DAY)][1]
        yield t, State(used, t, reset, used - day_ago)


def snapshots(since):
    """最近改动过的会话文件里的周窗口快照：(时间, 已用百分比, 重置时刻)。"""
    root = os.path.expanduser(os.environ.get("CODEX_SESSIONS", "~/.codex/sessions"))
    out = []
    for path in glob.glob(os.path.join(root, "**", "*.jsonl"), recursive=True):
        if os.path.getmtime(path) < since:
            continue
        for line in open(path, errors="ignore"):
            if '"rate_limits"' not in line:
                continue
            d = json.loads(line)
            rl = d.get("payload", {}).get("rate_limits") or {}
            for k in ("primary", "secondary"):
                w = rl.get(k)
                if w and w.get("window_minutes") == 10080:
                    t = datetime.fromisoformat(d["timestamp"].replace("Z", "+00:00")).timestamp()
                    out.append((t, w["used_percent"], w["resets_at"]))
    return sorted(out)


def status(now):
    snaps = [s for s in snapshots(now - 2 * WEEK) if s[0] <= now]
    if not snaps:
        sys.exit("最近没有配额快照：跑一次 codex 再试")
    t, used, reset = snaps[-1]
    if reset <= now:
        sys.exit(f"上一个周窗口已在 {datetime.fromtimestamp(reset):%m-%d %H:%M} 重置，跑一次 codex 才有新快照")
    window = [(ts, u) for ts, u, r in snaps if abs(r - reset) < 600]
    s = State(used, now, reset, used - window[bisect.bisect_left([p[0] for p in window], t - DAY)][1])
    print(f"周窗口已用 {used:.0f}%，配速线 {s.pace:.0f}%，{s.left * 24:.0f} 小时后重置")
    print(f"近 24 小时涨了 {s.burn:.0f} 点，照这个速度到重置时是 {used + s.burn * s.left:.0f}%")
    print(f"快照来自 {(now - t) / 60:.0f} 分钟前：这之后在别处（其他设备、云端任务、ChatGPT）的消耗看不到")
    name, action = next((n, a) for n, hit, a in POLICY if hit(s))
    print(f"判断：{name} -> {action}")


def replay():
    from report import load, weekly_windows

    wins = {k: rs for k, rs in weekly_windows(load()).items() if len(rs) >= 100 and rs[0]["plan"] != "free"}
    hits = {k for k, rs in wins.items() if max(r["wk_pct"] for r in rs) >= 90}
    print(f"{len(wins)} 个周窗口，其中 {len(hits)} 个用到 90% 以上")
    for name, rule in RULES.items():
        fired, leads = set(), []
        for reset, rs in wins.items():
            alarm = next((t for t, s in states([(r["t"], r["wk_pct"]) for r in rs], reset) if rule(s)), None)
            if alarm is None:
                continue
            fired.add(reset)
            if reset in hits:
                leads.append((next(r["t"] for r in rs if r["wk_pct"] >= 90) - alarm) / 3600)
        print(f"{name}：报警 {len(fired)} 个窗口，抓到 {len(fired & hits)}/{len(hits)}，"
              f"误报 {len(fired - hits)}，提前量 {min(leads):.0f}~{max(leads):.0f} 小时")


if __name__ == "__main__":
    if "--replay" in sys.argv:
        replay()
    else:
        at = sys.argv[sys.argv.index("--now") + 1] if "--now" in sys.argv else None
        status(datetime.fromisoformat(at).timestamp() if at else time.time())
