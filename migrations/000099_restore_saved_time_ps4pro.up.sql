-- 000099_restore_saved_time_ps4pro.up.sql
-- Koreksi data produksi:
--   Sesi 247fad91-4b82-4b2d-83e5-21d2a408b9de (PS 4 PRO DIDALAM)
--   booked 240 menit, bermain 100 menit (1 jam 40 menit), lalu terputus.
--   Sisa 140 menit (2 jam 20 menit) sudah kedaluwarsa pada 26 Des 2026
--   11:11 WIB dan ter-zero oleh ExpireSavedTimeSessions.
--
-- Aktifkan kembali sampai 27 Des 2026 pukul 11:11 WIB (jam yang sama).
-- Idempoten: hanya mengubah bila sesi masih interrupted dan sisanya 0.

UPDATE sessions
   SET remaining_minutes = 140,
       saved_time_expires_at = TIMESTAMPTZ '2026-12-27 11:11:50.738408+07',
       updated_at = NOW()
 WHERE id = '247fad91-4b82-4b2d-83e5-21d2a408b9de'
   AND status = 'interrupted'
   AND remaining_minutes = 0;
