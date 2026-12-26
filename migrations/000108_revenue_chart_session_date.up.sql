-- 000108_revenue_chart_session_date.up.sql
-- Grafik pendapatan rental harus memakai tanggal MULAI SESI, sama seperti
-- DashboardSummary/ReportSummary. Sebelumnya grafik memakai paid_at,
-- sehingga pembayaran yang dikonfirmasi setelah tengah malam (tanggal 27)
-- muncul di bar tanggal 27, padahal sesinya tanggal 26.
CREATE OR REPLACE FUNCTION "__SP__RevenueChart"(p_days integer DEFAULT 7)
 RETURNS TABLE(date text, rental_revenue numeric, membership_revenue numeric, food_revenue numeric, revenue numeric, sessions integer)
 LANGUAGE plpgsql
AS $function$
BEGIN
    IF p_days < 1 THEN p_days := 7; END IF;
    IF p_days > 30 THEN p_days := 30; END IF;

    RETURN QUERY
    SELECT dd::DATE::TEXT,
           (COALESCE(sr.rev,0) + COALESCE(dr.rev,0)) AS rental_revenue,
           COALESCE(mr.rev,0) AS membership_revenue,
           COALESCE(fr.rev,0) AS food_revenue,
           (COALESCE(sr.rev,0) + COALESCE(dr.rev,0) + COALESCE(mr.rev,0) + COALESCE(fr.rev,0)) AS revenue,
           (COALESCE(sr.sessions,0) + COALESCE(dr.rentals,0) + COALESCE(mr.memberships,0) + COALESCE(fr.orders,0))::INT AS sessions
      FROM generate_series(CURRENT_DATE-(p_days-1), CURRENT_DATE, '1 day'::INTERVAL) dd
      LEFT JOIN LATERAL (
          SELECT COALESCE(SUM(p.total_payment),0) AS rev, COUNT(*)::INT AS sessions
            FROM payments p
            JOIN sessions se ON se.id = p.session_id
           WHERE p.payment_status='paid'
             AND p.session_id IS NOT NULL
             AND COALESCE(
                   (se.start_time AT TIME ZONE 'Asia/Jakarta')::DATE,
                   p.paid_at::DATE
                 ) = dd::DATE
      ) sr ON TRUE
      LEFT JOIN LATERAL (
          SELECT COALESCE(SUM(d.final_amount),0) AS rev, COUNT(*)::INT AS rentals
            FROM daily_rentals d
           WHERE d.created_at::DATE = dd::DATE
      ) dr ON TRUE
      LEFT JOIN LATERAL (
          SELECT COALESCE(SUM(p2.total_payment),0) AS rev, COUNT(*)::INT AS memberships
            FROM payments p2
           WHERE p2.payment_status='paid'
             AND p2.session_id IS NULL
             AND p2.paid_at::DATE = dd::DATE
      ) mr ON TRUE
      LEFT JOIN LATERAL (
          SELECT COALESCE(SUM(fo.total_amount - COALESCE(fo.discount_amount,0)),0) AS rev, COUNT(*)::INT AS orders
            FROM food_orders fo
           WHERE fo.status='served'
             AND fo.updated_at::DATE = dd::DATE
      ) fr ON TRUE
     ORDER BY dd::DATE;
END;
$function$;
