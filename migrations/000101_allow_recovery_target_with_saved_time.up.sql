-- 000101_allow_recovery_target_with_saved_time.up.sql
-- Unit yang secara fisik kosong (tidak ada sesi aktif) tetapi masih
-- menyimpan waktu pelanggan lain tetap boleh dipilih sebagai tujuan
-- pemulihan sesi tersimpan.
--
-- Waktu simpan pelanggan lain TIDAK dihapus/ditimpa: record interrupted
-- lama tetap tersimpan dan bisa dipulihkan nanti di unit lain yang harganya
-- sama. Ini perlu supaya kasir bisa memakai unit kosong tanpa membuang
-- waktu simpan yang masih berlaku.
--
-- Syarat lain tetap: status available, tidak ada sesi aktif, dan harga/tier
-- sama untuk sesi non-paket.

CREATE OR REPLACE FUNCTION "__SP__RecoveryTargets"(p_session_id uuid)
RETURNS SETOF consoles
    LANGUAGE plpgsql
    AS $$
DECLARE
    v_session sessions%ROWTYPE;
    v_source consoles%ROWTYPE;
    v_is_package BOOLEAN:=FALSE;
BEGIN
    SELECT * INTO v_session FROM sessions WHERE id=p_session_id;
    IF NOT FOUND THEN RAISE EXCEPTION 'SESSION_NOT_FOUND'; END IF;
    IF v_session.status<>'interrupted' THEN RAISE EXCEPTION 'SESSION_NOT_INTERRUPTED'; END IF;
    IF v_session.recovered_by_session_id IS NOT NULL THEN RAISE EXCEPTION 'ALREADY_RECOVERED'; END IF;
    IF COALESCE(v_session.remaining_minutes,0)<=0 THEN RAISE EXCEPTION 'NO_REMAINING_TIME'; END IF;
    IF v_session.saved_time_expires_at IS NOT NULL
       AND v_session.saved_time_expires_at<=NOW() THEN
        RAISE EXCEPTION 'SAVED_TIME_EXPIRED';
    END IF;

    SELECT * INTO v_source FROM consoles WHERE id=v_session.console_id;
    IF NOT FOUND THEN RAISE EXCEPTION 'CONSOLE_NOT_FOUND'; END IF;

    v_is_package:=v_session.is_package OR EXISTS (
        SELECT 1 FROM rental_packages p WHERE p.name=v_session.notes);

    RETURN QUERY
    SELECT c.*
      FROM consoles c
     WHERE c.status='available'
       AND NOT EXISTS (
           SELECT 1 FROM sessions s
            WHERE s.console_id=c.id AND s.status='active')
       AND (
           v_is_package
           OR (
               c.price_per_hour=v_source.price_per_hour
               AND COALESCE(c.pricing_tiers,'[]'::jsonb)=COALESCE(v_source.pricing_tiers,'[]'::jsonb)
           )
       )
     ORDER BY (c.id=v_source.id) DESC, c.name;
END;
$$;
