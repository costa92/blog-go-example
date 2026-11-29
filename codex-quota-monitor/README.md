# Codex 本地配额监控

配套文章：[ChatGPT 与 Codex 12 月合并配额：我翻了 8 个月的本地日志，看本地监控和分流能做到哪一步](https://costalong.com/2026/11/29/codex-chatgpt-shared-quota-monitor/)。

Codex CLI 每次请求都会把服务端回报的配额快照（`rate_limits`）写进 `~/.codex/sessions` 下的会话日志。这里的脚本把这些快照抽出来，算百分比和 token 的关系、别处消耗的占比，并把几条报警规则放到历史上回放。

脚本只读 `token_count` 事件里的数字，不读对话内容。只用 Python 标准库，画图另需 matplotlib 和 Noto Sans CJK 字体。

## 文件

| 文件 | 作用 |
|---|---|
| `extract.py` | 会话日志 -> `events.csv`：每个 `token_count` 事件一行（时间、模型、套餐、token 增量、5 小时和周窗口的百分比与重置时刻）。日志目录可用 `CODEX_SESSIONS` 覆盖 |
| `report.py` | 只读 `events.csv`，打印文章里的数字，写 `logs/windows.csv` |
| `quota.py` | 监控：读最新的周窗口快照，按 `POLICY` 表给出判断；`--now <ISO 时间>` 看历史时刻；`--replay` 把 `RULES` 里的规则放到历史窗口上比较 |
| `chart.py` | 画文章配图 `chart.png` |
| `logs/windows.csv` | 文章用到的每个周窗口的汇总 |

`events.csv` 是逐条请求的时间线，没有提交；在自己的机器上跑 `extract.py` 会得到同样结构的数据。

## 运行

文章数据来自 2026-04-17 到 2026-11-23 的日志，codex-cli 0.167.2，Python 3.14。

```bash
cd codex-quota-monitor
python3 extract.py          # 生成 events.csv
python3 report.py           # 文中的数字 + logs/windows.csv
python3 quota.py --replay   # 四条报警规则的回放对比
python3 quota.py            # 当前状态
python3 chart.py
```

## `logs/windows.csv` 的列

| 列 | 含义 |
|---|---|
| `start` | 周窗口起始日（重置时刻减 7 天，本地时区） |
| `plan` / `model` | 快照里的 `plan_type`（`?` 表示日志没记）和这个窗口里用得最多的模型 |
| `peak_pct` | 周额度的最高已用百分比 |
| `local_pct` | 相邻快照间隔不到 10 分钟时累计的涨幅，算本机的消耗 |
| `away_pct` | 间隔更长时累计的涨幅，本机没有请求，是别处的消耗 |
| `tokens_m` | 本机活跃时段跑掉的 token（百万） |
| `tok_per_pct_m` | `tokens_m / local_pct`，`local_pct` 不到 5 点的不算 |
| `fresh_per_pct_k` | 同上，但只算未缓存输入加输出（千） |
| `days_to_90` | 用到 90% 时距窗口开始的天数，没到 90% 为空 |

## 局限

- 快照只在本机发请求时更新，别处的消耗只能在下一次请求时以总数的形式看到。
- `rate_limits` 不是公开文档里的稳定接口，字段和窗口长度随客户端版本变过，12 月合并额度后可能再变。
- 一个人、一台机器的数据，规则的回放结果不能直接搬到别人的使用模式上。
