-- 000106_cancel_session_total_price.up.sql
-- Saat membatalkan sesi dengan tagihan dipertahankan, total_price harus
-- mencerminkan total piutang pending. Bila tidak ada pending, total 0.
CREATE OR REPLACE FUNCTION "__SP__CancelSession"(
    p_session_id uuid,
    p_write_off boolean DEFAULT true
) RETURNS void
    LANGUAGE plpgsql
    AS $$
DECLARE
    v_console_id UUID;
    v_status VARCHAR;
    v_now TIMESTAMPTZ := NOW();
    v_elapsed INT;
BEGIN
    SELECT console_id, status INTO v_console_id, v_status
    FROM sessions WHERE id = p_session_id FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'SESSION_NOT_FOUND';
    END IF;
    IF v_status != 'active' THEN
        RAISE EXCEPTION 'SESSION_NOT_ACTIVE: %', v_status;
    END IF;

    IF EXISTS (
        SELECT 1 FROM payments
         WHERE session_id = p_session_id AND payment_status = 'paid'
    ) THEN
        RAISE EXCEPTION 'SESSION_ALREADY_PAID';
    END IF;

    IF p_write_off THEN
        DELETE FROM payments
        WHERE session_id = p_session_id AND payment_status = 'pending';
    END IF;

    v_elapsed := GREATEST(
        EXTRACT(EPOCH FROM (v_now - (SELECT start_time FROM sessions WHERE id=p_session_id)))::INT / 60,
        0);

    UPDATE sessions
       SET status='cancelled',
           end_time=v_now,
           duration_minutes=v_elapsed,
           total_price = CASE
               WHEN p_write_off THEN 0
               ELSE COALESCE((
                   SELECT SUM(p.total_payment)
                     FROM payments p
                    WHERE p.session_id = p_session_id
                      AND p.payment_status = 'pending'
               ), 0)
           END,
           updated_at=v_now
     WHERE id=p_session_id;
    UPDATE consoles SET status='available', updated_at=v_now WHERE id=v_console_id;
END; $$;
