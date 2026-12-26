-- 000111_payment_method_summary_created_at.up.sql
-- Rincian pendapatan per metode pembayaran mengikuti tanggal transaksi
-- (payments.created_at), bukan tanggal mulai sesi. Ini menyamakan kartu
-- Pendapatan/Transaksi di dashboard dengan grafik dan laporan harian.
CREATE OR REPLACE FUNCTION "__SP__PaymentMethodSummary"(p_start_date date, p_end_date date)
 RETURNS TABLE(payment_method character varying, total numeric, trx integer)
 LANGUAGE plpgsql
AS $function$
BEGIN
    IF p_start_date IS NULL THEN
        p_start_date := CURRENT_DATE - 7;
    END IF;
    IF p_end_date IS NULL THEN
        p_end_date := CURRENT_DATE;
    END IF;

    RETURN QUERY
    WITH src AS (
        SELECT p.payment_method::VARCHAR AS m, p.total_payment AS amount
          FROM payments p
          JOIN sessions s ON s.id = p.session_id
         WHERE p.payment_status = 'paid'
           AND p.created_at::DATE BETWEEN p_start_date AND p_end_date
        UNION ALL
        SELECT f.payment_method::VARCHAR, f.total_amount
          FROM food_orders f
         WHERE f.status = 'served'
           AND f.updated_at::DATE BETWEEN p_start_date AND p_end_date
        UNION ALL
        SELECT d.payment_method::VARCHAR, d.final_amount
          FROM daily_rentals d
         WHERE d.created_at::DATE BETWEEN p_start_date AND p_end_date
    )
    SELECT m, COALESCE(SUM(amount), 0), COUNT(*)::INT
      FROM src
     GROUP BY m
     ORDER BY m;
END;
$function$;
