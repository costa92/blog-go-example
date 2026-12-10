# Gemini 4 Neon 隐式缓存命中实验

对应文章：[Gemini 4 Neon 隐式缓存实测：命中部分 0.5 折，预热后隔 3 小时、6 小时的 3 组都没命中](https://costalong.com/2026/12/10/gemini-4-neon-implicit-cache-ssd/)

用约 57k token 的 Go 标准库源码作前缀，测 `gemini-4-neon` 的隐式缓存：同一前缀第几次请求开始命中、命中时多少 token 仍按原价、时间戳放在系统指令和用户消息末尾的差别、低于 4,096 token 的前缀，以及预热到命中后隔 1、3、6 小时是否还能命中。另用 Antigravity CLI（`agy`）做了一个旁证。

## 运行

需要 Python 3、Go（只用来定位 `GOROOT` 读源码）和付费层的 `GEMINI_API_KEY`。

```sh
python3 probe.py stable        # 固定前缀，间隔 5s / 5min / 30min
python3 probe.py warmup        # 间隔 30s / 1min / 2min
python3 probe.py pair90        # 只请求两次，隔 90s
python3 probe.py pair300       # 只请求两次，隔 5min
python3 probe.py ts_in_tail3   # 时间戳在用户消息末尾，3 次
python3 probe.py ts_in_system4 # 时间戳在系统指令里，4 次
python3 probe.py small4        # 约 2,700 token 前缀，4 次
python3 probe.py longgap       # 约 1min / 1h / 3h / 6h / 11.5h / 13h，跑满约 13 小时
python3 probe.py warm1h        # 每隔 90s 请求直到命中（最多 8 次），再隔 1h 请求一次
python3 probe.py warm3h        # 同上，隔 3h
python3 probe.py warm6h        # 同上，隔 6h
python3 probe.py warm11h       # 同上，隔 11.5h
python3 agy_probe.py 10800     # agy 新开对话连问 3 轮，隔 3h 再问一轮
python3 summarize.py           # 从 logs/ 汇总文中的表格
```

每次运行在前缀开头放一个随机 UUID，保证从冷缓存开始。一次完整的 57k 冷请求按标价约 0.17 美元，命中时约 0.015 美元。

## 日志

- `logs/probe-short-gap.jsonl`：最早三组，两次请求只隔几秒。
- `logs/probe.jsonl`：其余所有请求。12 月 8 日那批 `warm*` 运行时预热上限是 5 次，12 月 9 日的两组是 8 次。
- `logs/agy.jsonl`：`agy_probe.py` 每轮的 usage。agy 输出的是整段对话的累计值，`summarize.py` 换算成每轮增量；这个字段没有文档，agy 也未必走 Gemini API 同一套缓存，只作旁证。实验开始时 agy 是 1.5.26，探测期间它自动更新过（之后查到是 1.5.27）。`agy_probe.py` 要在一个空目录里运行，避免 agy 读入工作区文件。

每行一次请求：`run`（同一次运行共用）、`case`、`step`、`ts`（收到响应的时间，北京时间）、`input_tokens`、`cached_tokens`、`uncached_tokens`、`output_tokens`、按标价折算的 `input_usd`。早期日志的 `run` 字段是事后按时间顺序补的；`longgap` 那组启动时还没有这个字段，由 `summarize.py` 补上。
