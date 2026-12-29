-- 000115_package_start_legacy_wrapper.down.sql
-- Hapus wrapper 5-parameter. Hanya jalankan bila backend baru sudah aktif
-- dan tidak ada kebutuhan rollback ke backend lama.

DROP FUNCTION IF EXISTS "__SP__StartSessionWithPackage"(uuid, uuid, uuid, numeric, text);
