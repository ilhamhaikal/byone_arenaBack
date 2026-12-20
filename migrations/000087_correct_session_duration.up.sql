-- 000087_correct_session_duration.up.sql
-- Koreksi durasi bisa naik/turun dan menghapus bonus promo yang salah.

CREATE OR REPLACE FUNCTION "__SP__ChangeSessionDuration"(p_session_id uuid, p_new_duration_minutes integer) RETURNS TABLE(session_id uuid, booked_duration_minutes integer, requested_duration_minutes integer, end_scheduled_at timestamp with time zone, total_price numeric, pending_amount numeric, old_total_price numeric, old_duration_minutes integer, message text)
    LANGUAGE plpgsql
    AS $$
DECLARE
    v_session       sessions%ROWTYPE;
    v_now           TIMESTAMPTZ := NOW();
    v_elapsed_min   INT;
    v_effective_duration INT;
    v_grace_minutes INT := 10;
    v_new_total     NUMERIC(10,2);
    v_old_total     NUMERIC(10,2);
    v_old_duration  INT;
    v_paid_total    NUMERIC(10,2) := 0;
    v_pending_total NUMERIC(10,2) := 0;
    v_pending_count INT := 0;
    v_diff          NUMERIC(10,2):=0;
    v_take          NUMERIC(10,2);
    v_new_end       TIMESTAMPTZ;
    v_pay           RECORD;
    v_latest        UUID;
    v_message       TEXT;
BEGIN
    SELECT * INTO v_session FROM sessions
     WHERE sessions.id = p_session_id
     FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'SESSION_NOT_FOUND';
    END IF;
    IF v_session.status <> 'active' THEN
        RAISE EXCEPTION 'SESSION_NOT_ACTIVE: %', v_session.status;
    END IF;
    IF COALESCE(v_session.is_package, FALSE) THEN
        RAISE EXCEPTION 'SESSION_PACKAGE';
    END IF;
    IF p_new_duration_minutes IS NULL OR p_new_duration_minutes < 1
       OR p_new_duration_minutes > 10080 THEN
        RAISE EXCEPTION 'DURATION_INVALID';
    END IF;

    v_elapsed_min := GREATEST(
        EXTRACT(EPOCH FROM (v_now - v_session.start_time))::INT / 60, 0);
    -- Toleransi 10 menit untuk koreksi tepat setelah durasi terlewati.
    IF p_new_duration_minutes + v_grace_minutes < v_elapsed_min THEN
        RAISE EXCEPTION 'DURATION_LESS_THAN_ELAPSED: %', v_elapsed_min;
    END IF;
    v_effective_duration := GREATEST(p_new_duration_minutes, v_elapsed_min);

    -- Bank waktu / poin tidak bisa dikoreksi di sini karena harus
    -- mengembalikan saldo member. Promo bonus boleh dikoreksi/dihapus.
    IF COALESCE(v_session.time_bank_minutes_used, 0) <> 0
       OR COALESCE(v_session.bonus_minutes_from_points, 0) <> 0 THEN
        RAISE EXCEPTION 'DURATION_CHANGE_NOT_SUPPORTED';
    END IF;

    SELECT COALESCE(SUM(total_payment), 0) INTO v_paid_total
      FROM payments
     WHERE payments.session_id = p_session_id AND payment_status = 'paid';
    IF v_paid_total > 0 THEN
        RAISE EXCEPTION 'SESSION_ALREADY_PAID';
    END IF;

    SELECT COALESCE(SUM(total_payment), 0), COUNT(*)
      INTO v_pending_total, v_pending_count
      FROM payments
     WHERE payments.session_id = p_session_id AND payment_status = 'pending';
    IF EXISTS (
        SELECT 1 FROM payments
         WHERE payments.session_id = p_session_id AND payment_status = 'pending'
           AND (voucher_id IS NOT NULL OR discount_amount <> 0
                OR auto_discount_amount <> 0)
    ) THEN
        RAISE EXCEPTION 'DURATION_CHANGE_NOT_SUPPORTED';
    END IF;

    SELECT pc.base_amount INTO v_new_total
      FROM "__SP__CalculatePrice"(v_session.console_id, p_new_duration_minutes) pc;

    v_old_total := COALESCE(v_session.total_price, 0);
    v_old_duration := v_session.booked_duration_minutes;
    v_new_end := v_session.start_time
                 + (v_effective_duration * INTERVAL '1 minute');

    UPDATE sessions
       SET booked_duration_minutes = p_new_duration_minutes,
           paid_duration_minutes = p_new_duration_minutes,
           end_scheduled_at = v_new_end,
           total_price = v_new_total,
           promo_bonus_minutes = 0,
           promo_apply_count = 0,
           promo_rule_id = NULL,
           promo_applied_at = NULL,
           updated_at = v_now
     WHERE id = p_session_id;

    -- Selisih tagihan: tambah/kurangi payment pending. Mode ini hanya untuk
    -- sesi yang belum dibayar.
    v_diff := v_new_total - v_pending_total;
    IF v_diff > 0 THEN
        IF v_pending_count > 0 THEN
            SELECT id INTO v_latest FROM payments
             WHERE session_id=p_session_id AND payment_status='pending'
             ORDER BY created_at DESC, id DESC LIMIT 1;
            UPDATE payments
               SET amount = amount + v_diff,
                   total_payment = total_payment + v_diff,
                   notes = COALESCE(notes,'') || ' [koreksi durasi]',
                   updated_at = v_now
             WHERE id = v_latest;
        ELSE
            INSERT INTO payments(session_id,amount,discount_amount,auto_discount_amount,total_payment,payment_method,payment_status,cash_received,change_amount,notes,created_at,updated_at)
            VALUES(p_session_id,v_diff,0,0,v_diff,'cash','pending',0,0,'Koreksi durasi',v_now,v_now);
        END IF;
    ELSIF v_diff < 0 THEN
        v_take := -v_diff;
        FOR v_pay IN
            SELECT id, total_payment
              FROM payments
             WHERE payments.session_id = p_session_id AND payment_status = 'pending'
             ORDER BY created_at DESC
        LOOP
            EXIT WHEN v_take <= 0;
            IF v_take >= v_pay.total_payment THEN
                UPDATE payments
                   SET amount=0,total_payment=0,payment_status='refunded',
                       notes=COALESCE(notes,'') || ' [koreksi durasi]',
                       updated_at=v_now
                 WHERE id=v_pay.id;
                v_take := v_take - v_pay.total_payment;
            ELSE
                UPDATE payments
                   SET amount=amount-v_take,total_payment=total_payment-v_take,
                       notes=COALESCE(notes,'') || ' [koreksi durasi]',
                       updated_at=v_now
                 WHERE id=v_pay.id;
                v_take := 0;
            END IF;
        END LOOP;
    END IF;

    v_message := 'Durasi dikoreksi dari ' || v_old_duration || ' menit menjadi '
              || p_new_duration_minutes || ' menit. Tagihan baru Rp '
              || v_new_total::TEXT || '.';
    IF COALESCE(v_session.promo_bonus_minutes,0) > 0 THEN
        v_message := v_message || ' Bonus promo dihapus.';
    END IF;

    RETURN QUERY SELECT p_session_id, p_new_duration_minutes,
                        p_new_duration_minutes, v_new_end,
                        v_new_total, GREATEST(v_new_total,0), v_old_total,
                        v_old_duration, v_message;
END;
$$;
