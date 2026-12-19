-- 000081_move_active_session.up.sql
-- Pindahkan sesi aktif ke konsol kosong dengan tarif yang sama
-- (sesi paket boleh ke konsol mana pun karena harga paket tetap).

CREATE OR REPLACE FUNCTION "__SP__SessionMoveTargets"(p_session_id uuid) RETURNS SETOF consoles
    LANGUAGE plpgsql
    AS $$
DECLARE
    v_session sessions%ROWTYPE;
    v_source consoles%ROWTYPE;
    v_is_package BOOLEAN:=FALSE;
BEGIN
    SELECT * INTO v_session FROM sessions WHERE id=p_session_id;
    IF NOT FOUND THEN RAISE EXCEPTION 'SESSION_NOT_FOUND'; END IF;
    IF v_session.status!='active' THEN RAISE EXCEPTION 'SESSION_NOT_ACTIVE'; END IF;

    SELECT * INTO v_source FROM consoles WHERE id=v_session.console_id;
    IF NOT FOUND THEN RAISE EXCEPTION 'CONSOLE_NOT_FOUND'; END IF;

    v_is_package:=v_session.is_package OR EXISTS (
        SELECT 1 FROM rental_packages p WHERE p.name=v_session.notes);

    RETURN QUERY
    SELECT c.*
      FROM consoles c
     WHERE c.id<>v_source.id
       AND c.status='available'
       AND NOT EXISTS (
           SELECT 1 FROM sessions s
            WHERE s.console_id=c.id AND s.status='active')
       AND NOT EXISTS (
           SELECT 1 FROM sessions s
            WHERE s.console_id=c.id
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
     ORDER BY c.name;
END;
$$;

CREATE OR REPLACE FUNCTION "__SP__MoveSession"(p_session_id uuid, p_target_console_id uuid) RETURNS TABLE(session_id uuid, source_console_id uuid, target_console_id uuid, message character varying)
    LANGUAGE plpgsql
    AS $$
DECLARE
    v_session sessions%ROWTYPE;
    v_source consoles%ROWTYPE;
    v_target consoles%ROWTYPE;
    v_is_package BOOLEAN:=FALSE;
    v_now TIMESTAMPTZ:=NOW();
BEGIN
    SELECT * INTO v_session FROM sessions WHERE id=p_session_id FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'SESSION_NOT_FOUND'; END IF;
    IF v_session.status!='active' THEN RAISE EXCEPTION 'SESSION_NOT_ACTIVE'; END IF;
    IF p_target_console_id IS NULL THEN RAISE EXCEPTION 'TARGET_NOT_FOUND'; END IF;
    IF p_target_console_id=v_session.console_id THEN RAISE EXCEPTION 'TARGET_SAME'; END IF;

    SELECT * INTO v_source FROM consoles WHERE id=v_session.console_id FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'CONSOLE_NOT_FOUND'; END IF;

    v_is_package:=v_session.is_package OR EXISTS (
        SELECT 1 FROM rental_packages p WHERE p.name=v_session.notes);

    SELECT * INTO v_target FROM consoles WHERE id=p_target_console_id FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'TARGET_NOT_FOUND'; END IF;
    IF v_target.status!='available' THEN RAISE EXCEPTION 'TARGET_NOT_AVAILABLE'; END IF;
    IF EXISTS (SELECT 1 FROM sessions s WHERE s.console_id=v_target.id AND s.status='active') THEN
        RAISE EXCEPTION 'TARGET_HAS_ACTIVE_SESSION';
    END IF;
    IF EXISTS (
        SELECT 1 FROM sessions s
         WHERE s.console_id=v_target.id
           AND s.status='interrupted'
           AND COALESCE(s.remaining_minutes,0)>0
           AND (s.saved_time_expires_at IS NULL OR s.saved_time_expires_at>v_now)
    ) THEN
        RAISE EXCEPTION 'TARGET_HAS_SAVED_TIME';
    END IF;

    -- Sesi non-paket hanya boleh pindah ke konsol dengan tarif & tier yang sama.
    -- Sesi paket memakai harga paket tetap, jadi tarif konsol tidak relevan.
    IF NOT v_is_package THEN
        IF v_target.price_per_hour<>v_source.price_per_hour
           OR COALESCE(v_target.pricing_tiers,'[]'::jsonb)<>COALESCE(v_source.pricing_tiers,'[]'::jsonb) THEN
            RAISE EXCEPTION 'PRICE_MISMATCH';
        END IF;
    END IF;

    UPDATE sessions
       SET console_id=p_target_console_id,
           updated_at=v_now
     WHERE id=p_session_id;

    UPDATE consoles SET status='available', updated_at=v_now WHERE id=v_source.id;
    UPDATE consoles SET status='in_use', updated_at=v_now WHERE id=v_target.id;

    -- Log TV: tutup aktivitas di konsol asal, buka di konsol tujuan.
    INSERT INTO tv_activity_logs(id,console_id,event,session_id,is_authorized,created_at)
    VALUES(uuid_generate_v4(),v_source.id,'off',p_session_id,TRUE,v_now);
    INSERT INTO tv_activity_logs(id,console_id,event,session_id,is_authorized,created_at)
    VALUES(uuid_generate_v4(),v_target.id,'on',p_session_id,TRUE,v_now);

    RETURN QUERY SELECT p_session_id,v_source.id,v_target.id,
        ('Sesi dipindahkan dari '||v_source.name||' ke '||v_target.name)::VARCHAR;
END;
$$;
