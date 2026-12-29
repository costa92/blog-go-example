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

六个场景：单次写入、两次写入、数值改过、需要换算单位、只给了另一个环境的数值、输出上限过小。请求失败单独计数，不算模型答错。

**目前还没有真实模型的结果**：代码只用本地模拟服务测过，首次试跑时账户用量已到上限，请求全部返回 429。

## 文件

| 文件 | 内容 |
| --- | --- |
| `contract.go` | 停止原因允许名单、严格解析、引文核对，以及作为反例的宽松解析 |
| `store.go` | 单进程事实存储：幂等键、版本检查、权威度、TTL |
| `pipeline.go` | 离线回放器，门禁可以逐个关闭 |
| `trace.go` | 轨迹断言；不调用门禁函数，也不读人工标注的 `truth` |
| `redact.go` | 坏用例脱敏：带密钥的稳定代号，对照全部打码 |
| `stats.go` | 重复运行时的样本量计算 |
| `cmd/live/` | 可选的真实模型测试入口 |
| `testdata/cases/` | 15 个用例：1 个正常，14 个故障 |

## 演示边界

- 用例是按官方文档描述和常见并发问题手工编写的，不是从真实模型录制的，因此结果里的比例不代表线上发生率或检出率。
- `13-wrong-meaning` 是固定下来的已知漏检：引文和数值都对得上，但那句话说的是另一个环境。
- 存储只在单进程内用互斥锁保证原子性。多副本部署需要数据库的唯一约束和事务，这里没有验证。
- 网关检查对整次响应生效，存储层则逐条提交：同一响应的第二条写入在存储层被拒时，第一条不会回滚。
- 没有实现隔离队列和人工处理界面；重发一次仍被拒时，写入直接放弃。
