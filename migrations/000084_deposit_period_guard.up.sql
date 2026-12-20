-- 000084_deposit_period_guard.up.sql
-- Ambil periode setoran admin terakhir berdasarkan period_end, bukan created_at.

CREATE OR REPLACE FUNCTION "__SP__DepositLastConfirmedEnd"(p_admin_id uuid, p_type text) RETURNS timestamp with time zone
    LANGUAGE sql
    AS $$
    SELECT period_end FROM cash_deposits
    WHERE level = 'admin_superadmin' AND status = 'confirmed'
      AND from_user_id = p_admin_id AND deposit_type = p_type
    ORDER BY period_end DESC, created_at DESC LIMIT 1;
$$;
