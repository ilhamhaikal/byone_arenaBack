# Packaging Windows

Folder ini berisi bahan untuk membangun paket Windows Byone Arena.

| File | Fungsi |
|---|---|
| `app.ico` | Icon aplikasi (multi-ukuran) |
| `app.manifest` | Manifest Windows; `__VERSION__` diisi saat build |
| `versioninfo-server.json` | Version info `byone-server.exe` |
| `versioninfo-migrate.json` | Version info `byone-migrate.exe` |
| `installer.nsi` | Skrip installer NSIS |

## Dua binary

| Binary | Fungsi |
|---|---|
| `byone-server.exe` | Backend API. Bisa berjalan sebagai console atau Windows Service. |
| `byone-migrate.exe` | Setup/upgrade database. Memakai baseline 2 file untuk instalasi baru. |

## Alur installer

1. Pengguna mengisi host, port, user, password, dan nama database.
2. Installer menulis `.env` (ACL: SYSTEM + Administrators).
3. `byone-migrate.exe -create-db` membuat database (bila perlu), menjalankan
   `migrations_baseline/01_tables.sql` + `02_procedures.sql`, lalu migration
   tambahan.
4. Installer memasang Windows Service `ByoneArenaServer` (auto-start,
   recovery restart 60 detik) dan aturan firewall port 8080.

## Cara build

Jangan memanggil `makensis`/`goversioninfo` manual. Gunakan:

```bash
VERSION=1.1.1 ./scripts/build_windows.sh
```

Skrip akan:
1. Mengisi versi ke version info & manifest.
2. Menghasilkan `resource_windows_amd64.syso` untuk `cmd/server` dan `cmd/migrate`.
3. Cross-compile dua binary Windows.
4. Menyiapkan payload (baseline, migrations, `.env.example`, docs, cmd).
5. (Opsional) menandatangani EXE dan installer.
6. Membuat installer NSIS + `SHA256SUMS.txt`.

Hasil di `dist/windows/`.

## Code signing

Build script mendukung signing otomatis:

```bash
SIGN_PFX=/path/cert.pfx SIGN_PFX_PASSWORD=rahasia \
  VERSION=1.1.1 ./scripts/build_windows.sh
```

Lihat `docs/WINDOWS_CODE_SIGNING.md` untuk detail dan batasan SmartScreen.

## Catatan

- `app.manifest` memakai `__VERSION__` karena versi diisi saat build.
- `.syso` yang sudah dihasilkan ikut disimpan agar `go build` biasa tetap
  membawa icon & version info.
- Installer mempertahankan `.env` saat upgrade/uninstall agar password
  database tidak hilang.
- Database PostgreSQL tidak pernah dihapus oleh installer/uninstaller.