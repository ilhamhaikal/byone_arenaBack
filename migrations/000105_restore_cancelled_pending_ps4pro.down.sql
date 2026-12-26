-- Hapus kembali tagihan pending yang dipulihkan 000105 (bila belum dibayar).
DELETE FROM payments
 WHERE session_id = '810afed7-eb4a-41e0-8a91-123950e08ff5'
   AND payment_status = 'pending'
   AND total_payment = 10000.00
   AND notes = 'Pemulihan tagihan pending sesi yang dibatalkan';

UPDATE sessions
   SET total_price = 0,
       updated_at = NOW()
 WHERE id = '810afed7-eb4a-41e0-8a91-123950e08ff5'
   AND status = 'cancelled';
