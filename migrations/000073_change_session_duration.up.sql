-- 000073_change_session_duration.up.sql
-- Ubah (kurangi) durasi sesi aktif yang belum dibayar dan sesuaikan tagihan
-- pending. Dipakai saat pelanggan berubah pikiran, mis. booking 2 jam lalu
-- ingin 1 jam sehingga tagihan harus Rp 5.000, bukan Rp 10.000.
--
-- Fitur ini sengaja dibatasi untuk sesi:
--   - aktif, bukan paket
--   - belum ada pembayaran 'paid'
--   - memiliki pembayaran 'pending'
--   - tanpa bank waktu / poin / promo / voucher / diskon
-- Sesi yang sudah dibayar atau memakai bonus harus memakai alur refund /
-- simpan waktu yang sudah ada.
DROP FUNCTION IF EXISTS "__SP__ChangeSessionDuration"(UUID, INT);

CREATE OR REPLACE FUNCTION "__SP__ChangeSessionDuration"(
    p_session_id UUID,
    p_new_duration_minutes INT
)
RETURNS TABLE(
    session_id UUID,
    booked_duration_minutes INT,
    requested_duration_minutes INT,
    end_scheduled_at TIMESTAMPTZ,
    total_price NUMERIC,
    pending_amount NUMERIC,
    old_total_price NUMERIC,
    old_duration_minutes INT,
    message TEXT
)
LANGUAGE plpgsql AS $$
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
    v_reduce        NUMERIC(10,2);
    v_take          NUMERIC(10,2);
    v_new_end       TIMESTAMPTZ;
    v_pay           RECORD;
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
    -- Toleransi 10 menit: kasir sering mengubah durasi tepat setelah waktu
    -- yang diminta terlewati sedikit. Durasi efektif tetap >= elapsed agar
    -- sesi tidak langsung dianggap overtime, tetapi tagihan dihitung dari
    -- durasi yang diminta (mis. minta 60 menit → tetap Rp 5.000).
    IF p_new_duration_minutes + v_grace_minutes < v_elapsed_min THEN
        RAISE EXCEPTION 'DURATION_LESS_THAN_ELAPSED: %', v_elapsed_min;
    END IF;
    IF p_new_duration_minutes >= v_session.booked_duration_minutes THEN
        RAISE EXCEPTION 'DURATION_NOT_REDUCED';
    END IF;
    v_effective_duration := GREATEST(p_new_duration_minutes, v_elapsed_min);

    -- Sesi dengan bank waktu / poin / promo / diskon tidak diubah di sini;
    -- perhitungan bonusnya harus lewat alur aslinya.
    IF COALESCE(v_session.time_bank_minutes_used, 0) <> 0
       OR COALESCE(v_session.bonus_minutes_from_points, 0) <> 0
       OR COALESCE(v_session.promo_bonus_minutes, 0) <> 0 THEN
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
    IF v_pending_count = 0 OR v_pending_total <= 0 THEN
        RAISE EXCEPTION 'NO_PENDING_PAYMENT';
    END IF;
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

    IF v_new_total >= v_pending_total THEN
        RAISE EXCEPTION 'DURATION_CHANGE_NOT_SUPPORTED';
    END IF;
    v_reduce := v_pending_total - v_new_total;
    v_new_end := v_session.start_time
                 + (v_effective_duration * INTERVAL '1 minute');

    UPDATE sessions
       SET booked_duration_minutes = v_effective_duration,
           paid_duration_minutes = v_effective_duration,
           end_scheduled_at = v_new_end,
           total_price = v_new_total,
           updated_at = v_now
     WHERE id = p_session_id;

    -- Kurangi payment pending dari yang paling baru. Payment yang habis
    -- dikurangi menjadi status refunded (amount 0) agar riwayat tetap ada.
    FOR v_pay IN
        SELECT id, total_payment
          FROM payments
         WHERE payments.session_id = p_session_id AND payment_status = 'pending'
         ORDER BY created_at DESC
    LOOP
        EXIT WHEN v_reduce <= 0;
        v_take := LEAST(v_pay.total_payment, v_reduce);
        IF v_take >= v_pay.total_payment THEN
            UPDATE payments
               SET amount = 0,
                   total_payment = 0,
                   payment_status = 'refunded',
                   notes = COALESCE(notes, '') || ' [durasi diubah]',
                   updated_at = v_now
             WHERE id = v_pay.id;
        ELSE
            UPDATE payments
               SET amount = amount - v_take,
                   total_payment = total_payment - v_take,
                   notes = COALESCE(notes, '') || ' [durasi diubah]',
                   updated_at = v_now
             WHERE id = v_pay.id;
        END IF;
        v_reduce := v_reduce - v_take;
    END LOOP;

    v_message := 'Durasi diubah dari ' || v_old_duration || ' menit menjadi '
              || p_new_duration_minutes || ' menit. Tagihan baru Rp '
              || v_new_total::TEXT || '.';

    RETURN QUERY SELECT p_session_id, v_effective_duration,
                        p_new_duration_minutes, v_new_end,
                        v_new_total, v_new_total, v_old_total,
                        v_old_duration, v_message;
END;
$$;