-- 000074_package_active_days.down.sql
-- Rollback kolom hari aktif paket. Fungsi versi lama harus dipulihkan dari
-- baseline/migrasi sebelumnya bila rollback benar-benar dijalankan.
DROP FUNCTION IF EXISTS "__SP__StartSessionWithPackage"(uuid, uuid, uuid, numeric, text);
DROP FUNCTION IF EXISTS "__SP__SaveRentalPackage"(uuid, varchar, time, time, numeric, text, boolean, jsonb, varchar);
DROP FUNCTION IF EXISTS "__SP__ListRentalPackages"(boolean);
ALTER TABLE public.rental_packages DROP COLUMN IF EXISTS days_of_week;