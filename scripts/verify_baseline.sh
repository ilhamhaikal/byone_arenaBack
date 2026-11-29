#!/usr/bin/env bash
# =============================================================================
# Verifikasi bahwa migrations_baseline (2 file) setara dengan seluruh migration.
#
# Script membuat dua database sementara:
#   - baseline : hanya 01_tables.sql + 02_procedures.sql
#   - full     : semua migrations/*.up.sql
# Lalu membandingkan kolom, function, index, trigger, constraint, sequence,
# extension, dan data seed penting.
#
# Kebutuhan:
#   - psql, createdb, dropdb
#   - role yang boleh membuat database (biasanya postgres)
#
# Pemakaian:
#   PGUSER=postgres ./scripts/verify_baseline.sh
# =============================================================================
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

command -v psql >/dev/null || { echo "ERROR: psql tidak ditemukan" >&2; exit 1; }
command -v createdb >/dev/null || { echo "ERROR: createdb tidak ditemukan" >&2; exit 1; }

# Kurangi NOTICE "does not exist, skipping" dari migration yang idempotent.
export PGOPTIONS="${PGOPTIONS:-} -c client_min_messages=warning"

STAMP="$$_$(date +%s)"
BASE_DB="byone_baseline_${STAMP}_base"
FULL_DB="byone_baseline_${STAMP}_full"
PREFIX="${SP_PREFIX:-byone}"

cleanup() {
  dropdb --if-exists "$BASE_DB" >/dev/null 2>&1 || true
  dropdb --if-exists "$FULL_DB" >/dev/null 2>&1 || true
}
trap cleanup EXIT

query_objects() {
  psql -X -q -At -v ON_ERROR_STOP=1 -d "$1" <<'SQL'
\echo ==TABLES==
SELECT table_name FROM information_schema.tables WHERE table_schema='public' AND table_type='BASE TABLE' ORDER BY 1;
\echo ==COLUMNS==
SELECT table_name||'.'||column_name||'|'||data_type||'|'||is_nullable||'|'||coalesce(column_default,'')||'|'||coalesce(character_maximum_length::text,'')||'|'||coalesce(numeric_precision::text,'')||'|'||coalesce(numeric_scale::text,'')
FROM information_schema.columns WHERE table_schema='public' ORDER BY 1;
\echo ==FUNCTIONS==
SELECT p.oid::regprocedure::text||'|'||md5(pg_get_functiondef(p.oid)) FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname='public' ORDER BY 1;
\echo ==INDEXES==
SELECT indexname||'|'||md5(indexdef) FROM pg_indexes WHERE schemaname='public' ORDER BY 1;
\echo ==TRIGGERS==
SELECT tgname||'|'||md5(pg_get_triggerdef(oid)) FROM pg_trigger WHERE NOT tgisinternal ORDER BY 1;
\echo ==CONSTRAINTS==
SELECT conrelid::regclass::text||'|'||conname||'|'||contype::text||'|'||convalidated::text||'|'||CASE WHEN contype='c' THEN '' ELSE md5(pg_get_constraintdef(oid)) END FROM pg_constraint WHERE connamespace='public'::regnamespace ORDER BY 1;
\echo ==SEQUENCES==
SELECT sequence_name||'|'||data_type FROM information_schema.sequences WHERE sequence_schema='public' ORDER BY 1;
\echo ==EXTENSIONS==
SELECT extname FROM pg_extension ORDER BY 1;
\echo ==SEED_USERS==
SELECT username||'|'||password||'|'||role||'|'||permissions||'|'||must_change_password FROM users ORDER BY username;
\echo ==SEED_SETTINGS==
SELECT key||'|'||value FROM app_settings ORDER BY key;
\echo ==SEED_VOUCHERS==
SELECT code||'|'||name||'|'||discount_type||'|'||discount_value||'|'||min_purchase||'|'||max_discount||'|'||is_active FROM vouchers ORDER BY code;
\echo ==SEED_PROMOS==
SELECT name||'|'||days_of_week||'|'||min_paid_minutes||'|'||bonus_minutes||'|'||audience FROM promo_bonus_rules ORDER BY name;
SQL
}

echo "[1/4] Membuat database uji..."
createdb "$BASE_DB"
createdb "$FULL_DB"

echo "[2/4] Menjalankan baseline (2 file)..."
psql -X -q -v ON_ERROR_STOP=1 -d "$BASE_DB" -f migrations_baseline/01_tables.sql >/dev/null
psql -X -q -v ON_ERROR_STOP=1 -d "$BASE_DB" -f migrations_baseline/02_procedures.sql >/dev/null

echo "[3/4] Menjalankan seluruh migrations/*.up.sql..."
psql -X -q -v ON_ERROR_STOP=1 -d "$FULL_DB" \
  -c "CREATE TABLE migrations (version varchar(20) PRIMARY KEY, filename varchar(255) NOT NULL);" >/dev/null
for file in $(ls migrations/*.up.sql | sort); do
  sed "s/__SP__/${PREFIX}/g" "$file" | psql -X -q -v ON_ERROR_STOP=1 -d "$FULL_DB" -f - >/dev/null
done

echo "[4/4] Membandingkan schema & seed..."
BASE_OUT="$(mktemp)"
FULL_OUT="$(mktemp)"
trap 'rm -f "$BASE_OUT" "$FULL_OUT"; cleanup' EXIT

query_objects "$BASE_DB" > "$BASE_OUT"
query_objects "$FULL_DB" > "$FULL_OUT"

# Tabel migrations hanya ada di baseline (dibuat juga oleh runner), jadi
# baris ini diabaikan saat membandingkan schema.
sed -i -E '/^migrations($|\.|_pkey\|)/d' "$BASE_OUT" "$FULL_OUT"

if diff -u "$BASE_OUT" "$FULL_OUT" > /tmp/byone-baseline-diff.txt; then
  echo "OK - baseline identik dengan seluruh migration."
else
  echo "GAGAL - baseline tidak sama dengan seluruh migration:" >&2
  cat /tmp/byone-baseline-diff.txt >&2
  exit 1
fi