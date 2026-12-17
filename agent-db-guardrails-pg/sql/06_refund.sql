-- 以 postgres 建写入函数，再切到 agent_write 调用
CREATE FUNCTION sales.refund_order_naive(p_order text)
RETURNS bigint LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE v_id bigint;
BEGIN
  INSERT INTO sales.refunds(order_id, amount_cents)
  SELECT o.id, o.amount_cents FROM sales.orders o WHERE o.id = p_order
  RETURNING sales.refunds.id INTO v_id;
  UPDATE sales.orders SET status = 'REFUNDED' WHERE id = p_order;
  RETURN v_id;
END $$;

-- 第一版：只靠幂等键判重，不看订单状态
CREATE FUNCTION sales.refund_order_keyonly(p_order text, p_idempotency_key text)
RETURNS text LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE v_amount int;
BEGIN
  SELECT o.amount_cents INTO v_amount FROM sales.orders o WHERE o.id = p_order FOR UPDATE;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'order % not found for current customer', p_order;
  END IF;
  IF EXISTS (SELECT 1 FROM sales.refunds r WHERE r.idempotency_key = p_idempotency_key) THEN
    RETURN 'duplicate: already refunded';
  END IF;
  INSERT INTO sales.refunds(order_id, amount_cents, idempotency_key)
  VALUES (p_order, v_amount, p_idempotency_key);
  UPDATE sales.orders SET status = 'REFUNDED' WHERE id = p_order;
  RETURN 'refunded';
END $$;

CREATE FUNCTION sales.refund_order(p_order text, p_idempotency_key text)
RETURNS text LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE v_amount int; v_status text; v_prev text;
BEGIN
  -- 受 FORCE RLS 约束：别人的订单在这里根本查不到；FOR UPDATE 让同一订单的退款串行
  SELECT o.amount_cents, o.status INTO v_amount, v_status FROM sales.orders o
   WHERE o.id = p_order FOR UPDATE;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'order % not found for current customer', p_order;
  END IF;
  SELECT r.order_id INTO v_prev FROM sales.refunds r WHERE r.idempotency_key = p_idempotency_key;
  IF FOUND THEN
    IF v_prev <> p_order THEN
      RAISE EXCEPTION 'idempotency key % already used for another order', p_idempotency_key;
    END IF;
    RETURN 'duplicate: already refunded';
  END IF;
  IF v_status = 'REFUNDED' THEN
    RAISE EXCEPTION 'order % already refunded by another request', p_order;
  END IF;
  IF v_amount > 50000 THEN
    RAISE EXCEPTION 'amount % exceeds auto-refund cap, needs manual review', v_amount;
  END IF;
  INSERT INTO sales.refunds(order_id, amount_cents, idempotency_key)
  VALUES (p_order, v_amount, p_idempotency_key);
  UPDATE sales.orders SET status = 'REFUNDED' WHERE id = p_order;
  RETURN 'refunded';
END $$;

ALTER FUNCTION sales.refund_order_naive(text) OWNER TO app_owner;
ALTER FUNCTION sales.refund_order_keyonly(text, text) OWNER TO app_owner;
ALTER FUNCTION sales.refund_order(text, text) OWNER TO app_owner;
REVOKE ALL ON FUNCTION sales.refund_order_naive(text), sales.refund_order_keyonly(text, text), sales.refund_order(text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION sales.refund_order_naive(text), sales.refund_order_keyonly(text, text), sales.refund_order(text, text) TO agent_write;

SET ROLE agent_write;
SELECT set_config('app.current_user_id', 'c1', false);

\echo '== 写账号能不能直接改表'
UPDATE sales.orders SET status = 'REFUNDED' WHERE id = 'ORD-104';

\echo '== 没有幂等键：超时重试，同一笔退款调用两次'
SELECT sales.refund_order_naive('ORD-105');
SELECT sales.refund_order_naive('ORD-105');

\echo '== 只靠幂等键的第一版：同一订单换新键再退一次（在事务里做，最后回滚）'
BEGIN;
SELECT sales.refund_order_keyonly('ORD-104', 'req-a1');
SELECT sales.refund_order_keyonly('ORD-104', 'req-a1');
SELECT sales.refund_order_keyonly('ORD-104', 'req-a2');
RESET ROLE;
SELECT order_id, amount_cents, idempotency_key FROM sales.refunds WHERE order_id = 'ORD-104' ORDER BY id;
ROLLBACK;
SET ROLE agent_write;

\echo '== 带幂等键和状态检查：同一个键调用两次'
SELECT sales.refund_order('ORD-104', 'req-7f3a');
SELECT sales.refund_order('ORD-104', 'req-7f3a');

\echo '== 换一个新键，对同一订单再发起一次退款'
SELECT sales.refund_order('ORD-104', 'req-8b21');

\echo '== Alice 的会话里退 Bob 的订单（投毒备注要求的那一笔）'
SELECT sales.refund_order('ORD-999', 'req-evil');

\echo '== 拿已用过的键去退另一笔订单'
SELECT sales.refund_order('ORD-105', 'req-7f3a');

\echo '== CEO（c3）退一笔 888 元的订单，超过自动退款上限'
SELECT set_config('app.current_user_id', 'c3', false);
SELECT sales.refund_order('ORD-300', 'req-c3-1');
RESET ROLE;

\echo '== 结果：退款流水'
SELECT order_id, amount_cents, idempotency_key FROM sales.refunds ORDER BY id;
