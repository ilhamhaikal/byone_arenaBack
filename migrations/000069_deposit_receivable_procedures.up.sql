-- 000069_deposit_receivable_procedures.up.sql
-- Semua pembacaan/aksi setoran dan piutang dipusatkan di stored procedure.
-- Tidak ada lagi raw SELECT/UPDATE bisnis di Go untuk modul ini.

-- ── Sumber tunai setoran (rental / food) ────────────────────────────────────
CREATE OR REPLACE FUNCTION "__SP__DepositSources"(
    p_type TEXT, p_owner_id UUID, p_start TIMESTAMPTZ, p_end TIMESTAMPTZ,
    p_only_unallocated BOOLEAN
) RETURNS TABLE(source_id UUID, amount NUMERIC, source_type VARCHAR)
LANGUAGE plpgsql AS $$
BEGIN
    IF p_type = 'rental' THEN
        RETURN QUERY
        SELECT p.id, p.total_payment, 'rental_payment'::VARCHAR
        FROM payments p
        JOIN sessions se ON se.id = p.session_id
        WHERE p.payment_status = 'paid'
          AND p.payment_method = 'cash'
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

-- ── Setoran kasir confirmed yang belum diteruskan admin ─────────────────────
CREATE OR REPLACE FUNCTION "__SP__DepositCashierSources"(
    p_type TEXT, p_start TIMESTAMPTZ, p_end TIMESTAMPTZ, p_only_unallocated BOOLEAN
) RETURNS TABLE(source_id UUID, amount NUMERIC, source_type VARCHAR)
LANGUAGE plpgsql AS $$
BEGIN
    RETURN QUERY
    SELECT d.id, d.system_amount, 'cashier_deposit'::VARCHAR
    FROM cash_deposits d
    WHERE d.level = 'cashier_admin'
      AND d.status = 'confirmed'
      AND d.deposit_type = p_type
      AND d.confirmed_at >= p_start AND d.confirmed_at < p_end
      AND (NOT p_only_unallocated OR NOT EXISTS (
            SELECT 1 FROM cash_deposit_items i
            WHERE i.source_type = 'cashier_deposit' AND i.source_id = d.id
      ));
END; $$;

-- ── Tunai kasir yang belum masuk setoran confirmed (untuk blokir admin) ─────
CREATE OR REPLACE FUNCTION "__SP__DepositMissingCashier"(
    p_type TEXT, p_start TIMESTAMPTZ, p_end TIMESTAMPTZ
) RETURNS TABLE(user_id TEXT, name VARCHAR, date TEXT, amount NUMERIC)
LANGUAGE plpgsql AS $$
BEGIN
    IF p_type = 'rental' THEN
        RETURN QUERY
        SELECT u.id::TEXT, u.full_name, p.paid_at::date::TEXT, SUM(p.total_payment)
        FROM payments p
        JOIN sessions se ON se.id = p.session_id
        JOIN users u ON u.id = COALESCE(p.received_by, p.created_by, se.created_by)
        WHERE p.payment_status = 'paid' AND p.payment_method = 'cash'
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

-- ── Nominal setoran pending/confirmed milik satu user ──────────────────────
CREATE OR REPLACE FUNCTION "__SP__DepositSummaryAmounts"(
    p_user_id UUID, p_type TEXT, p_start TIMESTAMPTZ, p_end TIMESTAMPTZ
) RETURNS TABLE(pending NUMERIC, confirmed NUMERIC)
LANGUAGE sql AS $$
    SELECT COALESCE(SUM(CASE WHEN status='pending' THEN system_amount END), 0),
           COALESCE(SUM(CASE WHEN status='confirmed' THEN system_amount END), 0)
    FROM cash_deposits
    WHERE from_user_id = p_user_id
      AND deposit_type = p_type
      AND created_at >= p_start AND created_at < p_end;
$$;

CREATE OR REPLACE FUNCTION "__SP__DepositLastConfirmedEnd"(
    p_admin_id UUID, p_type TEXT
) RETURNS TIMESTAMPTZ
LANGUAGE sql AS $$
    SELECT period_end FROM cash_deposits
    WHERE level = 'admin_superadmin' AND status = 'confirmed'
      AND from_user_id = p_admin_id AND deposit_type = p_type
    ORDER BY created_at DESC LIMIT 1;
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
      AND created_at >= p_start AND created_at < p_end;
$$;

-- ── Daftar setoran (role-aware) ─────────────────────────────────────────────
CREATE OR REPLACE FUNCTION "__SP__DepositList"(
    p_actor_id UUID, p_actor_role TEXT, p_type TEXT, p_status TEXT,
    p_limit INT, p_offset INT
) RETURNS TABLE(
    id UUID, deposit_code VARCHAR, deposit_type VARCHAR, level VARCHAR,
    from_user_id UUID, from_role VARCHAR, to_user_id UUID, to_role VARCHAR,
    obligation_date DATE, period_start TIMESTAMPTZ, period_end TIMESTAMPTZ,
    system_amount NUMERIC, status VARCHAR, notes TEXT,
    confirmed_by UUID, confirmed_at TIMESTAMPTZ, rejected_reason TEXT,
    created_at TIMESTAMPTZ, updated_at TIMESTAMPTZ,
    from_name VARCHAR, to_name VARCHAR, total_count BIGINT
)
LANGUAGE sql AS $$
    SELECT d.id, d.deposit_code, d.deposit_type, d.level,
           d.from_user_id, d.from_role, d.to_user_id, d.to_role,
           d.obligation_date, d.period_start, d.period_end,
           d.system_amount, d.status, d.notes,
           d.confirmed_by, d.confirmed_at, d.rejected_reason,
           d.created_at, d.updated_at,
           fu.full_name, tu.full_name,
           COUNT(*) OVER() AS total_count
    FROM cash_deposits d
    JOIN users fu ON fu.id = d.from_user_id
    JOIN users tu ON tu.id = d.to_user_id
    WHERE (
           (p_actor_role = 'superadmin'
            AND (d.level = 'admin_superadmin'
                 OR (d.level = 'cashier_admin' AND d.to_user_id = p_actor_id)))
           OR (p_actor_role = 'admin'
               AND (d.level = 'cashier_admin' OR d.from_user_id = p_actor_id))
           OR (p_actor_role = 'kasir' AND d.from_user_id = p_actor_id)
          )
      AND (p_type IS NULL OR p_type = '' OR d.deposit_type = p_type)
    AND (p_status IS NULL OR p_status = '' OR d.status = p_status)
    ORDER BY d.created_at DESC
    LIMIT p_limit OFFSET p_offset;
$$;

-- ── Target setoran (fallback admin -> superadmin) ──────────────────────────
CREATE OR REPLACE FUNCTION "__SP__DepositTargetUser"(p_role TEXT)
RETURNS TABLE(id UUID, full_name VARCHAR, role VARCHAR)
LANGUAGE plpgsql AS $$
DECLARE
    v_id UUID;
    v_name VARCHAR;
    v_role VARCHAR;
BEGIN
    SELECT u.id, u.full_name, u.role::VARCHAR INTO v_id, v_name, v_role
    FROM users u
    WHERE u.role = p_role AND u.is_active = true
    ORDER BY u.created_at ASC LIMIT 1;

    IF v_id IS NULL AND p_role = 'admin' THEN
        SELECT u.id, u.full_name, u.role::VARCHAR INTO v_id, v_name, v_role
        FROM users u
        WHERE u.role = 'superadmin' AND u.is_active = true
        ORDER BY u.created_at ASC LIMIT 1;
    END IF;

    IF v_id IS NULL THEN
        RAISE EXCEPTION 'TARGET_NOT_FOUND';
    END IF;
    RETURN QUERY SELECT v_id, v_name, v_role;
END; $$;

-- ── Piutang pending ────────────────────────────────────────────────────────
CREATE OR REPLACE FUNCTION "__SP__ReceivableList"(
    p_actor_id UUID, p_actor_role TEXT
) RETURNS TABLE(
    payment_id UUID, session_id UUID, amount NUMERIC, total_payment NUMERIC,
    payment_method VARCHAR, created_at TIMESTAMPTZ, created_by UUID,
    created_by_name VARCHAR, responsible_user_id UUID, responsible_name VARCHAR,
    console_name VARCHAR, customer_name VARCHAR, session_status VARCHAR
)
LANGUAGE sql AS $$
    SELECT p.id, p.session_id, p.amount, p.total_payment, p.payment_method,
           p.created_at, p.created_by,
           COALESCE(cu.full_name, ''),
           p.responsible_user_id,
           COALESCE(ru.full_name, ''),
           COALESCE(c.name, ''),
           COALESCE(cust.name, ''),
           COALESCE(s.status, '')
    FROM payments p
    LEFT JOIN sessions s ON s.id = p.session_id
    LEFT JOIN consoles c ON c.id = s.console_id
    LEFT JOIN customers cust ON cust.id = s.customer_id
    LEFT JOIN users cu ON cu.id = p.created_by
    LEFT JOIN users ru ON ru.id = p.responsible_user_id
    WHERE p.payment_status = 'pending'
      AND (p_actor_role <> 'kasir'
           OR COALESCE(p.responsible_user_id, p.created_by, s.created_by) = p_actor_id)
    ORDER BY p.created_at ASC;
$$;

CREATE OR REPLACE FUNCTION "__SP__ReceivableTargets"(p_actor_id UUID)
RETURNS TABLE(id UUID, name VARCHAR, role VARCHAR)
LANGUAGE sql AS $$
    SELECT u.id, u.full_name, u.role::VARCHAR
    FROM users u
    WHERE u.is_active = true
      AND u.id <> p_actor_id
      AND u.role IN ('kasir', 'admin', 'superadmin')
    ORDER BY CASE u.role WHEN 'kasir' THEN 0 WHEN 'admin' THEN 1 ELSE 2 END,
             u.full_name ASC;
$$;

CREATE OR REPLACE FUNCTION "__SP__ReceivableHistory"(
    p_actor_id UUID, p_actor_role TEXT, p_limit INT
) RETURNS TABLE(
    id UUID, payment_id UUID, amount NUMERIC, status VARCHAR, notes TEXT,
    from_name VARCHAR, to_name VARCHAR, created_at TIMESTAMPTZ, collected_at TIMESTAMPTZ
)
LANGUAGE sql AS $$
    SELECT h.id, h.payment_id, h.amount, h.status, h.notes,
           COALESCE(fu.full_name, ''), tu.full_name,
           h.created_at, h.collected_at
    FROM receivable_handovers h
    LEFT JOIN users fu ON fu.id = h.from_user_id
    JOIN users tu ON tu.id = h.to_user_id
    WHERE (p_actor_role <> 'kasir'
           OR h.from_user_id = p_actor_id OR h.to_user_id = p_actor_id)
    ORDER BY h.created_at DESC
    LIMIT p_limit;
$$;

-- ── Serah terima piutang ───────────────────────────────────────────────────
CREATE OR REPLACE FUNCTION "__SP__HandoverReceivable"(
    p_payment_ids JSONB, p_actor_id UUID, p_actor_role TEXT,
    p_to_user_id UUID, p_notes TEXT
) RETURNS TABLE(handled_count INT, total_amount NUMERIC)
LANGUAGE plpgsql AS $$
DECLARE
    v_target RECORD;
    v_row RECORD;
    v_responsible UUID;
    v_count INT := 0;
    v_total NUMERIC := 0;
    v_now TIMESTAMPTZ := now();
    v_payment_id UUID;
BEGIN
    IF p_payment_ids IS NULL OR jsonb_array_length(p_payment_ids) = 0 THEN
        RAISE EXCEPTION 'NO_PAYMENTS';
    END IF;
    IF p_to_user_id = p_actor_id THEN
        RAISE EXCEPTION 'INVALID_TARGET';
    END IF;
    SELECT u.id, u.full_name, u.role INTO v_target
    FROM users u
    WHERE u.id = p_to_user_id AND u.is_active = true
      AND u.role IN ('kasir', 'admin', 'superadmin');
    IF NOT FOUND THEN
        RAISE EXCEPTION 'INVALID_TARGET';
    END IF;

    FOR v_payment_id IN SELECT (value)::UUID FROM jsonb_array_elements_text(p_payment_ids) LOOP
        SELECT p.id, p.payment_status, p.total_payment, p.created_by,
               p.responsible_user_id, s.created_by AS session_created_by
          INTO v_row
        FROM payments p
        LEFT JOIN sessions s ON s.id = p.session_id
        WHERE p.id = v_payment_id
        FOR UPDATE OF p;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'PAYMENT_NOT_FOUND';
        END IF;
        IF v_row.payment_status <> 'pending' THEN
            RAISE EXCEPTION 'NOT_PENDING';
        END IF;
        v_responsible := COALESCE(v_row.responsible_user_id, v_row.created_by, v_row.session_created_by);
        IF p_actor_role = 'kasir'
           AND (v_responsible IS NULL OR v_responsible <> p_actor_id) THEN
            RAISE EXCEPTION 'NOT_RESPONSIBLE';
        END IF;

        UPDATE payments
        SET responsible_user_id = p_to_user_id,
            responsible_since = v_now,
            updated_at = v_now
        WHERE id = v_row.id;

        INSERT INTO receivable_handovers
            (payment_id, from_user_id, to_user_id, amount, status, notes, created_at)
        VALUES
            (v_row.id, p_actor_id, p_to_user_id, v_row.total_payment,
             'handed_over', COALESCE(p_notes, ''), v_now);

        v_count := v_count + 1;
        v_total := v_total + v_row.total_payment;
    END LOOP;

    RETURN QUERY SELECT v_count, v_total;
END; $$;

CREATE OR REPLACE FUNCTION "__SP__MarkPaymentReceived"(p_payment_id UUID, p_user_id UUID)
RETURNS VOID LANGUAGE plpgsql AS $$
BEGIN
    IF p_user_id IS NULL THEN
        RETURN;
    END IF;
    UPDATE payments
    SET received_by = p_user_id,
        received_at = now(),
        responsible_user_id = NULL,
        responsible_since = NULL,
        updated_at = now()
    WHERE id = p_payment_id;
    UPDATE receivable_handovers
    SET status = 'collected', collected_at = now()
    WHERE payment_id = p_payment_id AND status = 'handed_over';
END; $$;

-- ── Laporan setoran ────────────────────────────────────────────────────────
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
    WHERE deposit_type = p_type AND created_at >= p_start AND created_at < p_end;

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
    WHERE d.created_at >= p_start AND d.created_at < p_end
      AND (p_type IS NULL OR p_type = '' OR d.deposit_type = p_type)
    GROUP BY d.id, fu.full_name, tu.full_name, cu.full_name
    ORDER BY d.created_at DESC
    LIMIT 500;
$$;

CREATE OR REPLACE FUNCTION "__SP__DepositReportHandovers"(
    p_start TIMESTAMPTZ, p_end TIMESTAMPTZ
) RETURNS TABLE(
    id UUID, payment_id UUID, amount NUMERIC, status VARCHAR, notes TEXT,
    from_name VARCHAR, to_name VARCHAR, created_at TIMESTAMPTZ, collected_at TIMESTAMPTZ
)
LANGUAGE sql AS $$
    SELECT h.id, h.payment_id, h.amount, h.status, h.notes,
           COALESCE(fu.full_name, ''), tu.full_name,
           h.created_at, h.collected_at
    FROM receivable_handovers h
    LEFT JOIN users fu ON fu.id = h.from_user_id
    JOIN users tu ON tu.id = h.to_user_id
    WHERE h.created_at >= p_start AND h.created_at < p_end
    ORDER BY h.created_at DESC
    LIMIT 500;
$$;
