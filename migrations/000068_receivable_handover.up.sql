-- 000068_receivable_handover.up.sql
-- Pemisahan kas vs piutang:
--   * received_by / received_at = siapa yang benar-benar menerima uang.
--   * responsible_user_id = siapa yang bertanggung jawab menagih payment pending.
--   * receivable_handovers = riwayat serah terima piutang antar shift/admin.

ALTER TABLE payments
    ADD COLUMN IF NOT EXISTS received_by UUID REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS received_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS responsible_user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS responsible_since TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_payments_received_by
    ON payments (received_by);
CREATE INDEX IF NOT EXISTS idx_payments_responsible_pending
    ON payments (responsible_user_id, created_at DESC)
    WHERE payment_status = 'pending';

-- Pembayaran lama yang sudah paid: penerima uang dianggap pembuat/pencatat.
UPDATE payments
SET received_by = created_by,
    received_at = COALESCE(paid_at, updated_at)
WHERE payment_status = 'paid'
  AND received_by IS NULL
  AND created_by IS NOT NULL;

-- Fallback data lama: ambil dari pembuat sesi.
UPDATE payments p
SET received_by = s.created_by,
    received_at = COALESCE(p.paid_at, p.updated_at)
FROM sessions s
WHERE s.id = p.session_id
  AND p.payment_status = 'paid'
  AND p.received_by IS NULL
  AND s.created_by IS NOT NULL;

-- Payment pending lama: tanggung jawab penagihan ada pada pembuat/pencatat.
UPDATE payments
SET responsible_user_id = created_by,
    responsible_since = created_at
WHERE payment_status = 'pending'
  AND responsible_user_id IS NULL
  AND created_by IS NOT NULL;

UPDATE payments p
SET responsible_user_id = s.created_by,
    responsible_since = p.created_at
FROM sessions s
WHERE s.id = p.session_id
  AND p.payment_status = 'pending'
  AND p.responsible_user_id IS NULL
  AND s.created_by IS NOT NULL;

CREATE TABLE IF NOT EXISTS receivable_handovers (
    id           UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    payment_id   UUID NOT NULL REFERENCES payments(id) ON DELETE CASCADE,
    from_user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    to_user_id   UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    amount       NUMERIC(10,2) NOT NULL DEFAULT 0 CHECK (amount >= 0),
    status       VARCHAR(20) NOT NULL DEFAULT 'handed_over'
                 CHECK (status IN ('handed_over', 'collected', 'cancelled')),
    notes        TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    collected_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_receivable_handovers_payment
    ON receivable_handovers (payment_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_receivable_handovers_to
    ON receivable_handovers (to_user_id, status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_receivable_handovers_created
    ON receivable_handovers (created_at DESC);
