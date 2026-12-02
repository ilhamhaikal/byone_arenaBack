DROP TABLE IF EXISTS receivable_handovers;
DROP INDEX IF EXISTS idx_payments_responsible_pending;
DROP INDEX IF EXISTS idx_payments_received_by;
ALTER TABLE payments
    DROP COLUMN IF EXISTS responsible_since,
    DROP COLUMN IF EXISTS responsible_user_id,
    DROP COLUMN IF EXISTS received_at,
    DROP COLUMN IF EXISTS received_by;
