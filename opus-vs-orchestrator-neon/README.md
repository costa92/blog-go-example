# Orchestrator (Neon) 与 Claude Code + Opus 5.5 high：同一组 Go 题交给 agent 做

配套文章：[Orchestrator (Neon) 对 Claude Code + Opus 5.5 实测](https://costalong.com/2026/12/02/orchestrator-neon-vs-opus-5-5/)。

题目沿用上一篇 [gemini-neon-vs-opus-55](../gemini-neon-vs-opus-55/) 的 10 道 Go 题（题面、隐藏测试、参考实现都在那个目录，这里不复制）。区别是这次不再单次调用模型，而是把题交给 agent：给一个只有 `go.mod` 的空目录，让它自己写 `solution.go`、自己写测试、自己跑，结束后由判分脚本删掉它所有的 `*_test.go`，换上隐藏测试跑 `go test -race -count=3`。

| 组 | 框架 | 模型 |
|---|---|---|
| `orch` | Antigravity CLI（agy）1.5.20，`-p` 无头模式 | `gemini-pro-orchestrator-neon`，即 Orchestrator (Neon)：Gemini 4 Neon 规划，执行受阻时接回；Gemini 4 Hydrogen 执行 |
| `cc-opus` | Claude Code 2.1.333，`-p` 无头模式 | `claude-opus-5-5`，`--effort high` |

这是教学用的复现脚本，题目是自己出的，每题每组只跑 3 轮，不是 agent 基准。

## 文件

| 文件 | 作用 |
|---|---|
| `run.py` | `python3 run.py <orch\|cc-opus> [--runs N] [--jobs N] [--tasks a,b]`：建空模块、调 agent、判分，结果追加到 `logs/runs.jsonl`，原始事件流存 `logs/raw/<组>/<题>-<轮>.jsonl`；已有的 (题, 组, 轮) 跳过 |
| `report.py` | 只读 `logs/`，打印文章里的汇总、分工和耗时拆分；parmap、toposort 的过程细节、单次耗时和时间线要看 `logs/raw/` 的事件流，配额读数是手工记录 |
| `chart.py` | 从 `logs/` 画 `chart.png` |
| `scrub.py` | 发布日志前替换本机路径和用户名、删掉 agy 的 `text_delta`，并校验 Orchestrator 的步骤数没被删错 |
| `logs/runs.jsonl` | 每次运行一行：耗时、token、工具调用次数、Orchestrator 每次生成用的模型、判分结果、agent 最后一段回复 |
| `logs/raw/` | 两个 CLI 的 `stream-json` 原始输出 |

## 运行

数据来自 2026-12-02，Go 1.27.4。

```bash
cd opus-vs-orchestrator-neon
export BENCH_WORK=/tmp/orchbench          # agent 的工作目录、空 HOME、GOCACHE 都放这里
python3 run.py orch --runs 3 --jobs 2
python3 run.py cc-opus --runs 3 --jobs 2
python3 scrub.py "$BENCH_WORK" "$USER"   # 发布日志前脱敏
python3 report.py
python3 chart.py
```

自己重跑前先 `mv logs logs.article`，否则 `run.py` 会跳过已有结果。同一份 `logs/` 不要同时被两个 `run.py` 进程写同一组。

## 两个框架怎么隔离

- **agy** 用空的 `HOME` 运行：不读本机的 `GEMINI.md`、插件和自定义 agent，登录不受影响。Orchestrator 不接受 `--effort`，规划和执行的思考强度用的是默认设置，没有改过。CLI 不显示档位，但对话库 `gen_metadata` 里有（显示名如「Gemini 4 Neon (High)」）：用 agy 1.5.22 在空 HOME 下复查，默认是 Neon High 规划、Hydrogen High 执行。实验时是 1.5.20，当时的对话库已随工作目录清理，没法回查。
- **Claude Code** 用 `--setting-sources "" --strict-mcp-config --disable-slash-commands --no-session-persistence`：不读任何 settings、hooks、MCP 和 CLAUDE.md，保留默认系统提示和内置工具。
- 两边都开了跳过权限确认（`--dangerously-skip-permissions`），提示词完全相同：上一篇的题面，把最后一句「只返回代码块」换成「在当前目录写 `solution.go`，可以自己写测试，判分时会删掉所有 `*_test.go` 换成隐藏测试」。

## Orchestrator 的分工怎么拆出来的

`stream-json` 只给出每一步的耗时和 token，不标是哪个模型。agy 在 `~/.gemini/antigravity-cli/conversations/<id>.db` 里保存每次生成的元数据，`gen_metadata` 表每行的 protobuf 里有实际响应的模型名（字段 19），`run.py` 的 `gen_models()` 把它取出来存进 `gen_models`。事件流里每个完成的 `agent_response` 步骤和这里的每一行一一对应，`report.py` 的 `orch_split()` 按顺序配对，算出 Neon 和 Hydrogen 各自的生成耗时和输出 token。这是根据实测对出来的格式，不是公开接口，agy 升级后可能变。

## 日志做过的处理

- 本机的临时目录统一换成 `/tmp/orchbench`，用户名和主目录换成 `user` / `/home/user`。
- agy 事件流里逐字流出的 `text_delta` 删掉了（会把路径切成碎片，没法替换）；完整回复保留在 `result` 事件里。
- Claude Code 的 `rate_limit_event` 只保留 `status`，额度用量和账号的超额设置删掉了。以上都由 `scrub.py` 完成。
- 第一次跑的时候我停进程没停干净，旧进程和新进程同时往同一个日志写；那批数据全部丢弃。补第 3 轮时，Orchestrator 那 10 次的日志被我早期的脱敏写法误删了带 `text_delta` 的完成事件，Neon / Hydrogen 拆分无法复现，也整轮丢弃，等配额重置后重跑（之后改用会校验步骤数的 `scrub.py`）。`logs/` 里只有干净的 60 次。

## 结果（2026-12-02）

| | Orchestrator (Neon) | Claude Code + Opus 5.5 high |
|---|---|---|
| 隐藏测试全过 | 30/30（240/240 个测试） | 30/30（240/240 个测试） |
| 耗时 p50 / p90 / 最长 | 177 / 341 / 490 秒 | 29 / 72 / 914 秒 |
| 30 次合计（wall time） | 110 分钟 | 40 分钟 |
| 每次输出 token 中位数 / 平均 | 20,830 / 25,782 | 3,141 / 4,865 |
| 留下了自己写的测试 | 30/30 | 29/30 |

Orchestrator 的 255 次生成里 Neon 63 次、Hydrogen 192 次，但 Neon 的生成耗时合计 4,666 秒，占 agy 自报总耗时 6,497 秒的 72%；Hydrogen 1,583 秒。第 3 轮重跑时 5 小时额度刚重置，10 次用掉 14%（100% → 86%），周额度 62% → 58%。只有 1 次运行（parmap 第 2 轮）出现 Hydrogen 把控制交回 Neon。

## 边界

- 10 道题都是单文件、只用标准库的小题，题面写清了接口；没有已有代码库、没有多文件改动，Orchestrator 宣传的「规划 + 执行」分工在这种题上发挥空间有限。
- 每题 3 轮，只跑了一天、一台机器、一个账号。每组各开 2 个并发。
- Claude Code 的生成耗时用 CLI 报的 `duration_api_ms`；agy 用每步的 `duration_seconds`，两者口径接近但不完全相同。
- Claude Code 报的 `total_cost_usd` 是按 API 价目折算的金额，不代表实际支出；我没找到通过 Gemini API 调用 Orchestrator (Neon) 的方式，只有配额百分比，没有金额。
