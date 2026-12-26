-- 000102_allow_save_recovered_session.up.sql
-- Sesi hasil pemulihan memakai voucher GRATIS: total_payment = 0, tetapi
-- paid_duration_minutes tetap berisi menit yang dipulihkan. Sesi seperti ini
-- harus bisa disimpan waktunya lagi (dan tetap aman bila TV mati/listrik
-- mati), tanpa mengubah aturan sesi gratis biasa.
--
-- Perubahan:
--   * SaveNonMemberTime: izinkan simpan bila recovered_from_session_id terisi
--     meskipun total pembayaran 0. Pembayaran pending tetap diblokir.
--   * InterruptSession: hitung sisa menit untuk sesi recovered, bukan 0.

CREATE OR REPLACE FUNCTION "__SP__SaveNonMemberTime"(p_session_id uuid, p_reason text DEFAULT 'saved_by_admin'::text)
 RETURNS TABLE(saved boolean, reason text, session_id uuid, console_id uuid, remaining_minutes integer, expires_at timestamp with time zone)
 LANGUAGE plpgsql
AS $function$
DECLARE
    v_session   sessions%ROWTYPE;
    v_is_member BOOLEAN := FALSE;
    v_pending   BOOLEAN := FALSE;
    v_paid      NUMERIC(10,2) := 0;
    v_now       TIMESTAMPTZ := NOW();
    v_duration  INT;
    v_paid_min  INT;
    v_elapsed   INT;
    v_remaining INT;
    v_expires   TIMESTAMPTZ;
BEGIN
    SELECT * INTO v_session FROM sessions WHERE sessions.id = p_session_id FOR UPDATE;
    IF NOT FOUND THEN
        RETURN QUERY SELECT FALSE, 'not_found'::TEXT, NULL::UUID, NULL::UUID, 0, NULL::TIMESTAMPTZ;
        RETURN;
    END IF;

    IF v_session.status <> 'active' THEN
        RETURN QUERY SELECT FALSE, 'not_active'::TEXT, v_session.id, v_session.console_id, 0, NULL::TIMESTAMPTZ;
        RETURN;
    END IF;

    IF v_session.customer_id IS NOT NULL THEN
        SELECT COALESCE(is_member, FALSE) INTO v_is_member
          FROM customers WHERE customers.id = v_session.customer_id;
    END IF;
    IF v_is_member THEN
        -- Member memakai Bank Waktu (tanpa kedaluwarsa), bukan mekanisme ini.
        RETURN QUERY SELECT FALSE, 'member'::TEXT, v_session.id, v_session.console_id, 0, NULL::TIMESTAMPTZ;
        RETURN;
    END IF;

    SELECT EXISTS (
        SELECT 1 FROM payments p
         WHERE p.session_id = p_session_id AND p.payment_status = 'pending'
    ) INTO v_pending;
    IF v_pending THEN
        RETURN QUERY SELECT FALSE, 'pending'::TEXT, v_session.id, v_session.console_id, 0, NULL::TIMESTAMPTZ;
        RETURN;
    END IF;

    SELECT COALESCE(SUM(p.total_payment), 0) INTO v_paid
      FROM payments p
     WHERE p.session_id = p_session_id AND p.payment_status = 'paid';
    IF v_paid <= 0 AND v_session.recovered_from_session_id IS NULL THEN
        -- Sesi gratis (voucher 100%) tidak punya menit berbayar untuk disimpan.
        RETURN QUERY SELECT FALSE, 'unpaid'::TEXT, v_session.id, v_session.console_id, 0, NULL::TIMESTAMPTZ;
        RETURN;
    END IF;

    -- Hanya menit BERBAYAR yang disimpan. Bonus promo / bank / poin tidak ikut.
    v_paid_min := COALESCE(NULLIF(v_session.paid_duration_minutes, 0),
        GREATEST(v_session.booked_duration_minutes
                 - COALESCE(v_session.time_bank_minutes_used, 0)
                 - COALESCE(v_session.bonus_minutes_from_points, 0)
                 - COALESCE(v_session.promo_bonus_minutes, 0), 0));
    v_elapsed := GREATEST(EXTRACT(EPOCH FROM (v_now - v_session.start_time))::INT / 60, 0);
    v_remaining := GREATEST(v_paid_min - LEAST(v_elapsed, v_paid_min), 0);
    IF v_remaining <= 0 THEN
        RETURN QUERY SELECT FALSE, 'no_remaining'::TEXT, v_session.id, v_session.console_id, 0, NULL::TIMESTAMPTZ;
        RETURN;
    END IF;

    v_duration := GREATEST(v_elapsed, 1);
    -- Paket: sisa waktu bisa disimpan sampai 1 minggu. Non-paket: 24 jam.
    v_expires := v_now + CASE
        WHEN v_session.is_package THEN INTERVAL '7 days'
        ELSE INTERVAL '24 hours'
    END;

    UPDATE sessions
       SET end_time = v_now,
           duration_minutes = v_duration,
           status = 'interrupted',
           interrupted_at = v_now,
           remaining_minutes = v_remaining,
           interrupted_reason = p_reason,
           saved_time_expires_at = v_expires,
           updated_at = v_now
     WHERE sessions.id = p_session_id;

    UPDATE consoles
       SET status = 'available',
           screen_status = 'off',
           manual_live = FALSE,
           updated_at = v_now
     WHERE consoles.id = v_session.console_id;

    INSERT INTO tv_activity_logs
        (id, console_id, event, session_id, is_authorized, duration_minutes, created_at)
    VALUES
        (uuid_generate_v4(), v_session.console_id, 'off', p_session_id, TRUE, v_duration, v_now);

    RETURN QUERY SELECT TRUE, 'saved'::TEXT, p_session_id, v_session.console_id, v_remaining, v_expires;
END;
$function$;

CREATE OR REPLACE FUNCTION "__SP__InterruptSession"(p_session_id uuid, p_reason text DEFAULT 'power_outage'::text)
 RETURNS TABLE(session_id uuid, console_id uuid, remaining_minutes integer, duration_minutes integer)
 LANGUAGE plpgsql
AS $function$
DECLARE
    v_session    sessions%ROWTYPE;
    v_last_seen  TIMESTAMPTZ;
    v_end        TIMESTAMPTZ;
    v_now        TIMESTAMPTZ := NOW();
    v_duration   INT;
    v_remaining  INT := 0;
    v_is_member  BOOLEAN := FALSE;
    v_paid_min   INT := 0;
    v_elapsed    INT := 0;
    v_paid_amount NUMERIC(10,2) := 0;
    v_has_pending BOOLEAN := FALSE;
BEGIN
    SELECT * INTO v_session FROM sessions WHERE sessions.id = p_session_id FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'SESSION_NOT_FOUND';
    END IF;
    IF v_session.status <> 'active' THEN
        RAISE EXCEPTION 'SESSION_NOT_ACTIVE: %', v_session.status;
    END IF;

    IF v_session.customer_id IS NOT NULL THEN
        SELECT COALESCE(is_member, FALSE) INTO v_is_member
          FROM customers WHERE customers.id = v_session.customer_id;
    END IF;

    SELECT c.last_seen_at INTO v_last_seen
      FROM consoles c WHERE c.id = v_session.console_id;

    v_end := LEAST(
        COALESCE(v_last_seen, v_now),
        COALESCE(v_session.end_scheduled_at, v_now)
    );
    IF v_end < v_session.start_time THEN
        v_end := v_session.start_time;
    END IF;

    v_duration := GREATEST(EXTRACT(EPOCH FROM (v_end - v_session.start_time))::INT / 60, 1);

    IF v_is_member THEN
        -- Member: perilaku lama (sisa jadwal penuh).
        IF v_session.end_scheduled_at IS NOT NULL THEN
            v_remaining := GREATEST(
                CEIL(EXTRACT(EPOCH FROM (v_session.end_scheduled_at - v_end)) / 60)::INT,
                0
            );
        END IF;
    ELSE
        -- Non-member: hanya menit berbayar; pending/refunded/free -> 0.
        v_paid_min := COALESCE(NULLIF(v_session.paid_duration_minutes, 0),
            GREATEST(v_session.booked_duration_minutes
                     - COALESCE(v_session.time_bank_minutes_used, 0)
                     - COALESCE(v_session.bonus_minutes_from_points, 0)
                     - COALESCE(v_session.promo_bonus_minutes, 0), 0));
        v_elapsed := GREATEST(EXTRACT(EPOCH FROM (v_end - v_session.start_time))::INT / 60, 0);
        SELECT EXISTS (
            SELECT 1 FROM payments p
             WHERE p.session_id = p_session_id AND p.payment_status = 'pending'
        ) INTO v_has_pending;
        SELECT COALESCE(SUM(p.total_payment), 0) INTO v_paid_amount
          FROM payments p
         WHERE p.session_id = p_session_id AND p.payment_status = 'paid';
        IF v_has_pending THEN
            v_remaining := 0;
        ELSIF v_paid_amount <= 0 AND v_session.recovered_from_session_id IS NULL THEN
            v_remaining := 0;
        ELSE
            v_remaining := GREATEST(v_paid_min - LEAST(v_elapsed, v_paid_min), 0);
        END IF;
    END IF;

    UPDATE sessions
       SET end_time = v_end,
           duration_minutes = v_duration,
           status = 'interrupted',
           interrupted_at = v_now,
           remaining_minutes = v_remaining,
           interrupted_reason = p_reason,
           -- Non-member: berlaku 24 jam sejak waktu terdeteksi/disimpan.
           -- Member: NULL (bank waktu member tidak memakai expiry).
           saved_time_expires_at = CASE
               WHEN v_is_member THEN NULL
               WHEN v_session.is_package THEN v_now + INTERVAL '7 days'
               ELSE v_now + INTERVAL '24 hours'
           END,
           updated_at = v_now
     WHERE sessions.id = p_session_id;

    -- TV kembali ke kondisi aman: konsol available, layar off, bukan live manual.
    UPDATE consoles
       SET status = 'available',
           screen_status = 'off',
           manual_live = FALSE,
           updated_at = v_now
     WHERE consoles.id = v_session.console_id;

    INSERT INTO tv_activity_logs
        (id, console_id, event, session_id, is_authorized, duration_minutes, created_at)
    VALUES
        (uuid_generate_v4(), v_session.console_id, 'off', p_session_id, TRUE, v_duration, v_now);

    RETURN QUERY SELECT p_session_id, v_session.console_id, v_remaining, v_duration;
END;
$function$;
