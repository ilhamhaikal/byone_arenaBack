#!/usr/bin/env bash
# Sinkronkan database PRODUCTION ke DEVELOPMENT sebelum mengerjakan fix.
#
# Alur yang disepakati:
#   1. Backup database production ke /opt/byone-arena/backups
#   2. Hapus & buat ulang database development
#   3. Restore backup production ke development
#
# Jalankan sebagai root (butuh akses postgres). Hentikan dev API dulu jika
# sedang berjalan agar tidak ada koneksi yang mengganggu restore.
set -euo pipefail

PROD_DB="${PROD_DB:-byone_arena_prod}"
DEV_DB="${DEV_DB:-byone_arena}"
DEV_OWNER="${DEV_OWNER:-byonearena}"
BACKUP_DIR="${BACKUP_DIR:-/opt/byone-arena/backups}"
STAMP="$(date +%Y%m%d-%H%M%S)"
DUMP="$BACKUP_DIR/prod-to-dev-$STAMP.dump"

mkdir -p "$BACKUP_DIR"

echo "[1/4] Backup production $PROD_DB -> $DUMP"
sudo -u postgres pg_dump -Fc -d "$PROD_DB" -f "$DUMP"

echo "[2/4] Hapus & buat ulang development $DEV_DB"
sudo -u postgres dropdb --if-exists --force "$DEV_DB"
sudo -u postgres createdb -O "$DEV_OWNER" "$DEV_DB"

echo "[3/4] Restore production -> development"
sudo -u postgres pg_restore --no-owner --role="$DEV_OWNER" \
  -d "$DEV_DB" "$DUMP"
sudo -u postgres psql -q -d "$DEV_DB" \
  -c "ALTER DATABASE \"$DEV_DB\" SET timezone TO 'Asia/Jakarta';" >/dev/null

echo "[4/4] Verifikasi"
sudo -u postgres psql -d "$DEV_DB" -Atqc \
  "SELECT 'migrations='||COUNT(*) FROM migrations;"
sudo -u postgres psql -d "$DEV_DB" -Atqc \
  "SELECT 'pending='||COUNT(*)||', total='||COALESCE(SUM(amount),0) FROM payments WHERE payment_status='pending';"

echo "Selesai. Backup: $DUMP"
echo "Jalankan/restart development API setelah ini."
