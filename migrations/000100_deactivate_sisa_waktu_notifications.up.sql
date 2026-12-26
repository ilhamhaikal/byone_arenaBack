-- 000100_deactivate_sisa_waktu_notifications.up.sql
-- Notifikasi "Sisa Waktu" adalah notifikasi sistem per sesi. Sebelumnya
-- fungsi pembersihan sesi tidak menyertakan judul ini, sehingga notifikasi
-- lama (mis. "Sisa 38 menit") tetap aktif dan muncul lagi saat sesi baru
-- dimulai di TV — terlihat sebagai notifikasi waktu yang tidak sesuai
-- dengan waktu mulai sesi.
--
-- 1) Sertakan "Sisa Waktu" dalam pembersihan notifikasi sesi.
-- 2) Bersihkan notifikasi "Sisa Waktu" lama yang masih aktif.

CREATE OR REPLACE FUNCTION "__SP__DeactivateSessionTvNotifications"(p_console_id TEXT)
RETURNS TABLE(updated INT)
LANGUAGE plpgsql AS $$
DECLARE
    n INT;
BEGIN
    UPDATE tv_notifications
       SET is_active = false,
           updated_at = NOW()
     WHERE is_active = true
       AND title IN (
           'Pesanan Disiapkan',
           'Sesi Diperpanjang',
           'Pembayaran Tertunda',
           'Sisa Waktu'
       )
       AND (target_all = true OR target_console_ids @> to_jsonb(p_console_id));

    GET DIAGNOSTICS n = ROW_COUNT;
    RETURN QUERY SELECT n;
END;
$$;

-- Bersihkan sisa notifikasi lama yang sudah menumpuk. Admin bisa membuat
-- notifikasi "Sisa Waktu" baru kapan saja saat sesi berjalan.
UPDATE tv_notifications
   SET is_active = false,
       updated_at = NOW()
 WHERE title = 'Sisa Waktu'
   AND is_active = true;
