ALTER TABLE customer_point_logs
    DROP COLUMN IF EXISTS created_by;

ALTER TABLE customer_point_logs
    DROP COLUMN IF EXISTS reason;

ALTER TABLE customer_point_logs
    DROP CONSTRAINT IF EXISTS customer_point_logs_change_type_check;

ALTER TABLE customer_point_logs
    ADD CONSTRAINT customer_point_logs_change_type_check
    CHECK (change_type IN ('earn', 'redeem'));
