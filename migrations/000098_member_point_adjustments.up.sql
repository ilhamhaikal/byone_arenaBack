-- 000098_member_point_adjustments.up.sql
-- Koreksi poin member oleh admin/superadmin. Perubahan dicatat di
-- customer_point_logs dengan tipe 'adjust' beserta alasannya.

ALTER TABLE customer_point_logs
    DROP CONSTRAINT IF EXISTS customer_point_logs_change_type_check;

ALTER TABLE customer_point_logs
    ADD CONSTRAINT customer_point_logs_change_type_check
    CHECK (change_type IN ('earn', 'redeem', 'adjust'));

ALTER TABLE customer_point_logs
    ADD COLUMN IF NOT EXISTS reason TEXT;

ALTER TABLE customer_point_logs
    ADD COLUMN IF NOT EXISTS created_by UUID REFERENCES users(id) ON DELETE SET NULL;
