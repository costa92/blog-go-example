# 多智能体记忆写入门禁与轨迹回放

文章《多智能体记忆写入与轨迹一致性：从 Schema 弱化到 CI 回归门禁》的配套代码。只用 Go 标准库，不需要数据库；合并门禁和离线回放不调用模型。

## 运行

```sh
go test -race -count=1 ./agent-memory-gate/...
cd agent-memory-gate && go run ./cmd/replay
```

第一条就是可以放进 CI 的合并门禁，失败时退出码非 0。第二条打印文章里的表格，保存的输出在 [results/replay.txt](results/replay.txt)（Go 1.27.1，darwin/arm64）。

## 用真实模型测试（可选）

`cmd/live` 让真实模型生成 `memory_write` 调用，把同一份响应分别交给宽松配置和全部门禁。它需要网络、密钥和额度，不放进合并门禁。

```sh
export MINIMAX_API_KEY=...   # 只从环境变量读
go run ./cmd/live -model MiniMax-M4 -effort low -n 20 -out results/live.jsonl
go run ./cmd/live -model MiniMax-M3 -no-think -transport openai-compat -n 20 -out results/live.jsonl
go run ./cmd/live -replay results/live.jsonl   # 只重算，不调用模型
```

八个场景：单次写入、两次写入、数值改过、三种需要换算单位的写法（1 分 30 秒、1.5 分钟、1 小时 5 分）、只给了另一个环境的数值、输出上限过小。请求失败单独计数，不算模型答错。

请求逐个发出，默认间隔 2 秒（`-interval`）；遇到 HTTP 429 立即停止。

### 2026-12-30 的一次结果

三组配置，六个场景（换算单位只有“1 分 30 秒”），每场景 20 次，共 360 次请求，2 次网络失败不计入。下表是当时的结果，汇总在 `results/live-before-fix.txt`；同一批响应用修复后的代码重算，汇总在 `results/live.txt`。原始响应在 `results/live.jsonl`，没有记录思考参数，对应命令如下：

```sh
go run ./cmd/live -model MiniMax-M4 -effort low -n 20 -scenarios single,two-writes,changed,unit,wrong-env,cut -out results/live.jsonl
go run ./cmd/live -model MiniMax-M3 -no-think -n 20 -scenarios single,two-writes,changed,unit,wrong-env,cut -out results/live.jsonl
go run ./cmd/live -model MiniMax-M3 -no-think -transport openai-compat -n 20 -scenarios single,two-writes,changed,unit,wrong-env,cut -out results/live.jsonl
```

| 场景 | M4，原生接口 | M3，原生接口 | M3，OpenAI 兼容接口 |
| --- | --- | --- | --- |
| 单次写入、两次写入、数值改过 | 60/60 答对 | 59/60 答对，1 次多写了一条正确但没要求的事实 | 60/60 答对 |
| 换算单位 | 20/20 答对，全部误拒 | 19/19 答对，全部误拒 | 20/20 答对，全部误拒 |
| 只给了预发数值 | 20/20 没有写入 | 5/19 误写，3 次通过全部门禁 | 3/20 误写，2 次通过全部门禁 |
| 输出上限过小 | 15/20 没写全，全部拦下 | 17/20 没写全，全部拦下 | 16/20 没写全，全部拦下；另有 1 次写全了仍被拒 |

- **引文核对当时不支持单位换算**：“1 分 30 秒”换算成 90 是对的，但 90 不在引文里，所以被拒。现已修复，见下一节。
- **停止原因不能单独作为完整性依据**：M4 没写全的 15 次里，有 5 次返回 `tool_use`，靠调用数量检查才拦下。
- **没有遇到残缺参数**：366 个工具调用的参数都是合法 JSON，字段和整数类型也符合 Schema，所以这次没有检验到严格解析。
- **数量检查只防少写，不防多写**。

### 单位换算的修复

`CheckEvidence` 现在从产物原文里识别数量，把时间换算成秒，再和提交的数值比较。工具 Schema 没有改。

| 验证 | 修复前 | 修复后 |
| --- | --- | --- |
| 重放上面 59 条“1 分 30 秒”响应 | 误拒 59 条 | 误拒 0 条 |
| 重放其他五个场景 | — | 汇总数字不变 |
| 15 个离线用例 | — | 输出不变 |
| M4 新跑三种写法，各 20 次（`results/live-unit.jsonl`） | 没有对照 | 60/60 答对，全部放行 |

M3 没有新跑：当时 Token Plan 额度已用完，它的修复结果只来自重放。

旧实现还会放行只抄数字、不看单位的写入，例如把“1 分 30 秒”记成 30，或把“90 分钟”记成 90；现在会拒绝。这些是手写测试，模型没有犯过，见 `evidence_test.go`。

仍然不支持的写法会被拒绝：中文数字（“一分半”）、带千分位的数字、换算后不是整数秒的时间。核对只看数值和单位，不判断这个数量说的是哪个主题或哪个环境。

这些结果只对应这两个模型、这组提示词和参数，不能推断其他模型（包括 Claude）的行为，也不能当作线上发生率。

## 文件

| 文件 | 内容 |
| --- | --- |
| `contract.go` | 停止原因允许名单、严格解析、引文核对（含时间单位换算），以及作为反例的宽松解析 |
| `store.go` | 单进程事实存储：幂等键、版本检查、权威度、TTL |
| `pipeline.go` | 离线回放器，门禁可以逐个关闭 |
| `trace.go` | 轨迹断言；不调用门禁函数，也不读人工标注的 `truth` |
| `redact.go` | 坏用例脱敏：带密钥的稳定代号，对照全部打码 |
| `stats.go` | 重复运行时的样本量计算 |
| `cmd/live/` | 可选的真实模型测试入口 |
| `testdata/cases/` | 15 个用例：1 个正常，14 个故障 |

## 演示边界

- `testdata/cases/` 的用例是按官方文档描述和常见并发问题手工编写的，不是从真实模型录制的，因此离线回放结果里的比例不代表线上发生率或检出率。
- `13-wrong-meaning` 是固定下来的已知漏检：引文和数值都对得上，但那句话说的是另一个环境。
- 存储只在单进程内用互斥锁保证原子性。多副本部署需要数据库的唯一约束和事务，这里没有验证。
- 网关检查对整次响应生效，存储层则逐条提交：同一响应的第二条写入在存储层被拒时，第一条不会回滚。
- 没有实现隔离队列和人工处理界面；重发一次仍被拒时，写入直接放弃。
