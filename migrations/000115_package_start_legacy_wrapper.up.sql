-- 000115_package_start_legacy_wrapper.up.sql
-- Jaga kompatibilitas rollback: backend lama masih memanggil
-- StartSessionWithPackage dengan 5 parameter. Fungsi 5-parameter ini menjadi
-- wrapper ke versi baru (6 parameter) dengan use_points = FALSE.
-- Dengan begitu migration 000113 aman meski aplikasi lama dijalankan kembali.

CREATE OR REPLACE FUNCTION "__SP__StartSessionWithPackage"(
    p_console_id uuid,
    p_customer_id uuid,
    p_package_id uuid,
    p_cash_received numeric,
    p_notes text
) RETURNS TABLE(
    session_id uuid,
    session_status character varying,
    session_start_time timestamp with time zone,
    session_booked_minutes integer,
    session_end_scheduled timestamp with time zone,
    payment_id uuid,
    total_payment numeric,
    cash_received numeric,
    change_amount numeric,
    paid_at timestamp with time zone,
    package_name character varying
)
    LANGUAGE sql
    AS $$
    SELECT session_id, session_status, session_start_time, session_booked_minutes,
           session_end_scheduled, payment_id, total_payment, cash_received,
           change_amount, paid_at, package_name
      FROM "__SP__StartSessionWithPackage"(
          p_console_id, p_customer_id, p_package_id, p_cash_received, p_notes, FALSE
      );
$$;
