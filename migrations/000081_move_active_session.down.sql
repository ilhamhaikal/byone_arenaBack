-- 000081_move_active_session.down.sql
DROP FUNCTION IF EXISTS "__SP__MoveSession"(uuid, uuid);
DROP FUNCTION IF EXISTS "__SP__SessionMoveTargets"(uuid);
