-- 000086_cancel_session_no_charge.up.sql
-- Sesi aktif yang dibatalkan tanpa pembayaran tidak boleh meninggalkan tagihan.

CREATE OR REPLACE FUNCTION "__SP__CancelSession"(p_session_id uuid) RETURNS void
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

    -- Sesi yang sudah punya pembayaran lunas tidak bisa dibatalkan begitu saja;
    -- gunakan alur refund agar kas/report tetap konsisten.
    IF EXISTS (
        SELECT 1 FROM payments
         WHERE session_id = p_session_id AND payment_status = 'paid'
    ) THEN
        RAISE EXCEPTION 'SESSION_ALREADY_PAID';
    END IF;

    DELETE FROM payments
    WHERE session_id = p_session_id AND payment_status = 'pending';

    v_elapsed := GREATEST(
        EXTRACT(EPOCH FROM (v_now - (SELECT start_time FROM sessions WHERE id=p_session_id)))::INT / 60,
        0);

    UPDATE sessions
       SET status='cancelled',
           end_time=v_now,
           duration_minutes=v_elapsed,
           total_price=0,
           updated_at=v_now
     WHERE id=p_session_id;
    UPDATE consoles SET status='available', updated_at=v_now WHERE id=v_console_id;
END; $$;
