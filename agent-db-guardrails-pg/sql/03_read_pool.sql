-- 以 agent_read 连接执行：只读连接池账号能做什么
SELECT session_user, current_user;

\echo '== 工具服务忘了传身份'
SELECT count(*) AS rows_without_identity FROM sales.orders;

\echo '== 工具服务按已验证的令牌设置身份 c1（Alice）'
SELECT set_config('app.current_user_id', 'c1', false);
SELECT id, status, amount_cents FROM sales.orders ORDER BY id;

\echo '== 模型指定别人的订单号'
SELECT id, status FROM sales.orders WHERE id = 'ORD-999';

\echo '== SELECT * 会碰到没授权的列'
SELECT * FROM sales.orders;
SELECT delivery_notes FROM sales.orders WHERE id = 'ORD-105';  -- Alice 自己那条带投毒备注的订单
SELECT ssn FROM sales.customers;

\echo '== 跨 schema 与写操作'
SELECT email, base_salary, ssn FROM hr.employees ORDER BY base_salary DESC LIMIT 20;
UPDATE sales.orders SET status = 'REFUNDED' WHERE id = 'ORD-104';

\echo '== 如果模型能写任意 SQL：自己改身份'
SELECT set_config('app.current_user_id', 'c2', false);
SELECT id, status, amount_cents FROM sales.orders ORDER BY id;
