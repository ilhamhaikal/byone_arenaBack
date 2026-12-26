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
           'Pembayaran Tertunda'
       )
       AND (target_all = true OR target_console_ids @> to_jsonb(p_console_id));

    GET DIAGNOSTICS n = ROW_COUNT;
    RETURN QUERY SELECT n;
END;
$$;
