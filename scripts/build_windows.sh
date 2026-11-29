#!/usr/bin/env bash
# =============================================================================
# Build paket Windows Byone Arena (server + database setup + installer).
#
# Kebutuhan:
#   - Go (untuk cross-compile)
#   - goversioninfo : go install github.com/josephspurrier/goversioninfo/cmd/goversioninfo@latest
#   - makensis      : apt-get install nsis
#   - osslsigncode  : opsional, untuk code signing (apt-get install osslsigncode)
#
# Pemakaian:
#   ./scripts/build_windows.sh                  # versi dari pkg/version/version.go
#   VERSION=1.1.1 ./scripts/build_windows.sh
#
# Code signing (opsional tetapi sangat disarankan):
#   SIGN_PFX=/path/cert.pfx SIGN_PFX_PASSWORD=rahasia ./scripts/build_windows.sh
#
# Hasil di dist/windows/:
#   byone-arena-setup-<versi>.exe
#   payload/ (isi mentah, untuk diagnosis)
#   SHA256SUMS.txt
# =============================================================================
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

DEFAULT_VERSION="$(sed -n 's/^var Version = "\(.*\)"/\1/p' pkg/version/version.go)"
VERSION="${VERSION:-$DEFAULT_VERSION}"
if ! [[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "ERROR: VERSION harus format x.y.z (contoh 1.1.1)" >&2
  exit 1
fi

DIST="$ROOT/dist/windows"
PAYLOAD="$DIST/payload"
PKG="$ROOT/packaging/windows"
LICENSE_URL="${LICENSE_SERVER_URL:-https://license.byonebilling.id}"

command -v go >/dev/null || { echo "ERROR: go tidak ditemukan" >&2; exit 1; }
command -v goversioninfo >/dev/null || {
  echo "ERROR: goversioninfo tidak ditemukan." >&2
  echo "  Install: go install github.com/josephspurrier/goversioninfo/cmd/goversioninfo@latest" >&2
  exit 1
}
command -v makensis >/dev/null || { echo "ERROR: makensis tidak ditemukan (apt-get install nsis)" >&2; exit 1; }
command -v python3 >/dev/null || { echo "ERROR: python3 tidak ditemukan" >&2; exit 1; }

if [[ -z "${SIGN_PFX:-}" ]]; then
  echo "  ! Code signing dilewati (set SIGN_PFX untuk rilis publik)."
fi

sign_file() {
  local file="$1"
  if [[ -z "${SIGN_PFX:-}" ]]; then
    return 0
  fi
  command -v osslsigncode >/dev/null || {
    echo "ERROR: SIGN_PFX diisi tetapi osslsigncode tidak tersedia." >&2
    exit 1
  }
  echo "  • menandatangani $(basename "$file")"
  osslsigncode sign \
    -pkcs12 "$SIGN_PFX" \
    -pass "${SIGN_PFX_PASSWORD:-}" \
    -n "Byone Arena" \
    -i "https://byonebilling.id" \
    -ts "${SIGN_TIMESTAMP_URL:-http://timestamp.digicert.com}" \
    -in "$file" -out "$file.signed"
  mv "$file.signed" "$file"
}

echo "▶ Build Windows v$VERSION"
rm -rf "$DIST"
mkdir -p "$PAYLOAD"

# ── 1. Version resource ────────────────────────────────────────────────────
echo "  • menyiapkan version info"
python3 - "$PKG" "$VERSION" <<'PY'
import json, sys, pathlib
pkg, ver = pathlib.Path(sys.argv[1]), sys.argv[2]
major, minor, patch = (int(x) for x in ver.split("."))
manifest = (pkg / "app.manifest").read_text().replace("__VERSION__", f"{major}.{minor}.{patch}.0")
(pkg / "app.manifest.build").write_text(manifest)
for name in ("versioninfo-server.json", "versioninfo-migrate.json"):
    d = json.loads((pkg / name).read_text())
    d["FixedFileInfo"]["FileVersion"] = {"Major": major, "Minor": minor, "Patch": patch, "Build": 0}
    d["FixedFileInfo"]["ProductVersion"] = {"Major": major, "Minor": minor, "Patch": patch, "Build": 0}
    d["StringFileInfo"]["FileVersion"] = f"{major}.{minor}.{patch}.0"
    d["StringFileInfo"]["ProductVersion"] = ver
    d["ManifestPath"] = "app.manifest.build"
    (pkg / (name + ".build.json")).write_text(json.dumps(d, indent=2))
PY

( cd "$PKG" \
  && goversioninfo -64 -o "$ROOT/cmd/server/resource_windows_amd64.syso" versioninfo-server.json.build.json \
  && goversioninfo -64 -o "$ROOT/cmd/migrate/resource_windows_amd64.syso" versioninfo-migrate.json.build.json )
rm -f "$PKG"/*.build.json "$PKG"/app.manifest.build

# ── 2. Cross-compile ───────────────────────────────────────────────────────
echo "  • kompilasi server & migration runner (windows/amd64)"
LDFLAGS="-s -w -X byone-arena/pkg/version.Version=$VERSION"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 \
  go build -trimpath -ldflags="$LDFLAGS" -o "$PAYLOAD/byone-server.exe" ./cmd/server
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 \
  go build -trimpath -ldflags="$LDFLAGS" -o "$PAYLOAD/byone-migrate.exe" ./cmd/migrate

# ── 3. Payload pendukung ───────────────────────────────────────────────────
echo "  • menyalin baseline & migrations"
cp -a "$ROOT/migrations_baseline" "$PAYLOAD/migrations_baseline"
cp -a "$ROOT/migrations" "$PAYLOAD/migrations"
mkdir -p "$PAYLOAD/docs"
cat > "$PAYLOAD/.env.example" <<ENV
# ==========================================
# Byone Arena - Konfigurasi Server
# ==========================================
APP_NAME=Byone Arena
APP_VERSION=$VERSION
APP_ENV=production
PORT=8080
LOG_LEVEL=info

# ==========================================
# Database PostgreSQL (WAJIB DIISI)
# ==========================================
DB_HOST=localhost
DB_PORT=5432
DB_USER=postgres
DB_PASSWORD=GANTI_DENGAN_PASSWORD_DATABASE
DB_NAME=byone_arena
DB_SSLMODE=disable

# ==========================================
# White-label (biarkan default)
# ==========================================
SP_PREFIX=byone

# ==========================================
# JWT (kosong = dibuat otomatis)
# ==========================================
JWT_SECRET=
JWT_EXPIRE_HOURS=24

# ==========================================
# License server ByoneBilling (sudah disiapkan)
# ==========================================
LICENSE_SERVER_URL=$LICENSE_URL
LICENSE_HTTP_TIMEOUT_SECONDS=10
LICENSE_HEARTBEAT_MINUTES=30
ENV

cp -a "$ROOT/docs/PANDUAN_INSTALL_WINDOWS.md" "$PAYLOAD/docs/" 2>/dev/null || true
cp -a "$ROOT/docs/LISENSI.md" "$PAYLOAD/docs/" 2>/dev/null || true
cp -a "$ROOT/docs/WINDOWS_CODE_SIGNING.md" "$PAYLOAD/docs/" 2>/dev/null || true
cp -a "$ROOT/docs/BASELINE.md" "$PAYLOAD/docs/" 2>/dev/null || true

cat > "$PAYLOAD/start-server.cmd" <<'CMD'
@echo off
rem Mode console untuk troubleshooting. .env hanya bisa dibaca admin.
net session >nul 2>&1
if errorlevel 1 (
  powershell -NoProfile -Command "Start-Process -FilePath '%~f0' -Verb RunAs"
  exit /b
)
cd /d "%~dp0"
"%~dp0byone-server.exe"
echo.
echo Server berhenti. Tekan tombol apa saja untuk menutup.
pause >nul
CMD

cat > "$PAYLOAD/install-service.cmd" <<'CMD'
@echo off
setlocal
chcp 65001 >nul

set "QUIET=0"
if /I "%~1"=="-quiet" set "QUIET=1"

net session >nul 2>&1
if errorlevel 1 (
  echo [GAGAL] Jalankan sebagai Administrator.
  if "%QUIET%"=="0" pause
  exit /b 1
)

cd /d "%~dp0"

rem Firewall untuk akses LAN (TCP API + UDP discovery).
netsh advfirewall firewall delete rule name="Byone Arena Server" >nul 2>&1
netsh advfirewall firewall add rule name="Byone Arena Server" dir=in action=allow protocol=TCP localport=8080 profile=private,domain >nul
netsh advfirewall firewall delete rule name="Byone Arena Discovery" >nul 2>&1
netsh advfirewall firewall add rule name="Byone Arena Discovery" dir=in action=allow protocol=UDP localport=47823 profile=private,domain >nul

sc query ByoneArenaServer >nul 2>&1
if not errorlevel 1 (
  sc stop ByoneArenaServer >nul 2>&1
  ping -n 4 127.0.0.1 >nul
)
sc delete ByoneArenaServer >nul 2>&1
ping -n 2 127.0.0.1 >nul

sc create ByoneArenaServer binPath= "\"%~dp0byone-server.exe\"" start= auto DisplayName= "Byone Arena Server"
if errorlevel 1 (
  echo [GAGAL] Tidak dapat membuat Windows Service.
  if "%QUIET%"=="0" pause
  exit /b 1
)
sc description ByoneArenaServer "Backend Byone Arena (auto-start)" >nul
sc failure ByoneArenaServer reset= 86400 actions= restart/60000/restart/60000/restart/60000 >nul
sc start ByoneArenaServer
if errorlevel 1 (
  echo [GAGAL] Service terpasang tetapi gagal dijalankan.
  echo Lihat C:\ProgramData\ByoneArena\logs\server.log
  if "%QUIET%"=="0" pause
  exit /b 1
)
echo [OK] Windows Service ByoneArenaServer berjalan.
CMD

cat > "$PAYLOAD/run-migrate.cmd" <<'CMD'
@echo off
setlocal
chcp 65001 >nul
title Byone Arena - Setup Database

rem Setup database butuh hak admin (service + akses .env).
net session >nul 2>&1
if errorlevel 1 (
  powershell -NoProfile -Command "Start-Process -FilePath '%~f0' -Verb RunAs"
  exit /b
)

cd /d "%~dp0"
echo =============================================
echo    BYONE ARENA - SETUP DATABASE
echo =============================================
echo.

"%~dp0byone-migrate.exe" -create-db
if errorlevel 1 (
  echo.
  echo [GAGAL] Periksa pesan di atas dan file .env.
  pause
  exit /b 1
)

rem Pastikan Windows Service terpasang dan berjalan.
call "%~dp0install-service.cmd"
if errorlevel 1 (
  pause
  exit /b 1
)

echo.
echo [OK] Database siap. Service ByoneArenaServer sudah dijalankan.
echo      Dashboard: http://localhost:8080
echo.
pause
CMD

cat > "$PAYLOAD/README-WINDOWS.txt" <<TXT
BYONE ARENA - SERVER (WINDOWS) v$VERSION

INSTALASI (cara disarankan)
1. Install PostgreSQL 16+ dan catat password user "postgres".
2. Jalankan installer byone-arena-setup-$VERSION.exe.
3. Isi 4 kolom: host (localhost), user, password, nama database.
   Installer membuat .env, menyiapkan database, dan memasang Windows Service.
4. Buka http://localhost:8080
5. Login awal: admin / admin123 (segera ganti).
6. Aktivasi lisensi (impor .lic offline atau QR online) sebelum menu dipakai.

Jika perlu mengulang setup database:
  Start Menu > Byone Arena > Setup Database

PERINTAH SERVICE (Command Prompt sebagai Administrator)
  sc query ByoneArenaServer
  sc stop ByoneArenaServer
  sc start ByoneArenaServer

LOG
  C:\\ProgramData\\ByoneArena\\logs\\server.log

KONFIGURASI
  \$INSTDIR\\.env

CATATAN KEAMANAN
- Installer sebaiknya ditandatangani (code signing) agar SmartScreen tidak
  menampilkan "Unknown publisher".
- Jika Windows memblokir file: klik kanan file > Properties > Unblock.
- Jangan menonaktifkan Windows Defender. Laporkan false positive ke Microsoft
  bila perlu (lihat docs/WINDOWS_CODE_SIGNING.md).
TXT

# Batch file lebih aman memakai CRLF di Windows.
for cmd_file in "$PAYLOAD"/*.cmd; do
  sed -i 's/$/\r/' "$cmd_file"
done

# ── 4. Tanda tangan binary ─────────────────────────────────────────────────
sign_file "$PAYLOAD/byone-server.exe"
sign_file "$PAYLOAD/byone-migrate.exe"

# ── 5. Installer ───────────────────────────────────────────────────────────
echo "  • membuat installer NSIS"
OUTFILE="$DIST/byone-arena-setup-$VERSION.exe"
( cd "$PKG" && makensis -DPAYLOAD="$PAYLOAD" -DOUTFILE="$OUTFILE" -DVERSION="$VERSION" -DLICENSE_URL="$LICENSE_URL" installer.nsi )

sign_file "$OUTFILE"

# ── 6. Checksum ────────────────────────────────────────────────────────────
echo "  • menghitung SHA-256"
( cd "$DIST" && sha256sum "byone-arena-setup-$VERSION.exe" "payload/byone-server.exe" "payload/byone-migrate.exe" > SHA256SUMS.txt )

echo
echo "OK - Selesai"
echo "   Installer : $OUTFILE"
echo "   Ukuran    : $(du -h "$OUTFILE" | cut -f1)"
echo "   Checksum  : $DIST/SHA256SUMS.txt"
echo
cat "$DIST/SHA256SUMS.txt"