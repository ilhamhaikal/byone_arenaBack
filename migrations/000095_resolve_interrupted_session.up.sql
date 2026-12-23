-- 000095_resolve_interrupted_session.up.sql
-- Kasir/admin dapat menyelesaikan atau membatalkan sesi yang waktunya disimpan
-- (status interrupted), untuk Umum maupun Member.

CREATE OR REPLACE FUNCTION "__SP__ResolveInterruptedSession"(
    p_session_id uuid,
    p_action text
) RETURNS TABLE(session_id uuid, session_status character varying, remaining_minutes integer, message text)
    LANGUAGE plpgsql
    AS $$
DECLARE
    v_session sessions%ROWTYPE;
    v_now TIMESTAMPTZ := NOW();
    v_action TEXT := LOWER(TRIM(COALESCE(p_action, '')));
    v_status VARCHAR;
    v_message TEXT;
BEGIN
    SELECT * INTO v_session FROM sessions WHERE id = p_session_id FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'SESSION_NOT_FOUND';
    END IF;
    IF v_session.status <> 'interrupted' THEN
        RAISE EXCEPTION 'SESSION_NOT_INTERRUPTED: %', v_session.status;
    END IF;
    IF v_action NOT IN ('complete', 'cancel') THEN
        RAISE EXCEPTION 'INVALID_ACTION';
    END IF;

    IF v_action = 'cancel' THEN
        -- Piutang pending tidak boleh tertinggal pada sesi yang dibatalkan.
        DELETE FROM payments
         WHERE payments.session_id = p_session_id AND payment_status = 'pending';
        UPDATE sessions
           SET status = 'cancelled',
               remaining_minutes = 0,
               saved_time_expires_at = NULL,
               end_time = COALESCE(end_time, v_now),
               updated_at = v_now
         WHERE id = p_session_id;
        v_status := 'cancelled';
        v_message := 'Waktu simpan dibatalkan. Pembayaran yang sudah lunas tetap tercatat.';
    ELSE
        UPDATE sessions
           SET status = 'completed',
               remaining_minutes = 0,
               saved_time_expires_at = NULL,
               end_time = COALESCE(end_time, v_now),
               updated_at = v_now
         WHERE id = p_session_id;
        v_status := 'completed';
        v_message := 'Sesi ditandai selesai.';
    END IF;

    -- Konsol kembali tersedia bila tidak ada sesi aktif lain.
    UPDATE consoles c
       SET status = 'available',
           screen_status = 'off',
           manual_live = FALSE,
           updated_at = v_now
     WHERE c.id = v_session.console_id
       AND NOT EXISTS (
           SELECT 1 FROM sessions s2
            WHERE s2.console_id = c.id AND s2.status = 'active'
       );

    RETURN QUERY SELECT p_session_id, v_status, 0, v_message;
END;
$$;
