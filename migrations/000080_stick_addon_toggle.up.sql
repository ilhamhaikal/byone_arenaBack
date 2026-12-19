-- 000080_stick_addon_toggle.up.sql
-- Saklar global untuk mengaktifkan/menonaktifkan fitur tambah stik.

INSERT INTO public.app_settings(key,value,updated_at)
VALUES ('extra_stick_enabled','true',NOW())
ON CONFLICT (key) DO NOTHING;

CREATE OR REPLACE FUNCTION "__SP__AddSessionStick"(p_session_id uuid, p_quantity integer DEFAULT 1, p_cash_received numeric DEFAULT 0, p_notes text DEFAULT NULL::text) RETURNS TABLE(session_id uuid, console_id uuid, included_sticks integer, extra_stick_count integer, total_stick_count integer, extra_stick_price numeric, extra_stick_amount numeric, payment_id uuid, payment_amount numeric, payment_cash_received numeric, payment_change numeric, payment_paid_at timestamp with time zone, message character varying)
    LANGUAGE plpgsql
    AS $$
DECLARE
    v_session sessions%ROWTYPE;
    v_console consoles%ROWTYPE;
    v_qty INT;
    v_unit_price NUMERIC(10,2):=0;
    v_enabled BOOLEAN:=TRUE;
    v_price NUMERIC(10,2);
    v_change NUMERIC(10,2);
    v_payment_id UUID;
    v_new_count INT;
    v_new_amount NUMERIC(10,2);
    v_now TIMESTAMPTZ:=NOW();
BEGIN
    v_qty:=COALESCE(p_quantity,1);
    IF v_qty<1 THEN RAISE EXCEPTION 'INVALID_QUANTITY'; END IF;
    IF v_qty>10 THEN RAISE EXCEPTION 'QUANTITY_TOO_LARGE'; END IF;

    SELECT * INTO v_session FROM sessions WHERE sessions.id=p_session_id FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'SESSION_NOT_FOUND'; END IF;
    IF v_session.status!='active' THEN RAISE EXCEPTION 'SESSION_NOT_ACTIVE'; END IF;

    SELECT * INTO v_console FROM consoles WHERE consoles.id=v_session.console_id;
    IF NOT FOUND THEN RAISE EXCEPTION 'CONSOLE_NOT_FOUND'; END IF;

    -- Saklar global: tambah stik bisa diaktifkan/dinonaktifkan admin.
    SELECT COALESCE(NULLIF(TRIM(value),''),'true')::BOOLEAN
      INTO v_enabled
      FROM app_settings WHERE key='extra_stick_enabled';
    IF NOT COALESCE(v_enabled,TRUE) THEN RAISE EXCEPTION 'STICK_DISABLED'; END IF;

    -- Harga stik bersifat global (app_settings), bukan per konsol.
    SELECT COALESCE(NULLIF(TRIM(value),''),'1000')::NUMERIC
      INTO v_unit_price
      FROM app_settings WHERE key='extra_stick_price';
    IF v_unit_price IS NULL THEN v_unit_price:=1000; END IF;
    v_price:=v_unit_price*v_qty;
    IF v_price<=0 THEN RAISE EXCEPTION 'STICK_PRICE_NOT_SET'; END IF;
    IF p_cash_received IS NULL OR p_cash_received<v_price THEN
        RAISE EXCEPTION 'INSUFFICIENT_CASH: butuh Rp %.0f',v_price;
    END IF;

    v_change:=p_cash_received-v_price;
    v_payment_id:=uuid_generate_v4();
    INSERT INTO payments(id,session_id,amount,discount_amount,auto_discount_amount,total_payment,payment_method,payment_status,cash_received,change_amount,notes,paid_at,created_at,updated_at,payment_kind)
    VALUES(v_payment_id,p_session_id,v_price,0,0,v_price,'cash','paid',p_cash_received,v_change,
           COALESCE(NULLIF(TRIM(p_notes),''),'Tambah stik'),v_now,v_now,v_now,'stick');

    UPDATE sessions s
       SET extra_stick_count=COALESCE(s.extra_stick_count,0)+v_qty,
           extra_stick_amount=COALESCE(s.extra_stick_amount,0)+v_price,
           updated_at=v_now
     WHERE s.id=p_session_id;

    SELECT s.extra_stick_count,s.extra_stick_amount
      INTO v_new_count,v_new_amount
      FROM sessions s WHERE s.id=p_session_id;

    RETURN QUERY SELECT p_session_id,v_session.console_id,COALESCE(v_console.included_sticks,2),
        v_new_count,COALESCE(v_console.included_sticks,2)+v_new_count,
        v_unit_price,v_new_amount,
        v_payment_id,v_price,p_cash_received,v_change,v_now,
        ('Stik ditambahkan: +'||v_qty::TEXT||' (total '||(COALESCE(v_console.included_sticks,2)+v_new_count)::TEXT||' stik)')::VARCHAR;
END;
$$;
