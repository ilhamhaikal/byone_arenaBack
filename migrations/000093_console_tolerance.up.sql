-- 000093_console_tolerance.up.sql
-- Toleransi waktu awal sesi bisa di-override per konsol. NULL = ikuti global.

ALTER TABLE consoles
    ADD COLUMN IF NOT EXISTS setup_grace_enabled boolean,
    ADD COLUMN IF NOT EXISTS setup_grace_minutes integer;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'consoles_setup_grace_minutes_check'
    ) THEN
        ALTER TABLE consoles
            ADD CONSTRAINT consoles_setup_grace_minutes_check
            CHECK (setup_grace_minutes IS NULL OR (setup_grace_minutes >= 0 AND setup_grace_minutes <= 5));
    END IF;
END $$;
