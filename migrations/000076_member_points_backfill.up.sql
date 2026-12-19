-- 000076_member_points_backfill.up.sql
-- Backfill poin member yang terlewat sebelum perbaikan:
--   * sesi yang diperpanjang tetap memakai poin durasi awal
--   * sesi < 60 menit sebelumnya dibulatkan ke bawah menjadi 0 poin
-- Aturan baru: 1 poin per jam bermain, dibulatkan ke atas (CEIL).
-- Sekaligus sinkronkan memberships.points dengan customers.loyalty_points.

DO $$
DECLARE
    r RECORD;
    v_missing INT;
    v_balance INT;
BEGIN
    FOR r IN
        SELECT s.id AS session_id,
               s.customer_id,
               COALESCE(s.points_earned, 0) AS earned,
               CEIL(s.booked_duration_minutes / 60.0)::INT AS expected
          FROM sessions s
          JOIN customers c ON c.id = s.customer_id
         WHERE c.is_member
           AND s.status IN ('completed', 'interrupted')
           AND s.booked_duration_minutes > 0
           AND COALESCE(s.points_earned, 0) < CEIL(s.booked_duration_minutes / 60.0)::INT
         ORDER BY s.start_time, s.id
    LOOP
        v_missing := r.expected - r.earned;

        UPDATE customers
           SET loyalty_points = COALESCE(loyalty_points, 0) + v_missing,
               updated_at = NOW()
         WHERE id = r.customer_id
         RETURNING loyalty_points INTO v_balance;

        INSERT INTO customer_point_logs(customer_id, session_id, change_type, points, balance_after, created_at)
        VALUES (r.customer_id, r.session_id, 'earn', v_missing, v_balance, NOW());

        UPDATE sessions
           SET points_earned = r.expected,
               updated_at = NOW()
         WHERE id = r.session_id;
    END LOOP;

    -- memberships adalah tabel legacy; samakan saldo poinnya agar tidak stale.
    UPDATE memberships m
       SET points = c.loyalty_points,
           updated_at = NOW()
      FROM customers c
     WHERE c.id = m.customer_id
       AND m.points IS DISTINCT FROM c.loyalty_points;
END $$;
