-- Kembalikan koreksi data 000099 (bila masih belum dipulihkan).
UPDATE sessions
   SET remaining_minutes = 0,
       saved_time_expires_at = TIMESTAMPTZ '2026-12-26 11:11:50.738408+07',
       updated_at = NOW()
 WHERE id = '247fad91-4b82-4b2d-83e5-21d2a408b9de'
   AND status = 'interrupted'
   AND remaining_minutes = 140;
