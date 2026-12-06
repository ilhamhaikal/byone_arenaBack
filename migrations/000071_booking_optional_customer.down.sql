-- 000071_booking_optional_customer.down.sql
-- Kembalikan constraint lama. Rollback akan gagal bila sudah ada booking
-- tanpa customer; isi customer_id terlebih dahulu sebelum menjalankan ini.
ALTER TABLE IF EXISTS public.bookings
    ALTER COLUMN customer_id SET NOT NULL;