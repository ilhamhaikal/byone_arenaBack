-- 000090_deposit_ignore_zero_cash.up.sql
-- Kasir dengan pendapatan tunai 0 tidak boleh memblokir setoran admin.
-- Sumber tunai bernilai 0 juga tidak boleh dianggap sebagai setoran.

CREATE OR REPLACE FUNCTION "__SP__DepositSources"(p_type text, p_owner_id uuid, p_start timestamp with time zone, p_end timestamp with time zone, p_only_unallocated boolean) RETURNS TABLE(source_id uuid, amount numeric, source_type character varying)
    LANGUAGE plpgsql
    AS $$
BEGIN
    IF p_type = 'rental' THEN
        RETURN QUERY
        SELECT p.id, p.total_payment, 'rental_payment'::VARCHAR
        FROM payments p
        JOIN sessions se ON se.id = p.session_id
        WHERE p.payment_status = 'paid'
          AND p.payment_method = 'cash'
          AND p.total_payment > 0
          AND p.session_id IS NOT NULL
          AND p.paid_at >= p_start AND p.paid_at < p_end
          AND (p_owner_id IS NULL OR COALESCE(p.received_by, p.created_by, se.created_by) = p_owner_id)
          AND (NOT p_only_unallocated OR NOT EXISTS (
                SELECT 1 FROM cash_deposit_items i
                WHERE i.source_type = 'rental_payment' AND i.source_id = p.id
          ));
    ELSIF p_type = 'food' THEN
        RETURN QUERY
        SELECT fo.id, (fo.total_amount - COALESCE(fo.discount_amount, 0)), 'food_order'::VARCHAR
        FROM food_orders fo
        WHERE fo.payment_method = 'cash'
          AND fo.status = 'served'
          AND (fo.total_amount - COALESCE(fo.discount_amount, 0)) > 0
          AND fo.updated_at >= p_start AND fo.updated_at < p_end
          AND (p_owner_id IS NULL OR fo.created_by = p_owner_id)
          AND (NOT p_only_unallocated OR NOT EXISTS (
                SELECT 1 FROM cash_deposit_items i
                WHERE i.source_type = 'food_order' AND i.source_id = fo.id
          ));
    ELSE
        RAISE EXCEPTION 'INVALID_DEPOSIT_TYPE';
    END IF;
END; $$;

CREATE OR REPLACE FUNCTION "__SP__DepositMissingCashier"(p_type text, p_start timestamp with time zone, p_end timestamp with time zone) RETURNS TABLE(user_id text, name character varying, date text, amount numeric)
    LANGUAGE plpgsql
    AS $$
BEGIN
    IF p_type = 'rental' THEN
        RETURN QUERY
        SELECT u.id::TEXT, u.full_name, p.paid_at::date::TEXT, SUM(p.total_payment)
        FROM payments p
        JOIN sessions se ON se.id = p.session_id
        JOIN users u ON u.id = COALESCE(p.received_by, p.created_by, se.created_by)
        WHERE p.payment_status = 'paid' AND p.payment_method = 'cash'
          AND p.total_payment > 0
          AND p.paid_at >= p_start AND p.paid_at < p_end
          AND u.role = 'kasir'
          AND NOT EXISTS (
              SELECT 1 FROM cash_deposit_items i
              JOIN cash_deposits d ON d.id = i.deposit_id
              WHERE i.source_type = 'rental_payment' AND i.source_id = p.id
                AND d.status = 'confirmed'
          )
        GROUP BY u.id, u.full_name, p.paid_at::date
        ORDER BY p.paid_at::date, u.full_name;
    ELSIF p_type = 'food' THEN
        RETURN QUERY
        SELECT u.id::TEXT, u.full_name, fo.updated_at::date::TEXT,
               SUM(fo.total_amount - COALESCE(fo.discount_amount, 0))
        FROM food_orders fo
        JOIN users u ON u.id = fo.created_by
        WHERE fo.payment_method = 'cash' AND fo.status = 'served'
          AND (fo.total_amount - COALESCE(fo.discount_amount, 0)) > 0
          AND fo.updated_at >= p_start AND fo.updated_at < p_end
          AND u.role = 'kasir'
          AND NOT EXISTS (
              SELECT 1 FROM cash_deposit_items i
              JOIN cash_deposits d ON d.id = i.deposit_id
              WHERE i.source_type = 'food_order' AND i.source_id = fo.id
                AND d.status = 'confirmed'
          )
        GROUP BY u.id, u.full_name, fo.updated_at::date
        ORDER BY fo.updated_at::date, u.full_name;
    ELSE
        RAISE EXCEPTION 'INVALID_DEPOSIT_TYPE';
    END IF;
END; $$;
