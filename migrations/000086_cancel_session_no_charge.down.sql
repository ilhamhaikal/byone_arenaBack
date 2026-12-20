-- 000086_cancel_session_no_charge.down.sql

CREATE OR REPLACE FUNCTION "__SP__CancelSession"(p_session_id uuid) RETURNS void
    LANGUAGE plpgsql
    AS $$
DECLARE
    v_console_id UUID;
    v_status VARCHAR;
BEGIN
    SELECT console_id, status INTO v_console_id, v_status
    FROM sessions WHERE id = p_session_id FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'SESSION_NOT_FOUND';
    END IF;
    IF v_status != 'active' THEN
        RAISE EXCEPTION 'SESSION_NOT_ACTIVE: %', v_status;
    END IF;

    DELETE FROM payments
    WHERE session_id = p_session_id AND payment_status = 'pending';

    UPDATE sessions SET status='cancelled', updated_at=NOW() WHERE id=p_session_id;
    UPDATE consoles SET status='available', updated_at=NOW() WHERE id=v_console_id;
END; $$;
