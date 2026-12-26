-- 000105_restore_cancelled_pending_ps4pro.up.sql
-- Koreksi data: sesi PS 4 PRO DILUAR 810afed7 (mulai 23:35, 120 menit,
-- Bayar Nanti Rp10.000) dibatalkan pukul 23:54 dengan opsi "tanpa tagihan",
-- sehingga pembayaran pending ikut terhapus. Padahal pelanggan sudah bermain
-- dan tagihannya belum dibayar.
--
-- Kembalikan tagihan pending Rp10.000 pada sesi tersebut (idempoten), agar
-- total piutang menjadi:
--   PS 4 PRO DILUAR  Rp10.000 (sesi lama, dipulihkan)
--   PS 4 PRO DILUAR  Rp10.000 (sesi aktif 6d360274)
--   PS 4 SLIM DIDALAM Rp5.000 (sesi selesai afd7b6f5)
--   TOTAL            Rp25.000

INSERT INTO payments (
    id, session_id, voucher_id, amount, discount_amount, auto_discount_amount,
    total_payment, payment_method, payment_status, cash_received, change_amount,
    paid_at, notes, created_at, updated_at, created_by,
    responsible_user_id, responsible_since, payment_kind
)
SELECT
    uuid_generate_v4(),
    s.id,
    NULL,
    10000.00,
    0.00,
    0.00,
    10000.00,
    'cash',
    'pending',
    0.00,
    0.00,
    NULL,
    'Pemulihan tagihan pending sesi yang dibatalkan',
    COALESCE(
        (SELECT MIN(a.created_at) FROM audit_logs a
          WHERE a.entity_id = s.id AND a.action = 'session.start'),
        s.start_time
    ),
    NOW(),
    s.created_by,
    s.created_by,
    COALESCE(
        (SELECT MIN(a.created_at) FROM audit_logs a
          WHERE a.entity_id = s.id AND a.action = 'session.start'),
        s.start_time
    ),
    'rental'
FROM sessions s
WHERE s.id = '810afed7-eb4a-41e0-8a91-123950e08ff5'
  AND s.status = 'cancelled'
  AND NOT EXISTS (
      SELECT 1 FROM payments p
       WHERE p.session_id = s.id
         AND p.payment_status = 'pending'
         AND p.total_payment = 10000.00
  );

UPDATE sessions
   SET total_price = 10000.00,
       updated_at = NOW()
 WHERE id = '810afed7-eb4a-41e0-8a91-123950e08ff5'
   AND status = 'cancelled'
   AND total_price = 0;
