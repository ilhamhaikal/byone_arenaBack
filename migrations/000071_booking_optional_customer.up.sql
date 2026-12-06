-- 000071_booking_optional_customer.up.sql
-- Booking untuk pelanggan umum (walk-in) tidak memiliki customer_id.
-- Stored procedure CreateBooking sudah menerima p_customer_id NULL dan
-- menuliskannya apa adanya, tetapi constraint warisan skema lama masih
-- NOT NULL sehingga booking tanpa member gagal dengan SQLSTATE 23502.
ALTER TABLE IF EXISTS public.bookings
    ALTER COLUMN customer_id DROP NOT NULL;