-- 以 postgres 执行建函数，再切到 agent_read 调用
CREATE FUNCTION sales.order_note_bypass(p_order text)
RETURNS TABLE (id text, status text, delivery_notes text)
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
  SELECT o.id, o.status, o.delivery_notes FROM sales.orders o WHERE o.id = p_order
$$;
ALTER FUNCTION sales.order_note_bypass(text) OWNER TO report_owner;

CREATE FUNCTION sales.order_note_forced(p_order text)
RETURNS TABLE (id text, status text, delivery_notes text)
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
  SELECT o.id, o.status, o.delivery_notes FROM sales.orders o WHERE o.id = p_order
$$;
ALTER FUNCTION sales.order_note_forced(text) OWNER TO app_owner;

-- 属主是 postgres：自建 PostgreSQL 上它是真正的超级用户
CREATE FUNCTION sales.order_note_postgres(p_order text)
RETURNS TABLE (id text, status text, delivery_notes text)
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
  SELECT o.id, o.status, o.delivery_notes FROM sales.orders o WHERE o.id = p_order
$$;

-- 对照：同样由 BYPASSRLS 角色持有，但用 SECURITY INVOKER（按调用者权限执行）
CREATE FUNCTION sales.order_status_invoker(p_order text)
RETURNS TABLE (id text, status text)
LANGUAGE sql SECURITY INVOKER SET search_path = pg_catalog, pg_temp AS $$
  SELECT o.id, o.status FROM sales.orders o WHERE o.id = p_order
$$;
ALTER FUNCTION sales.order_status_invoker(text) OWNER TO report_owner;

REVOKE ALL ON FUNCTION sales.order_note_bypass(text), sales.order_note_forced(text), sales.order_note_postgres(text), sales.order_status_invoker(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION sales.order_note_bypass(text), sales.order_note_forced(text), sales.order_note_postgres(text), sales.order_status_invoker(text) TO agent_read;

SET ROLE agent_read;
SELECT set_config('app.current_user_id', 'c1', false);
\echo '== 属主带 BYPASSRLS 的 SECURITY DEFINER 函数，Alice 查 Bob 的订单'
SELECT * FROM sales.order_note_bypass('ORD-999');
\echo '== 属主是 app_owner，且表已 FORCE RLS'
SELECT * FROM sales.order_note_forced('ORD-999');
SELECT * FROM sales.order_note_forced('ORD-104');
\echo '== 属主是 postgres（自建库里的超级用户），表已 FORCE RLS'
SELECT * FROM sales.order_note_postgres('ORD-999');
\echo '== 属主带 BYPASSRLS，但函数是 SECURITY INVOKER'
SELECT * FROM sales.order_status_invoker('ORD-999');
SELECT * FROM sales.order_status_invoker('ORD-104');
RESET ROLE;
