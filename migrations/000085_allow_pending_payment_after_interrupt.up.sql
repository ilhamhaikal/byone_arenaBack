-- 000085_allow_pending_payment_after_interrupt.up.sql
-- Piutang/pending payment pada sesi interrupted/recovered tetap bisa dilunasi.

CREATE OR REPLACE FUNCTION "__SP__ConfirmExtendPayment"(p_payment_id uuid, p_cash_received numeric DEFAULT NULL::numeric) RETURNS TABLE(payment_id uuid, payment_status character varying, paid_at timestamp with time zone, total_payment numeric, cash_received numeric, change_amount numeric)
    LANGUAGE plpgsql
    AS $$
DECLARE
    v_payment payments%ROWTYPE;
    v_now TIMESTAMPTZ:=NOW();
    v_pending BIGINT;
    v_console_id UUID;
    v_cash NUMERIC(10,2);
    v_change NUMERIC(10,2);
    v_session_status VARCHAR;
BEGIN
    SELECT * INTO v_payment FROM payments WHERE payments.id=p_payment_id FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'PAYMENT_NOT_FOUND'; END IF;
    IF v_payment.payment_status!='pending' THEN RAISE EXCEPTION 'PAYMENT_NOT_PENDING'; END IF;

    IF v_payment.session_id IS NOT NULL THEN
        SELECT s.status INTO v_session_status FROM sessions s WHERE s.id=v_payment.session_id;
        -- Pembayaran pending adalah piutang yang sudah terjadi. Sesi yang
        -- terputus/disimpan tetap boleh dilunasi; hanya sesi batal yang tidak.
        IF v_session_status = 'cancelled' THEN
            RAISE EXCEPTION 'SESSION_NOT_BILLABLE: %', v_session_status;
        END IF;
    END IF;

    IF p_cash_received IS NOT NULL THEN
        IF p_cash_received<v_payment.total_payment THEN
            RAISE EXCEPTION 'INSUFFICIENT_CASH: butuh Rp %.0f',v_payment.total_payment;
        END IF;
        v_cash:=p_cash_received;
        v_change:=p_cash_received-v_payment.total_payment;
    ELSE
        -- Tanpa input cash: untuk cash anggap uang pas; non-cash pakai nilai tersimpan.
        IF v_payment.payment_method='cash' THEN
            v_cash:=v_payment.total_payment;
            v_change:=0;
        ELSE
            v_cash:=v_payment.cash_received;
            v_change:=v_payment.change_amount;
        END IF;
    END IF;

    UPDATE payments SET payment_status='paid',paid_at=v_now,cash_received=v_cash,change_amount=v_change,updated_at=v_now
     WHERE payments.id=p_payment_id;

    SELECT COUNT(*) INTO v_pending FROM payments
     WHERE payments.session_id=v_payment.session_id AND payments.payment_status='pending';
    IF v_pending=0 THEN
        SELECT s.console_id INTO v_console_id FROM sessions s WHERE s.id=v_payment.session_id;
        IF v_console_id IS NOT NULL THEN
            UPDATE tv_notifications SET is_active=false,updated_at=v_now
             WHERE title='Pembayaran Tertunda' AND is_active=true
               AND (target_all=true OR target_console_ids::jsonb@>to_jsonb(v_console_id::TEXT));
        END IF;
    END IF;

    RETURN QUERY SELECT p_payment_id,'paid'::VARCHAR,v_now,v_payment.total_payment,v_cash,v_change;
END;
$$;

CREATE OR REPLACE FUNCTION "__SP__ConfirmSessionPendingPayments"(p_session_id uuid, p_cash_received numeric) RETURNS TABLE(session_id uuid, confirmed_count integer, total_paid numeric, cash_received numeric, change_amount numeric)
    LANGUAGE plpgsql
    AS $$
DECLARE
    v_total NUMERIC(10,2);
    v_count INT;
    v_change NUMERIC(10,2);
    v_now TIMESTAMPTZ:=NOW();
    v_last_payment_id UUID;
    v_console_id UUID;
    v_session_status VARCHAR;
BEGIN
    SELECT s.status INTO v_session_status FROM sessions s WHERE s.id=p_session_id;
    -- Pembayaran pending adalah piutang yang sudah terjadi. Sesi yang
    -- terputus/disimpan tetap boleh dilunasi; hanya sesi batal yang tidak.
    IF v_session_status = 'cancelled' THEN
        RAISE EXCEPTION 'SESSION_NOT_BILLABLE: %', v_session_status;
    END IF;

    PERFORM 1 FROM payments p
     WHERE p.session_id=p_session_id AND p.payment_status='pending' FOR UPDATE;
    SELECT COALESCE(SUM(p.total_payment),0),COUNT(*) INTO v_total,v_count
      FROM payments p
     WHERE p.session_id=p_session_id AND p.payment_status='pending';
    IF v_count=0 THEN RAISE EXCEPTION 'NO_PENDING_PAYMENT'; END IF;
    IF p_cash_received<v_total THEN
        RAISE EXCEPTION 'INSUFFICIENT_CASH: butuh Rp %.0f',v_total;
    END IF;
    v_change:=p_cash_received-v_total;

    -- Pilih satu payment yang menampung uang cash/kembalian. Payment lain
    -- di-set 0 agar jumlah cash_received tidak melebihi uang yang diterima.
    SELECT p.id INTO v_last_payment_id FROM payments p
     WHERE p.session_id=p_session_id AND p.payment_status='pending'
     ORDER BY p.created_at DESC, p.id DESC
     LIMIT 1;

    UPDATE payments p SET payment_status='paid',paid_at=v_now,cash_received=0,change_amount=0,updated_at=v_now
     WHERE p.session_id=p_session_id AND p.payment_status='pending';

    UPDATE payments p SET cash_received=p_cash_received,change_amount=v_change,updated_at=v_now
     WHERE p.id=v_last_payment_id;

    SELECT s.console_id INTO v_console_id FROM sessions s WHERE s.id=p_session_id;
    IF v_console_id IS NOT NULL THEN
        UPDATE tv_notifications SET is_active=false,updated_at=v_now
         WHERE title='Pembayaran Tertunda' AND is_active=true
           AND (target_all=true OR target_console_ids::jsonb@>to_jsonb(v_console_id::TEXT));
    END IF;

    RETURN QUERY SELECT p_session_id,v_count,v_total,p_cash_received,v_change;
END;
$$;
