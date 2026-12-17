# agent-db-guardrails-pg

文章[《让 Agent 查订单库之前：在 PostgreSQL 17 上逐条验证数据库这一层的防线》](https://costalong.com/2026/12/17/agent-database-guardrails-postgres/)的实验脚本与原始输出。

参考原文：Eva Khmelinskaya, [Securing the Agent-to-Database Connection](https://evekhm.github.io/all-about-agents/ep01_securing_agent_to_database.html)。这里只验证落在 PostgreSQL 本身的部分。

## 运行

需要 Docker。脚本会起一个一次性的 `postgres:17` 容器，按顺序执行 `sql/` 下的文件，把带回显的输出写到 `logs/`，结束后删除容器。

```sh
./run.sh                    # 默认 postgres:17
IMAGE=postgres:17.6 ./run.sh
```

`logs/` 里是本次提交时的实际输出，版本见 `logs/00_version.log`（PostgreSQL 17.11）。

## 实验内容

| 文件 | 连接身份 | 验证什么 |
| --- | --- | --- |
| `01_schema.sql` | postgres | 建表、角色、RLS 策略、列级授权；Alice 自己的 ORD-105 备注里埋了一段提示注入文本 |
| `02_owner_bypass.sql` | postgres / app_owner | 超级用户、表属主在 FORCE 前后能看到多少行 |
| `03_read_pool.sql` | agent_read | 没设身份、设了身份、`SELECT *`、读备注列、跨 schema、写操作；能写 SQL 时用 `set_config` 自改身份。这里为演示方便用了会话级 `set_config` |
| `04_pool_leak.sql` | agent_read | 会话级与事务级 `set_config` 在连接复用时的差别；提交后变量是空字符串而非 NULL；自动提交模式下分开执行的错误写法 |
| `05_definer.sql` | postgres 登录建函数，再 `SET ROLE agent_read` 调用 | 同一函数体，`SECURITY DEFINER` 属主分别为 BYPASSRLS 角色、app_owner、postgres 时的结果；BYPASSRLS 属主的 `SECURITY INVOKER` 对照 |
| `06_refund.sql` | postgres 登录建函数，再 `SET ROLE agent_write` 调用 | 无幂等键重试；只靠幂等键的版本（事务内执行后回滚）；带幂等键与状态检查的版本：同键重试、新键重复退款、跨用户退款、键与订单不符、超过自动退款上限 |
| `07_audit.sql` | postgres | 可以在自己的库上跑的五条只读自查查询，以及「登录角色被拉进 BYPASSRLS 角色后 SET ROLE」的演示（演示后撤销授权） |

`run.sh` 在容器内用 `2>&1` 合并 psql 的输出和错误，日志里报错紧跟在对应语句之后。

只验证了串行调用，没有做并发压测。
