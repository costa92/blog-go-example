"""旁证：用 agy（Antigravity CLI）的多轮对话看隔数小时后 cache_read_tokens 是否归零。

agy 的 usage 字段口径没有文档，结果只作参考，不能和 API 实验并列。
用法：python3 agy_probe.py <gap 秒>，先在新对话里连问 3 轮预热，再隔 gap 秒续问一轮。
"""
import json
import pathlib
import subprocess
import sys
import time

LOG = pathlib.Path(__file__).parent / "logs" / "agy.jsonl"
MODEL = "gemini-4-neon-low"


def ask(prompt, conv=None):
    cmd = ["agy", "-p", prompt, "--model", MODEL, "--output-format", "json"]
    if conv:
        cmd += ["--conversation", conv]
    return json.loads(subprocess.run(cmd, capture_output=True, text=True, timeout=300).stdout)


def log(gap, step, d):
    r = {"gap": gap, "step": step, "ts": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
         "conversation": d["conversation_id"][:8], **d["usage"]}
    LOG.parent.mkdir(exist_ok=True)
    with LOG.open("a") as f:
        f.write(json.dumps(r) + "\n")
    print(json.dumps(r), flush=True)


gap = int(sys.argv[1])
d = ask("只回答 ok1")
conv = d["conversation_id"]
log(gap, "turn1", d)
for i in (2, 3):
    time.sleep(30)
    log(gap, f"turn{i}", ask(f"只回答 ok{i}", conv))
time.sleep(gap)
log(gap, f"probe+{gap}s", ask("只回答 ok4", conv))
