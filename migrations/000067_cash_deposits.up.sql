-- 000067_cash_deposits.up.sql
-- Setoran tunai terpisah: rental dan makanan/minuman.
-- Level kasir->admin (harian) dan admin->superadmin (periodik).

CREATE TABLE IF NOT EXISTS cash_deposits (
    id             uuid PRIMARY KEY DEFAULT uuid_generate_v4(),
    deposit_code   varchar(40) NOT NULL UNIQUE,
    deposit_type   varchar(10) NOT NULL CHECK (deposit_type IN ('rental', 'food')),
    level          varchar(20) NOT NULL CHECK (level IN ('cashier_admin', 'admin_superadmin')),
    from_user_id   uuid NOT NULL REFERENCES users(id),
    from_role      varchar(20) NOT NULL,
    to_user_id     uuid NOT NULL REFERENCES users(id),
    to_role        varchar(20) NOT NULL,
    obligation_date date,
    period_start   timestamptz NOT NULL,
    period_end     timestamptz NOT NULL,
    system_amount  numeric(14,2) NOT NULL DEFAULT 0 CHECK (system_amount >= 0),
    status         varchar(20) NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'confirmed', 'rejected')),
    notes          text NOT NULL DEFAULT '',
    confirmed_by   uuid REFERENCES users(id),
    confirmed_at   timestamptz,
    rejected_reason text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS cash_deposits_status_idx
    ON cash_deposits (status, deposit_type, created_at DESC);
CREATE INDEX IF NOT EXISTS cash_deposits_from_idx
    ON cash_deposits (from_user_id, deposit_type, obligation_date DESC);
CREATE INDEX IF NOT EXISTS cash_deposits_to_idx
    ON cash_deposits (to_user_id, status, created_at DESC);
CREATE INDEX IF NOT EXISTS cash_deposits_level_idx
    ON cash_deposits (level, period_start, period_end);

CREATE TABLE IF NOT EXISTS cash_deposit_items (
    id          uuid PRIMARY KEY DEFAULT uuid_generate_v4(),
    deposit_id  uuid NOT NULL REFERENCES cash_deposits(id) ON DELETE CASCADE,
    source_type varchar(20) NOT NULL CHECK (source_type IN ('rental_payment', 'food_order', 'cashier_deposit')),
    source_id   uuid NOT NULL,
    amount      numeric(14,2) NOT NULL CHECK (amount >= 0),
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (source_type, source_id)
);

CREATE INDEX IF NOT EXISTS cash_deposit_items_deposit_idx
    ON cash_deposit_items (deposit_id);

INSERT INTO app_settings (key, value)
VALUES ('deposit_admin_period', 'weekly')
ON CONFLICT (key) DO NOTHING;

-- Menu baru untuk semua role operasional; admin/kasir boleh membuat setoran.
UPDATE users
SET permissions = (
    SELECT jsonb_agg(DISTINCT x ORDER BY x)
    FROM jsonb_array_elements_text(permissions || '["deposit","deposit.write"]'::jsonb) AS x
)
WHERE role IN ('kasir', 'admin', 'superadmin');
