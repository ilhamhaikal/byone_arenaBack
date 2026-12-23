-- 000093_console_tolerance.down.sql
ALTER TABLE consoles DROP CONSTRAINT IF EXISTS consoles_setup_grace_minutes_check;
ALTER TABLE consoles DROP COLUMN IF EXISTS setup_grace_minutes;
ALTER TABLE consoles DROP COLUMN IF EXISTS setup_grace_enabled;
