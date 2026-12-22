-- 000089_hide_system_notifications_from_menu.up.sql
-- Notifikasi sistem (sisa waktu, perpanjangan, durasi diubah, pembayaran
-- tertunda, pesanan disiapkan, dll.) tetap tampil di TV tetapi TIDAK dicatat
-- sebagai log di menu Notifikasi admin.

ALTER TABLE tv_notifications
    ADD COLUMN IF NOT EXISTS is_system boolean NOT NULL DEFAULT false;

-- Tandai notifikasi lama yang berasal dari sistem agar hilang dari menu.
UPDATE tv_notifications
   SET is_system = true
 WHERE title IN (
     'Sisa Waktu',
     'Pesanan Disiapkan',
     'Pembayaran Tertunda',
     'Durasi Diubah',
     'Sesi Dipindahkan',
     'Sesi Diperpanjang'
 );

CREATE OR REPLACE FUNCTION "__SP__InsertTvNotification"(p_title text, p_message text, p_console_id text, p_active_sessions_only boolean, p_priority character varying) RETURNS void
    LANGUAGE sql
    AS $$
    INSERT INTO tv_notifications
        (id, title, message, target_all, target_console_ids,
         active_sessions_only, loop_enabled, is_active, priority, is_system,
         created_at, updated_at)
    VALUES
        (uuid_generate_v4(), p_title, p_message, false,
         jsonb_build_array(p_console_id),
         p_active_sessions_only, false, true, p_priority, TRUE,
         NOW(), NOW());
$$;

CREATE OR REPLACE FUNCTION "__SP__NotifySessionRemaining"(p_session_id uuid) RETURNS TABLE(notification_id uuid, session_id uuid, console_id uuid, remaining_minutes integer, remaining_seconds integer, message text)
    LANGUAGE plpgsql
    AS $$
DECLARE
    v_session       sessions%ROWTYPE;
    v_now           TIMESTAMPTZ := NOW();
    v_remaining_sec INT;
    v_remaining_min INT;
    v_message       TEXT;
    v_title         TEXT := 'Sisa Waktu';
    v_notif_id      UUID := uuid_generate_v4();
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
    IF v_session.end_scheduled_at IS NULL THEN
        RAISE EXCEPTION 'SESSION_NO_SCHEDULE';
    END IF;

    v_remaining_sec := GREATEST(
        EXTRACT(EPOCH FROM (v_session.end_scheduled_at - v_now))::INT, 0);
    v_remaining_min := CEIL(v_remaining_sec / 60.0)::INT;

    IF v_remaining_sec <= 0 THEN
        v_message := 'Waktu sesi sudah habis. Hubungi admin untuk memperpanjang.';
    ELSIF v_remaining_sec < 60 THEN
        v_message := 'Sisa ' || v_remaining_sec || ' detik lagi.';
    ELSIF v_remaining_min >= 60 THEN
        v_message := 'Sisa ' || (v_remaining_min / 60) || ' jam '
                  || LPAD((v_remaining_min % 60)::TEXT, 2, '0') || ' menit lagi.';
    ELSE
        v_message := 'Sisa ' || v_remaining_min || ' menit lagi.';
    END IF;

    -- Hanya satu notifikasi "Sisa Waktu" aktif per konsol.
    PERFORM "__SP__DeactivateTvNotification"(v_title, v_session.console_id::TEXT);

    INSERT INTO tv_notifications
        (id, title, message, target_all, target_console_ids,
         active_sessions_only, loop_enabled, is_active, priority,
         auto_show, is_system, created_at, updated_at)
    VALUES
        (v_notif_id, v_title, v_message, FALSE,
         jsonb_build_array(v_session.console_id::TEXT),
         TRUE, FALSE, TRUE, 'high', TRUE, TRUE, v_now, v_now);

    RETURN QUERY SELECT v_notif_id, v_session.id, v_session.console_id,
                        v_remaining_min, v_remaining_sec, v_message;
END;
$$;
