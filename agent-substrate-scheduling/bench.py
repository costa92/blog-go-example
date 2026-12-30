#!/usr/bin/env python3
"""在同一个 kind 集群里比较“新建 Pod”和“恢复 actor”，只用标准库。

用法：python3 bench.py {pod|resume|size|full|multiplex} [--n N] [--out FILE]
每次测量写一行 JSON。需要 KUBECONFIG 指向实验集群，
PATH 里有 kubectl 和 kubectl-ate，并已 kubectl apply -f client.yaml。
"""
import argparse
import concurrent.futures as cf
import contextlib
import http.client
import json
import pathlib
import re
import socket
import subprocess
import threading
import time

NS = "agent-demo"
HERE = pathlib.Path(__file__).parent


def ate(*args):
    p = subprocess.run(["kubectl", "ate", *args], capture_output=True, text=True)
    if p.returncode:
        raise RuntimeError(f"kubectl ate {' '.join(args)}: {p.stderr.strip()}")
    return p.stdout


def create(name):
    ate("create", "actor", name, "-a", NS, "--template", "agent")


def suspend(name, mode="async"):
    ate("suspend", "actor", name, "-a", NS, "--mode", mode)


def delete(name):
    # 只有挂起的 actor 才能删除。
    with contextlib.suppress(RuntimeError):
        suspend(name)
    ate("delete", "actor", name, "-a", NS)


def actor(name):
    return json.loads(ate("get", "actor", name, "-a", NS, "-o", "json"))


def worker_pod(name):
    return actor(name)["status"].get("workerAssignment", {}).get("workerPod", "")


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def call(name, method, path):
    """在集群内用 curl 经路由访问 actor，返回 (状态码, 正文, 响应头文本, 毫秒)。

    时间取 curl 自己的 time_total：每次新建 mTLS 连接，不含 kubectl exec 的开销。
    """
    cert = "/run/router-client/credential-bundle.pem"
    p = subprocess.run(
        ["kubectl", "-n", "ate-system", "exec", "bench-client", "--", "curl", "-sS", "-i", "-X", method,
         "--max-time", "60", "--cacert", "/run/router-client/router-ca.pem", "--cert", cert, "--key", cert,
         "-H", f"ate-target-actor: {NS}/{name}", "-w", "\n%{http_code} %{time_total}",
         f"https://atenet-router.ate-system.svc{path}"], capture_output=True, text=True)
    if p.returncode:
        raise RuntimeError(f"{method} {path}: {p.stderr.strip()}")
    out, _, tail = p.stdout.rpartition("\n")
    headers, _, body = out.replace("\r\n", "\n").partition("\n\n")
    status, seconds = tail.split()
    return int(status), body.strip(), headers, float(seconds) * 1000


def ok(name, method, path):
    status, body, headers, ms = call(name, method, path)
    if status != 200:
        raise RuntimeError(f"{method} {path}: {status} {body}")
    return body, headers, ms


def sum_ms(headers):
    return float(re.search(r"(?im)^x-sum-ms:\s*(\S+)", headers).group(1))


def bench_pod(n, emit):
    """从提交 Pod 到 watch 看见容器 Running。

    镜像已在节点上，用普通 runc 容器，不等应用应答，所以是对 Pod 有利的下限。
    """
    image = (HERE / ".workload-image").read_text().strip()
    port = free_port()
    p = subprocess.Popen(["kubectl", "proxy", f"--port={port}"], stdout=subprocess.DEVNULL)
    base = f"/api/v1/namespaces/{NS}/pods"

    def api(method, path, body=None):
        c = http.client.HTTPConnection("127.0.0.1", port, timeout=60)
        c.request(method, path, json.dumps(body) if body else None, {"Content-Type": "application/json"})
        r = c.getresponse()
        if r.status >= 300:
            raise RuntimeError(f"{method} {path}: {r.status} {r.read()[:300]}")
        return r

    try:
        time.sleep(1)
        for i in range(n + 1):  # 第 0 次用来预热镜像，不计入
            name = f"cold-{i}"
            watch = api("GET", f"{base}?watch=1&fieldSelector=metadata.name={name}")
            t = time.perf_counter()
            api("POST", base, {"metadata": {"name": name}, "spec": {
                "terminationGracePeriodSeconds": 0,
                "containers": [{"name": "agent", "image": image,
                                "resources": {"requests": {"cpu": "10m", "memory": "64Mi"}}}]}}).read()
            scheduled = None
            while True:
                status = json.loads(watch.readline())["object"]["status"]
                ms = (time.perf_counter() - t) * 1000
                if scheduled is None and any(c["type"] == "PodScheduled" and c["status"] == "True"
                                             for c in status.get("conditions", [])):
                    scheduled = ms
                if any("running" in c["state"] for c in status.get("containerStatuses", [])):
                    break
            if i:
                emit(kind="pod", i=i, scheduled_ms=round(scheduled, 1), ms=round(ms, 1))
            api("DELETE", f"{base}/{name}").read()
            time.sleep(1)
    finally:
        p.terminate()


def bench_resume(n, emit):
    """挂起后直接发业务请求，由路由触发恢复；随后立刻再发一次作为已运行的对照。"""
    x = "resume-1"
    create(x)
    try:
        ok(x, "POST", "/step")
        count = 1
        for i in range(1, n + 1):
            suspend(x)
            time.sleep(0.5)
            body, _, cold = ok(x, "POST", "/step")
            _, _, warm = ok(x, "POST", "/step")
            count += 2
            if int(body) != count - 1:
                raise RuntimeError(f"计数不连续：{body}，期望 {count - 1}")
            emit(kind="resume", i=i, ms=round(cold, 1), warm_ms=round(warm, 1))
    finally:
        delete(x)


def bench_size(n, emit):
    """改变进程里的随机数据量，测挂起、恢复后首个应答，以及读完整段数据的时间。

    suspend_ms 是命令行总耗时，含约 0.1 秒的进程启动和连接开销。
    """
    for mb in (0, 64, 256, 512):
        x = f"size-{mb}"
        create(x)
        try:
            want, _, _ = ok(x, "POST", f"/alloc?mb={mb}")
            for i in range(1, n + 1):
                t = time.perf_counter()
                suspend(x)
                suspend_ms = (time.perf_counter() - t) * 1000
                time.sleep(0.5)
                _, _, first = ok(x, "POST", "/step")
                got, headers, _ = ok(x, "GET", "/sum")
                _, again, _ = ok(x, "GET", "/sum")
                if got != want:
                    raise RuntimeError(f"校验和变了：{got} != {want}")
                emit(kind="size", mb=mb, i=i, suspend_ms=round(suspend_ms, 1), ms=round(first, 1),
                     sum_ms=sum_ms(headers), sum_again_ms=sum_ms(again))
        finally:
            delete(x)


def bench_full(n, emit):
    """3 个 worker 都被占住时请求第 4 个 actor：一直没有空位，或 2 秒后腾出一个。"""
    names = [f"full-{i}" for i in range(4)]
    for x in names:
        create(x)
    try:
        for i in range(1, n + 1):
            for x in names[:3]:
                ok(x, "POST", "/step")
            status, body, _, ms = call(names[3], "POST", "/step")
            emit(kind="full", case="never", i=i, status=status, ms=round(ms, 1), body=body[:120])
            timer = threading.Timer(2, suspend, (names[0],))
            timer.start()
            status, body, _, ms = call(names[3], "POST", "/step")
            timer.join()
            emit(kind="full", case="freed_after_2s", i=i, status=status, ms=round(ms, 1), body=body[:120])
            suspend(names[3])
    finally:
        for x in names:
            delete(x)


def bench_multiplex(n, emit, actors=30, clients=3):
    """30 个 actor 轮流使用 3 个 worker，检查状态连续，并记录落到哪个 worker。"""
    names = [f"mux-{i:02d}" for i in range(actors)]
    for x in names:
        create(x)

    def turn(x, r):
        status, body, _, ms = call(x, "POST", "/step")
        pod = ""
        if status == 200:
            pod = worker_pod(x)
            suspend(x)
        emit(kind="multiplex", round=r, actor=x, status=status, count=body[:60], want=r,
             ms=round(ms, 1), worker=pod[-5:])

    try:
        for r in range(1, n + 1):
            with cf.ThreadPoolExecutor(clients) as ex:
                list(ex.map(lambda x: turn(x, r), names))
    finally:
        for x in names:
            delete(x)


def main():
    ap = argparse.ArgumentParser()
    benches = {k[6:]: v for k, v in globals().items() if k.startswith("bench_")}
    ap.add_argument("bench", choices=benches)
    ap.add_argument("--n", type=int, default=30)
    ap.add_argument("--out")
    a = ap.parse_args()
    rows, lock = [], threading.Lock()

    def emit(**row):
        with lock:
            rows.append(row)
            print(json.dumps(row, ensure_ascii=False), flush=True)

    benches[a.bench](a.n, emit)
    if a.out:
        pathlib.Path(a.out).write_text("".join(json.dumps(r, ensure_ascii=False) + "\n" for r in rows))


if __name__ == "__main__":
    main()
