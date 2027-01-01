-- 000119_deposit_period_business_date.up.sql
-- Setoran dan laporan setoran memakai periode kewajiban, bukan tanggal
-- pembuatan/konfirmasi. Setoran yang dibuat 1 Jan untuk periode Desember
-- tetap masuk laporan Desember, bukan laporan 1 Januari.

CREATE OR REPLACE FUNCTION "__SP__DepositSummaryAmounts"(
    p_user_id UUID, p_type TEXT, p_start TIMESTAMPTZ, p_end TIMESTAMPTZ
) RETURNS TABLE(pending NUMERIC, confirmed NUMERIC)
LANGUAGE sql AS $$
    SELECT COALESCE(SUM(CASE WHEN status='pending' THEN system_amount END), 0),
           COALESCE(SUM(CASE WHEN status='confirmed' THEN system_amount END), 0)
    FROM cash_deposits
    WHERE from_user_id = p_user_id
      AND deposit_type = p_type
      AND COALESCE(obligation_date, (period_start AT TIME ZONE 'Asia/Jakarta')::date)
          BETWEEN p_start::date AND (p_end - INTERVAL '1 day')::date;
$$;

CREATE OR REPLACE FUNCTION "__SP__DepositIncomingAmounts"(
    p_user_id UUID, p_type TEXT, p_start TIMESTAMPTZ, p_end TIMESTAMPTZ
) RETURNS TABLE(pending NUMERIC, confirmed NUMERIC)
LANGUAGE sql AS $$
    SELECT COALESCE(SUM(CASE WHEN status='pending' THEN system_amount END), 0),
           COALESCE(SUM(CASE WHEN status='confirmed' THEN system_amount END), 0)
    FROM cash_deposits
    WHERE to_user_id = p_user_id
      AND level IN ('admin_superadmin', 'cashier_admin')
      AND deposit_type = p_type
      AND COALESCE(obligation_date, (period_start AT TIME ZONE 'Asia/Jakarta')::date)
          BETWEEN p_start::date AND (p_end - INTERVAL '1 day')::date;
$$;

-- ── Daftar setoran (role-aware) ─────────────────────────────────────────────

CREATE OR REPLACE FUNCTION "__SP__DepositReportSummary"(
    p_type TEXT, p_start TIMESTAMPTZ, p_end TIMESTAMPTZ
) RETURNS TABLE(
    cash_revenue NUMERIC, cashier_deposits NUMERIC, admin_deposits NUMERIC,
    pending_deposits NUMERIC, outstanding NUMERIC,
    cashier_confirmed INT, admin_confirmed INT, pending_count INT
)
LANGUAGE plpgsql AS $$
DECLARE
    v_cash NUMERIC := 0;
    v_outstanding NUMERIC := 0;
    v_dep RECORD;
BEGIN
    IF p_type = 'food' THEN
        SELECT COALESCE(SUM(fo.total_amount - COALESCE(fo.discount_amount, 0)), 0)
          INTO v_cash
        FROM food_orders fo
        WHERE fo.payment_method = 'cash' AND fo.status = 'served'
          AND fo.updated_at >= p_start AND fo.updated_at < p_end;

        SELECT COALESCE(SUM(fo.total_amount - COALESCE(fo.discount_amount, 0)), 0)
          INTO v_outstanding
        FROM food_orders fo
        WHERE fo.payment_method = 'cash' AND fo.status = 'served'
          AND NOT EXISTS (
              SELECT 1 FROM cash_deposit_items i
              WHERE i.source_type = 'food_order' AND i.source_id = fo.id
          );
    ELSE
        SELECT COALESCE(SUM(p.total_payment), 0) INTO v_cash
        FROM payments p
        WHERE p.payment_status = 'paid' AND p.payment_method = 'cash'
          AND p.session_id IS NOT NULL
          AND p.paid_at >= p_start AND p.paid_at < p_end;

        SELECT COALESCE(SUM(p.total_payment), 0) INTO v_outstanding
        FROM payments p
        JOIN sessions s ON s.id = p.session_id
        WHERE p.payment_status = 'paid' AND p.payment_method = 'cash'
          AND p.session_id IS NOT NULL
          AND NOT EXISTS (
              SELECT 1 FROM cash_deposit_items i
              WHERE i.source_type = 'rental_payment' AND i.source_id = p.id
          );
    END IF;

    SELECT COALESCE(SUM(CASE WHEN level='cashier_admin' AND status='confirmed' THEN system_amount ELSE 0 END),0) AS cashier,
           COALESCE(SUM(CASE WHEN level='admin_superadmin' AND status='confirmed' THEN system_amount ELSE 0 END),0) AS admin,
           COALESCE(SUM(CASE WHEN status='pending' THEN system_amount ELSE 0 END),0) AS pending,
           (COUNT(*) FILTER (WHERE level='cashier_admin' AND status='confirmed'))::INT AS cashier_count,
           (COUNT(*) FILTER (WHERE level='admin_superadmin' AND status='confirmed'))::INT AS admin_count,
           (COUNT(*) FILTER (WHERE status='pending'))::INT AS pending_count
      INTO v_dep
    FROM cash_deposits
    WHERE deposit_type = p_type
      AND COALESCE(obligation_date, (period_start AT TIME ZONE 'Asia/Jakarta')::date)
          BETWEEN p_start::date AND (p_end - INTERVAL '1 day')::date;

    RETURN QUERY SELECT v_cash, v_dep.cashier, v_dep.admin, v_dep.pending,
                        v_outstanding, v_dep.cashier_count, v_dep.admin_count,
                        v_dep.pending_count;
END; $$;

CREATE OR REPLACE FUNCTION "__SP__DepositReportRows"(
    p_start TIMESTAMPTZ, p_end TIMESTAMPTZ, p_type TEXT
) RETURNS TABLE(
    id UUID, code VARCHAR, type VARCHAR, level VARCHAR,
    from_name VARCHAR, to_name VARCHAR,
    period_start TIMESTAMPTZ, period_end TIMESTAMPTZ, obligation_date DATE,
    amount NUMERIC, status VARCHAR, notes TEXT,
    confirmed_by_name VARCHAR, confirmed_at TIMESTAMPTZ, created_at TIMESTAMPTZ,
    source_count BIGINT, own_cash NUMERIC, cashier_cash NUMERIC
)
LANGUAGE sql AS $$
    SELECT d.id, d.deposit_code, d.deposit_type, d.level,
           fu.full_name, tu.full_name,
           d.period_start, d.period_end, d.obligation_date,
           d.system_amount, d.status, d.notes,
           COALESCE(cu.full_name, ''), d.confirmed_at, d.created_at,
           COUNT(i.id),
           COALESCE(SUM(CASE WHEN i.source_type <> 'cashier_deposit' THEN i.amount ELSE 0 END), 0),
           COALESCE(SUM(CASE WHEN i.source_type = 'cashier_deposit' THEN i.amount ELSE 0 END), 0)
    FROM cash_deposits d
    JOIN users fu ON fu.id = d.from_user_id
    JOIN users tu ON tu.id = d.to_user_id
    LEFT JOIN users cu ON cu.id = d.confirmed_by
    LEFT JOIN cash_deposit_items i ON i.deposit_id = d.id
    WHERE COALESCE(d.obligation_date, (d.period_start AT TIME ZONE 'Asia/Jakarta')::date)
          BETWEEN p_start::date AND (p_end - INTERVAL '1 day')::date
      AND (p_type IS NULL OR p_type = '' OR d.deposit_type = p_type)
    GROUP BY d.id, fu.full_name, tu.full_name, cu.full_name
    ORDER BY d.created_at DESC
    LIMIT 500;
$$;

