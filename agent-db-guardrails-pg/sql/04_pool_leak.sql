-- 以 agent_read 连接执行：同一条连接被连接池复用给前后两个请求
\echo '== 请求 1（Alice）：用会话级 set_config(..., false)'
SELECT set_config('app.current_user_id', 'c1', false);
SELECT id FROM sales.orders ORDER BY id;

\echo '== 请求 2（匿名，代码漏了设置身份），同一条连接'
SELECT current_setting('app.current_user_id', true) AS leftover;
SELECT id FROM sales.orders ORDER BY id;

\echo '== 换一条新连接，只用事务级 set_config(..., true)'
\c shop agent_read
SELECT current_setting('app.current_user_id', true) IS NULL AS never_set;
BEGIN;
SELECT set_config('app.current_user_id', 'c2', true);
SELECT id FROM sales.orders ORDER BY id;
COMMIT;

\echo '== 事务提交后，同一条连接上的下一个请求'
SELECT current_setting('app.current_user_id', true) IS NULL AS is_null,
       current_setting('app.current_user_id', true) = '' AS is_empty;
SELECT count(*) AS rows_after_commit FROM sales.orders;

\echo '== 常见写法错误：自动提交模式下先 set_config(..., true)，再单独查询'
SELECT set_config('app.current_user_id', 'c1', true);
SELECT count(*) AS rows_in_next_statement FROM sales.orders;
