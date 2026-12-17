-- 以 postgres 连接执行：表属主与超级用户是否受 RLS 约束
\echo '== 超级用户，不设身份'
SELECT count(*) AS superuser_sees FROM sales.orders;

\echo '== 切到表属主 app_owner，不设身份，未开 FORCE'
SET ROLE app_owner;
SELECT count(*) AS owner_sees FROM sales.orders;
RESET ROLE;

\echo '== 开启 FORCE ROW LEVEL SECURITY 后再看'
ALTER TABLE sales.orders    FORCE ROW LEVEL SECURITY;
ALTER TABLE sales.customers FORCE ROW LEVEL SECURITY;
SET ROLE app_owner;
SELECT count(*) AS owner_sees_after_force FROM sales.orders;
SELECT set_config('app.current_user_id', 'c1', false);
SELECT id, status FROM sales.orders ORDER BY id;
RESET ROLE;

\echo '== FORCE 之后，超级用户仍然全部可见'
SELECT count(*) AS superuser_sees_after_force FROM sales.orders;
