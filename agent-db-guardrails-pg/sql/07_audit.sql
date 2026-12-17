-- 1. 各表的 RLS 状态和属主：开了 RLS 却没 FORCE 的表，属主（及继承属主权限的角色）读它不受策略约束
SELECT n.nspname AS schema, c.relname AS table,
       c.relrowsecurity AS rls_enabled, c.relforcerowsecurity AS rls_forced,
       pg_get_userbyid(c.relowner) AS owner
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind IN ('r', 'p') AND n.nspname NOT IN ('pg_catalog', 'information_schema')
ORDER BY 1, 2;

-- 2. 能绕过 RLS 的角色
SELECT rolname, rolsuper, rolbypassrls, rolcanlogin
FROM pg_roles
WHERE (rolsuper OR rolbypassrls) AND rolname NOT LIKE 'pg\_%'
ORDER BY 1;

-- 3. 登录角色能否 SET ROLE 成超级用户、BYPASSRLS 角色或表属主（属性不继承，但切过去就生效）
SELECT DISTINCT l.rolname AS login_role, t.rolname AS can_become,
       CASE WHEN t.rolsuper THEN 'superuser' WHEN t.rolbypassrls THEN 'bypassrls' ELSE 'table owner' END AS why
FROM pg_roles l
JOIN pg_roles t ON l.oid <> t.oid AND pg_has_role(l.oid, t.oid, 'SET')
WHERE l.rolcanlogin AND NOT l.rolsuper
  AND (t.rolsuper OR t.rolbypassrls
       OR t.oid IN (SELECT relowner FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
                    WHERE c.relrowsecurity AND n.nspname NOT IN ('pg_catalog', 'information_schema')))
ORDER BY 1, 2;

-- 4. SECURITY DEFINER 函数的属主能否绕过 RLS：超级用户/BYPASSRLS，或属主拥有开了 RLS 却没 FORCE 的表
SELECT p.oid::regprocedure AS function, r.rolname AS owner,
       r.rolsuper OR r.rolbypassrls AS owner_bypasses_rls,
       EXISTS (SELECT 1 FROM pg_class c WHERE c.relowner = r.oid
               AND c.relrowsecurity AND NOT c.relforcerowsecurity) AS owns_unforced_rls_table
FROM pg_proc p JOIN pg_roles r ON r.oid = p.proowner
JOIN pg_namespace n ON n.oid = p.pronamespace
WHERE p.prosecdef AND n.nspname NOT IN ('pg_catalog', 'information_schema')
ORDER BY 1;

-- 5. 工具账号实际能读哪些列
SELECT grantee, table_schema || '.' || table_name AS "table", string_agg(column_name, ', ' ORDER BY column_name) AS columns
FROM information_schema.column_privileges
WHERE grantee IN ('agent_read', 'agent_write') AND privilege_type = 'SELECT'
GROUP BY 1, 2 ORDER BY 1, 2;

-- 演示第 3 条：把只读账号拉进 BYPASSRLS 角色，再查一次
GRANT report_owner TO agent_read;
-- 授权后重跑第 2 条：它只看角色自身属性，看不出 agent_read 能切过去
SELECT rolname, rolsuper, rolbypassrls, rolcanlogin
FROM pg_roles WHERE (rolsuper OR rolbypassrls) AND rolname NOT LIKE 'pg\_%'
ORDER BY rolname;
-- 授权后重跑第 3 条原查询
SELECT DISTINCT l.rolname AS login_role, t.rolname AS can_become,
       CASE WHEN t.rolsuper THEN 'superuser' WHEN t.rolbypassrls THEN 'bypassrls' ELSE 'table owner' END AS why
FROM pg_roles l
JOIN pg_roles t ON l.oid <> t.oid AND pg_has_role(l.oid, t.oid, 'SET')
WHERE l.rolcanlogin AND NOT l.rolsuper
  AND (t.rolsuper OR t.rolbypassrls
       OR t.oid IN (SELECT relowner FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
                    WHERE c.relrowsecurity AND n.nspname NOT IN ('pg_catalog', 'information_schema')))
ORDER BY 1, 2;
\c shop agent_read
SELECT set_config('app.current_user_id', 'c1', false);
SELECT count(*) AS agent_read_sees FROM sales.orders;
SET ROLE report_owner;
SELECT count(*) AS after_set_role_report_owner FROM sales.orders;
\c shop postgres
REVOKE report_owner FROM agent_read;
