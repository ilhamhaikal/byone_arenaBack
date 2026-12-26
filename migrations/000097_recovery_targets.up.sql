-- 000097_recovery_targets.up.sql
-- Konsol tujuan untuk memulihkan sesi yang waktunya disimpan.
-- Sesi non-paket hanya boleh dipulihkan di konsol dengan harga/tier yang
-- sama (mis. unit 10 dan 11). Sesi paket memakai harga paket tetap, sehingga
-- boleh dipulihkan di konsol kosong mana pun.
--
-- Konsol asal tetap dimasukkan bila sedang kosong, supaya alur lama
-- (pulihkan di unit yang sama) tetap berjalan.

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
       AND NOT EXISTS (
           SELECT 1 FROM sessions s
            WHERE s.console_id=c.id
              AND s.id<>p_session_id
              AND s.status='interrupted'
              AND COALESCE(s.remaining_minutes,0)>0
              AND (s.saved_time_expires_at IS NULL OR s.saved_time_expires_at>NOW()))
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
