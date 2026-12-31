-- 000118_end_open_session_payment.up.sql
-- Sesi tanpa jam dibayar langsung saat diakhiri. Tagihan dihitung dari waktu
-- efektif (pause tidak dihitung), dibulatkan ke atas Rp500, lalu dicatat
-- sebagai pembayaran lunas. Tidak ada baris pending yang tertinggal.

CREATE OR REPLACE FUNCTION "__SP__EndOpenSession"(
    p_session_id uuid,
    p_cash_received numeric,
    p_payment_method varchar
) RETURNS TABLE(
    session_id uuid,
    session_status character varying,
    total_price numeric,
    duration_minutes integer,
    payment_id uuid,
    payment_method character varying,
    payment_status character varying,
    cash_received numeric,
    change_amount numeric,
    paid_at timestamp with time zone
)
    LANGUAGE plpgsql
    AS $$
DECLARE
    v_session         sessions%ROWTYPE;
    v_now             TIMESTAMPTZ := NOW();
    v_pause_seconds   INT := 0;
    v_duration_min    INT;
    v_total_price     NUMERIC(10,2);
    v_cash_received   NUMERIC(10,2);
    v_change          NUMERIC(10,2);
    v_method          VARCHAR;
    v_payment_id      UUID;
BEGIN
    SELECT * INTO v_session FROM sessions WHERE id = p_session_id FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'SESSION_NOT_FOUND';
    END IF;
    IF v_session.status <> 'active' THEN
        RAISE EXCEPTION 'SESSION_NOT_ACTIVE: %', v_session.status;
    END IF;
    IF NOT COALESCE(v_session.is_open_ended, FALSE) THEN
        RAISE EXCEPTION 'SESSION_NOT_OPEN_ENDED';
    END IF;

    v_pause_seconds := COALESCE(v_session.paused_seconds, 0);
    IF v_session.paused_at IS NOT NULL THEN
        v_pause_seconds := v_pause_seconds
            + GREATEST(EXTRACT(EPOCH FROM (v_now - v_session.paused_at))::INT, 0);
    END IF;

    v_duration_min := GREATEST(
        (EXTRACT(EPOCH FROM (v_now - v_session.start_time))::INT - v_pause_seconds) / 60,
        1
    );

    SELECT pc.base_amount INTO v_total_price
      FROM "__SP__CalculatePrice"(v_session.console_id, v_duration_min) pc;
    v_total_price := CEIL(COALESCE(v_total_price, 0) / 500.0) * 500;

    v_method := LOWER(COALESCE(NULLIF(TRIM(p_payment_method), ''), 'cash'));
    IF v_method NOT IN ('cash', 'qris', 'transfer') THEN
        RAISE EXCEPTION 'INVALID_PAYMENT_METHOD';
    END IF;

    IF v_method = 'cash' THEN
        IF p_cash_received IS NULL OR p_cash_received < v_total_price THEN
            RAISE EXCEPTION 'INSUFFICIENT_CASH: butuh Rp %', v_total_price::INT;
        END IF;
        v_cash_received := p_cash_received;
        v_change := p_cash_received - v_total_price;
    ELSE
        v_cash_received := v_total_price;
        v_change := 0;
    END IF;

    v_payment_id := uuid_generate_v4();
    INSERT INTO payments (
        id, session_id, amount, discount_amount, auto_discount_amount,
        total_payment, payment_method, payment_status, cash_received,
        change_amount, notes, paid_at, created_at, updated_at, payment_kind
    ) VALUES (
        v_payment_id, p_session_id, v_total_price, 0, 0,
        v_total_price, v_method, 'paid', v_cash_received,
        v_change, 'Tagihan sesi tanpa jam', v_now, v_now, v_now, 'rental'
    );

    UPDATE sessions
       SET end_time = v_now,
           duration_minutes = v_duration_min,
           total_price = v_total_price,
           status = 'completed',
           paused_at = NULL,
           updated_at = v_now
     WHERE sessions.id = p_session_id;

    UPDATE consoles
       SET status = 'available', updated_at = v_now
     WHERE consoles.id = v_session.console_id;

    INSERT INTO tv_activity_logs
        (id, console_id, event, session_id, is_authorized, duration_minutes, created_at)
    VALUES
        (uuid_generate_v4(), v_session.console_id, 'off', p_session_id,
         TRUE, v_duration_min, v_now);

    RETURN QUERY SELECT p_session_id, 'completed'::VARCHAR, v_total_price,
        v_duration_min, v_payment_id, v_method::VARCHAR, 'paid'::VARCHAR,
        v_cash_received, v_change, v_now;
END;
$$;
