"""把 ~/.codex/sessions 下的会话日志抽成 events.csv：每个 token_count 事件一行，只留数字，不碰对话内容。"""
import csv
import glob
import json
import os

FIELDS = ["input_tokens", "cached_input_tokens", "output_tokens", "total_tokens"]
HEADER = ["ts", "session", "model", "plan", "d_input", "d_cached", "d_output", "d_total",
          "h5_pct", "h5_reset", "wk_pct", "wk_reset"]


def window(rl, minutes):
    for k in ("primary", "secondary"):
        w = rl.get(k)
        if w and w.get("window_minutes") == minutes:
            return [w["used_percent"], w["resets_at"]]
    return ["", ""]


def events(path):
    model, prev = "", None
    for line in open(path, errors="ignore"):
        if '"turn_context"' in line[:200]:
            model = json.loads(line)["payload"].get("model") or model
            continue
        if '"token_count"' not in line:
            continue
        d = json.loads(line)
        p = d.get("payload", {})
        if p.get("type") != "token_count":
            continue
        rl = p.get("rate_limits") or {}
        tot = (p.get("info") or {}).get("total_token_usage")
        delta = [0] * len(FIELDS)
        if tot:
            cur = [tot.get(k, 0) for k in FIELDS]
            # total_token_usage 是会话内累计值；同一快照会重复写，累计值变小说明会话被重置
            if cur != prev:
                grew = prev and all(c >= q for c, q in zip(cur, prev))
                delta = [c - q for c, q in zip(cur, prev)] if grew else cur
            prev = cur
        yield [d["timestamp"], model, rl.get("plan_type") or "", *delta, *window(rl, 300), *window(rl, 10080)]


def main():
    root = os.path.expanduser(os.environ.get("CODEX_SESSIONS", "~/.codex/sessions"))
    files = sorted(glob.glob(os.path.join(root, "**", "*.jsonl"), recursive=True))
    with open("events.csv", "w", newline="") as f:
        w = csv.writer(f)
        w.writerow(HEADER)
        n = 0
        for i, path in enumerate(files):
            for ts, *rest in events(path):
                w.writerow([ts, i, *rest])
                n += 1
    print(f"{len(files)} 个会话文件，{n} 个事件 -> events.csv")


if __name__ == "__main__":
    main()
