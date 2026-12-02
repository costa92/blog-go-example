"""让 agent 在空 Go 模块里做上一篇的 10 道题，再用同一套隐藏测试判分。

python3 run.py <arm> [--runs N] [--jobs N] [--tasks a,b]

arm：
  orch      agy + Orchestrator (Neon)   gemini-pro-orchestrator-neon
  cc-opus   Claude Code + Opus 5.5      claude-opus-5-5 --effort high

每次运行写一行到 logs/runs.jsonl（服务端报错写 logs/errors.jsonl），原始事件流存 logs/raw/<arm>/<task>-<run>.jsonl。
已有的 (task, arm, run) 跳过，可中断续跑。
"""
import argparse
import collections
import concurrent.futures as cf
import glob
import json
import os
import re
import shutil
import sqlite3
import subprocess
import tempfile
import threading
import time

HERE = os.path.dirname(os.path.abspath(__file__))
TASKS = os.path.join(HERE, "..", "gemini-neon-vs-opus-55", "coding")
WORK = os.environ.get("BENCH_WORK") or tempfile.mkdtemp(prefix="orchbench-")
GOMOD = "module solution\n\ngo 1.27\n"
TIMEOUT = 2400

OLD_TAIL = "Return the complete file in a single ```go code block and nothing else."
NEW_TAIL = """Work in the current directory, which already contains `go.mod` (module `solution`, go 1.27). \
Put your implementation in `solution.go`. You may write your own tests and run `go test`; \
the grader deletes every `*_test.go` file and then runs its own hidden tests with `go test -race`. \
Do not ask questions; finish when you are confident the implementation is correct."""

# agy 用空 HOME：不加载本机的 GEMINI.md、插件和自定义 agent，登录不受影响
AGY_HOME = os.path.join(WORK, "agy-home")
AGY = {"orch": "gemini-pro-orchestrator-neon"}


def prompt_of(task):
    p = open(os.path.join(TASKS, task, "prompt.md")).read()
    assert OLD_TAIL in p, task
    return p.replace(OLD_TAIL, NEW_TAIL)


def env_for(arm):
    e = dict(os.environ, GOCACHE=os.path.join(WORK, "gocache"), GOTOOLCHAIN="local")
    if arm in AGY:
        e["HOME"] = AGY_HOME
    return e


def cmd_for(arm, prompt):
    if arm in AGY:
        return ["agy", "-p", prompt, "--model", AGY[arm], "--dangerously-skip-permissions",
                "--output-format", "stream-json", "--print-timeout", f"{TIMEOUT}s"]
    return ["claude", "-p", prompt, "--model", "claude-opus-5-5", "--effort", "high",
            "--setting-sources", "", "--strict-mcp-config", "--disable-slash-commands",
            "--no-session-persistence", "--dangerously-skip-permissions",
            "--output-format", "stream-json", "--verbose"]


def summarize_agy(events):
    tools, convs, usage = collections.Counter(), set(), collections.Counter()
    result, cid = {}, None
    for e in events:
        if e.get("event") == "init":
            cid = e["conversation_id"]
        if e.get("event") == "result":
            result = e["result"]
        s = e.get("step_update")
        if not s:
            continue
        convs.add(s.get("conversation_id"))
        if s.get("state") == "DONE" and s.get("usage"):
            for k, v in s["usage"].items():
                usage[k] += v
        if s.get("step_type") == "tool" and s.get("state") == "ACTIVE" and s.get("tool_name"):
            tools[s["tool_name"]] += 1
    ru = result.get("usage", {})
    return {"status": result.get("status"), "reported_s": result.get("duration_seconds"),
            "input_tokens": ru.get("input_tokens"), "output_tokens": ru.get("output_tokens"),
            "thinking_tokens": ru.get("thinking_tokens"), "cache_read_tokens": ru.get("cache_read_tokens"),
            "step_usage_sum": dict(usage), "conversations": len(convs - {None}), "tools": dict(tools),
            "conversation_id": cid, "gen_models": gen_models(cid) if cid else [],
            "final_text": (result.get("response") or "")[-1500:]}


def gen_models(conversation_id):
    """Orchestrator 不在事件流里标出派活；对话库 gen_metadata 每次生成记着用的模型，取实际响应的模型字段（protobuf 字段 19）。"""
    db = os.path.join(AGY_HOME, ".gemini", "antigravity-cli", "conversations", f"{conversation_id}.db")
    if not os.path.exists(db):
        return []
    c = sqlite3.connect(db)
    try:
        out = []
        for (d,) in c.execute("select data from gen_metadata order by idx"):
            m = re.search(rb"\x9a\x01.((?:gemini|claude)-[a-z0-9.-]+)", d, re.S)
            out.append(m.group(1).decode() if m else "?")
        return out
    finally:
        c.close()


def summarize_claude(events):
    tools, subagents = collections.Counter(), 0
    result = {}
    for e in events:
        if e.get("type") == "result":
            result = e
        if e.get("type") == "assistant":
            for c in e["message"].get("content", []):
                if c.get("type") == "tool_use":
                    tools[c["name"]] += 1
                    subagents += c["name"] in ("Agent", "Task")
    u = result.get("usage", {})
    return {"status": result.get("subtype"), "reported_s": (result.get("duration_ms") or 0) / 1000,
            "api_s": (result.get("duration_api_ms") or 0) / 1000, "num_turns": result.get("num_turns"),
            "input_tokens": u.get("input_tokens", 0) + u.get("cache_creation_input_tokens", 0)
            + u.get("cache_read_input_tokens", 0),
            "output_tokens": u.get("output_tokens"), "cache_read_tokens": u.get("cache_read_input_tokens"),
            "cost_usd": result.get("total_cost_usd"), "model_usage": result.get("modelUsage"),
            "tools": dict(tools), "final_text": (result.get("result") or "")[-1500:]}


def tests_of(task):
    src = open(os.path.join(TASKS, task, "solution_test.go")).read()
    return re.findall(r"^func (Test\w+)\(t \*testing\.T\)", src, re.M)


def grade(task, wd):
    """非测试 .go 文件 + 隐藏测试放进新目录，go test -race -count=3，同一个测试三遍都过才算过。"""
    names = tests_of(task)
    srcs = [f for f in glob.glob(os.path.join(wd, "*.go")) if not f.endswith("_test.go")]
    res = {"tests": len(names), "files": sorted(os.path.basename(f) for f in srcs)}
    if not srcs:
        return {**res, "passed": 0, "grade": "no_code"}
    d = tempfile.mkdtemp(prefix="grade-", dir=WORK)
    try:
        open(os.path.join(d, "go.mod"), "w").write(GOMOD)
        for f in srcs:
            shutil.copy(f, d)
        shutil.copy(os.path.join(TASKS, task, "solution_test.go"), d)
        env = env_for("grade")
        p = subprocess.run(["go", "test", "-race", "-count=3", "-json", "-timeout", "300s", "."],
                           cwd=d, capture_output=True, text=True, env=env)
        fails, seen = collections.Counter(), collections.Counter()
        for line in p.stdout.splitlines():
            try:
                e = json.loads(line)
            except json.JSONDecodeError:
                continue
            t = e.get("Test", "")
            if t in names and e.get("Action") in ("pass", "fail"):
                seen[t] += 1
                fails[t] += e["Action"] == "fail"
        passed = [t for t in names if seen[t] == 3 and fails[t] == 0]
        if seen and any(seen[t] < 3 for t in names):
            passed = [t for t in names if subprocess.run(
                ["go", "test", "-race", "-count=3", "-timeout", "60s", "-run", f"^{t}$", "."],
                cwd=d, capture_output=True, env=env).returncode == 0]
        g = "ok" if len(passed) == len(names) else ("build_fail" if not seen else "partial")
        return {**res, "passed": len(passed), "failed_tests": [t for t in names if t not in passed], "grade": g,
                "stderr": (p.stdout + p.stderr)[-600:] if not seen else ""}
    finally:
        shutil.rmtree(d)


def one(task, arm, run, raw_dir):
    wd = tempfile.mkdtemp(prefix=f"{arm}-{task}-{run}-", dir=WORK)
    open(os.path.join(wd, "go.mod"), "w").write(GOMOD)
    t0 = time.time()
    try:
        p = subprocess.run(cmd_for(arm, prompt_of(task)), cwd=wd, env=env_for(arm), capture_output=True,
                           text=True, timeout=TIMEOUT + 120, stdin=subprocess.DEVNULL)
        out, err, code = p.stdout, p.stderr, p.returncode
    except subprocess.TimeoutExpired as e:
        out, err, code = (e.stdout or b"").decode(errors="replace"), "timeout", -1
    wall = time.time() - t0
    open(os.path.join(raw_dir, f"{task}-{run}.jsonl"), "w").write(out)
    events = []
    for line in out.splitlines():
        try:
            events.append(json.loads(line))
        except json.JSONDecodeError:
            pass
    s = summarize_agy(events) if arm in AGY else summarize_claude(events)
    r = {"task": task, "arm": arm, "run": run, "wall_s": round(wall, 1), "exit": code,
         "stderr": err[-400:] if code else "", **s, **grade(task, wd)}
    return r


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("arm", choices=["orch", "cc-opus"])
    ap.add_argument("--runs", type=int, default=1)
    ap.add_argument("--jobs", type=int, default=2)
    ap.add_argument("--tasks")
    a = ap.parse_args()
    os.makedirs(AGY_HOME, exist_ok=True)
    raw_dir = os.path.join(HERE, "logs", "raw", a.arm)
    os.makedirs(raw_dir, exist_ok=True)
    path = os.path.join(HERE, "logs", "runs.jsonl")
    done = set()
    if os.path.exists(path):
        done = {(r["task"], r["arm"], r["run"]) for r in map(json.loads, open(path))}
    tasks = a.tasks.split(",") if a.tasks else sorted(os.listdir(TASKS))
    tasks = [t for t in tasks if os.path.isfile(os.path.join(TASKS, t, "prompt.md"))]
    jobs = [(t, a.arm, k) for k in range(a.runs) for t in tasks if (t, a.arm, k) not in done]
    print(f"{len(jobs)} runs, work dir {WORK}", flush=True)
    lock = threading.Lock()

    def go(job):
        r = one(*job, raw_dir)
        if r.get("status") == "ERROR":
            # 配额 429 之类的服务端错误不是答题结果：另记一份，不进判分，下次重跑
            with lock, open(os.path.join(HERE, "logs", "errors.jsonl"), "a") as f:
                f.write(json.dumps({k: r[k] for k in ("task", "arm", "run", "wall_s", "stderr")}, ensure_ascii=False) + "\n")
            print(f"{r['task']:12} {r['arm']:9} {r['run']} SERVICE ERROR {r['stderr'][-160:]}", flush=True)
            return
        with lock, open(path, "a") as f:
            f.write(json.dumps(r, ensure_ascii=False) + "\n")
        print(f"{r['task']:12} {r['arm']:9} {r['run']} {r['wall_s']:7.1f}s {r['passed']}/{r['tests']} "
              f"{r['grade']} tools={sum(r['tools'].values())}", flush=True)

    with cf.ThreadPoolExecutor(a.jobs) as ex:
        list(ex.map(go, jobs))


if __name__ == "__main__":
    main()
