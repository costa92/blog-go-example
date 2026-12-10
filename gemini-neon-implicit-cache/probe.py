"""Gemini 4 Neon 隐式缓存命中实验，结果逐行写入 logs/probe.jsonl。

前缀是按路径排序拼接的 Go 标准库源码，开头放一个随机 nonce，保证每次运行都从冷缓存开始。
用法：python3 probe.py <case>，case 见 CASES。
"""
import json
import os
import pathlib
import subprocess
import sys
import time
import urllib.error
import urllib.request
import uuid

MODEL = "gemini-4-neon"
PRICE = {"in": 3.0, "out": 15.0, "cache_read": 0.15}  # 美元/百万 token，2026-12-08 核对官方价目页
GOROOT = pathlib.Path(subprocess.check_output(["go", "env", "GOROOT"], text=True).strip())
LOG = pathlib.Path(__file__).parent / "logs" / "probe.jsonl"
RUN = uuid.uuid4().hex[:8]  # 同一次运行的请求共用一个 run id


def go_source(chars):
    buf, n = [], 0
    for p in sorted((GOROOT / "src").rglob("*.go")):
        if "testdata" in p.parts or p.name.endswith("_test.go"):
            continue
        s = f"// FILE: {p.relative_to(GOROOT)}\n{p.read_text(errors='replace')}\n"
        buf.append(s)
        n += len(s)
        if n >= chars:
            break
    return "".join(buf)[:chars]


def call(system, user):
    url = f"https://generativelanguage.googleapis.com/v1beta/models/{MODEL}:generateContent"
    body = {
        "systemInstruction": {"parts": [{"text": system}]},
        "contents": [{"role": "user", "parts": [{"text": user}]}],
        "generationConfig": {"thinkingConfig": {"thinkingLevel": "low"}, "maxOutputTokens": 2048},
    }
    req = urllib.request.Request(url, data=json.dumps(body).encode(), headers={
        "content-type": "application/json", "x-goog-api-key": os.environ["GEMINI_API_KEY"]})
    t0 = time.time()
    try:
        with urllib.request.urlopen(req, timeout=600) as r:
            d = json.load(r)
    except urllib.error.HTTPError as e:
        return {"error": f"HTTP {e.code}: {e.read()[:300].decode(errors='replace')}"}
    u = d["usageMetadata"]
    inp, cached = u["promptTokenCount"], u.get("cachedContentTokenCount", 0)
    out = u.get("candidatesTokenCount", 0) + u.get("thoughtsTokenCount", 0)
    return {
        "latency_s": round(time.time() - t0, 2), "input_tokens": inp, "cached_tokens": cached,
        "uncached_tokens": inp - cached, "output_tokens": out, "model_version": d.get("modelVersion"),
        "input_usd": round(((inp - cached) * PRICE["in"] + cached * PRICE["cache_read"]) / 1e6, 5),
        "input_usd_no_cache": round(inp * PRICE["in"] / 1e6, 5),
        "usage": u,  # 完整 usageMetadata，留着核对是否有区分内存/SSD 的字段
    }


def log(case, step, r):
    r = {"run": RUN, "case": case, "step": step, "ts": time.strftime("%Y-%m-%dT%H:%M:%S%z"), **r}
    LOG.parent.mkdir(exist_ok=True)
    with LOG.open("a") as f:
        f.write(json.dumps(r, ensure_ascii=False) + "\n")
    print(json.dumps(r, ensure_ascii=False), flush=True)


QUESTIONS = [
    "上面代码里一共出现了几个以 FILE: 开头的文件头？只回答数字。",
    "上面第一个文件的路径是什么？只回答路径。",
    "上面代码里有没有 package main？只回答有或没有。",
    "上面最后一个文件的路径是什么？只回答路径。",
]


def doc(chars):
    return f"[run {uuid.uuid4()}]\n" + go_source(chars)


def case_stable(waits):
    """固定前缀，按间隔（秒）重复请求，只换最后的问题。"""
    system, d = "你是代码阅读助手。", doc(170_000)
    for i, w in enumerate([0, *waits]):
        time.sleep(w)
        log(sys.argv[1], f"t+{sum(waits[:i])}s", call(system, d + "\n\n" + QUESTIONS[i % len(QUESTIONS)]))


def case_ts_in_system(n=2):
    """把当前时间写进系统指令，其余与 stable 相同。"""
    d = doc(170_000)
    for i in range(n):
        system = f"你是代码阅读助手。当前时间：{time.strftime('%Y-%m-%d %H:%M:%S')}，请求号 {uuid.uuid4()}"
        log("ts_in_system", f"call{i + 1}", call(system, d + "\n\n" + QUESTIONS[i]))
        time.sleep(90)


def case_ts_in_tail(n=2):
    """同样的时间和请求号，放到用户消息末尾。"""
    system, d = "你是代码阅读助手。", doc(170_000)
    for i in range(n):
        tail = f"\n\n当前时间：{time.strftime('%Y-%m-%d %H:%M:%S')}，请求号 {uuid.uuid4()}\n{QUESTIONS[i]}"
        log("ts_in_tail", f"call{i + 1}", call(system, d + tail))
        time.sleep(90)


def case_small(n=2):
    """前缀不到 4,096 token。"""
    system, d = "你是代码阅读助手。", doc(9_000)
    for i in range(n):
        log("small", f"call{i + 1}", call(system, d + "\n\n" + QUESTIONS[i]))
        time.sleep(90)


def case_warm_gap(gap):
    """先请求到命中为止（最多 8 次，隔 90 秒），确认缓存已建立，再等 gap 秒请求一次。"""
    system, d = "你是代码阅读助手。", doc(170_000)
    for i in range(8):
        r = call(system, d + "\n\n" + QUESTIONS[i % len(QUESTIONS)])
        log(sys.argv[1], f"warm{i + 1}", r)
        if r.get("cached_tokens", 0) > 0:
            break
        time.sleep(90)
    else:
        return
    time.sleep(gap)
    log(sys.argv[1], f"probe+{gap}s", call(system, d + "\n\n" + QUESTIONS[0]))


CASES = {
    "stable": lambda: case_stable([5, 300, 1800]),
    "warmup": lambda: case_stable([30, 60, 120]),
    "longgap": lambda: case_stable([60, 3540, 7200, 10800, 19800, 5400]),  # 约 1m/1h/3h/6h/11.5h/13h
    "ts_in_system": case_ts_in_system,
    "ts_in_system4": lambda: case_ts_in_system(4),
    "ts_in_tail": case_ts_in_tail,
    "ts_in_tail3": lambda: case_ts_in_tail(3),
    "pair90": lambda: case_stable([90]),
    "pair300": lambda: case_stable([300]),
    "small": case_small,
    "small4": lambda: case_small(4),
    "warm1h": lambda: case_warm_gap(3600),
    "warm3h": lambda: case_warm_gap(10800),
    "warm6h": lambda: case_warm_gap(21600),
    "warm11h": lambda: case_warm_gap(41400),  # 11.5 小时，留在「创建起最长 12 小时」之内
}

if __name__ == "__main__":
    CASES[sys.argv[1]]()
