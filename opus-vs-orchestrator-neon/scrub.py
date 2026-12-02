"""把 logs/ 里的本机路径和用户名换成占位符，并删掉 agy 逐字流出的 text_delta。

python3 scrub.py <BENCH_WORK 的绝对路径> <本机用户名>

text_delta 会把路径切成碎片，没法替换，所以只删只含 text_delta 的 ACTIVE 事件；
其他事件里的 text_delta 字段去掉，事件本身保留（DONE 事件带着每步的耗时和 token）。
改完检查每次 Orchestrator 运行的 DONE agent_response 数仍等于 gen_models 数，不等就不写回。
"""
import glob
import json
import re
import sys


def main():
    work, user = sys.argv[1].rstrip("/"), sys.argv[2]
    flat = re.sub(r"[/_.]", "-", work)
    subs = [(re.escape(work), "/tmp/orchbench"), (re.escape(flat), "-tmp-orchbench"),
            # 截断在路径中间的碎片，比如 final_text 只留了末尾 1500 字
            (r"[\w./-]*" + re.escape(work[-16:]), "/tmp/orchbench"),
            (r"[\w./-]*/" + re.escape(work.rsplit("/", 1)[1]) + r"/(?=(?:orch|cc-opus|grade)-)", "/tmp/orchbench/"),
            (re.escape(f"/home/{user}"), "/home/user"), (rf"\b{re.escape(user)}\b", "user")]

    def clean(s):
        for p, r in subs:
            s = re.sub(p, r, s)
        return s

    rows = {(r["task"], r["run"]): r for r in map(json.loads, open("logs/runs.jsonl")) if r["arm"] == "orch"}
    out = {}
    for f in glob.glob("logs/raw/*/*.jsonl"):
        lines = []
        for line in open(f):
            try:
                e = json.loads(line)
            except json.JSONDecodeError:
                lines.append(clean(line))
                continue
            if e.get("type") == "rate_limit_event":
                # 额度用量和超额设置能看出账号类型，只留状态
                e["rate_limit_info"] = {"status": e.get("rate_limit_info", {}).get("status")}
                line = json.dumps(e, ensure_ascii=False) + "\n"
            s = e.get("step_update")
            if s and "text_delta" in s:
                if s.get("state") == "ACTIVE":
                    continue
                del s["text_delta"]
                line = json.dumps(e, ensure_ascii=False) + "\n"
            lines.append(clean(line))
        if "/orch/" in f:
            task, run = f.rsplit("/", 1)[1][:-len(".jsonl")].rsplit("-", 1)
            steps = [json.loads(l).get("step_update", {}) for l in lines if l.startswith("{")]
            done = sum(s.get("step_type") == "agent_response" and s.get("state") == "DONE" for s in steps)
            want = len(rows[(task, int(run))]["gen_models"])
            assert done == want, f"{f}: DONE {done} != gen_models {want}"
        out[f] = "".join(lines)
    out["logs/runs.jsonl"] = clean(open("logs/runs.jsonl").read())
    for f, s in out.items():
        open(f, "w").write(s)
    left = [f for f, s in out.items() if work in s or user in s]
    print("scrubbed", len(out), "files; still containing work dir or user:", left)


if __name__ == "__main__":
    main()
