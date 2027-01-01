# Baseline Database (Vendor)

Folder `migrations_baseline/` berisi dua file yang dipakai installer untuk
instalasi baru di komputer client:

| File | Isi |
|---|---|
| `01_tables.sql` | Semua tabel, index, constraint, seed wajib, dan record migrasi. |
| `02_procedures.sql` | Semua function/stored procedure dan trigger. |

Tujuannya: client tidak perlu menjalankan puluhan file migration satu per
satu. Setelah baseline, `byone-migrate.exe` tetap memeriksa folder
`migrations/` untuk migration yang lebih baru.

> Folder ini **tidak di-commit ke GitHub** dan hanya disertakan di paket
> installer. Jangan mengedit database client secara manual.

## Cakupan saat ini (development)

- Setara dengan `migrations/000001` sampai `000119`.
- `000062`–`000064` sudah dihapus pada refactor lisensi dan tidak dipakai lagi.
- Baseline diregenerasi 1 Januari 2027 dan sudah memuat seluruh function/table sampai `000119`,
  termasuk target pemulihan sesi, koreksi poin member, pembatalan sesi dengan tagihan pending,
  konfirmasi pembayaran sesi cancelled, laporan/grafik berbasis tanggal transaksi,
  registry kamera CCTV (`cctv_cameras`), pembayaran paket dengan tunai + poin
  (`loyalty_points_per_10k`, `loyalty_point_min_shortfall`, metode pembayaran `points`),
  hitungan transaksi laporan yang tidak menggandakan baris poin, wrapper
  `StartSessionWithPackage` 5-parameter, sesi tanpa jam dengan pause
  (`is_open_ended`, `paused_at`, `paused_seconds`), serta ringkasan transaksi stik, pembayaran langsung saat sesi tanpa jam diakhiri, dan filter setoran berdasarkan periode kewajiban.
- Record migrasi di tabel `migrations`: 116 baris (000001–000119, tanpa 000062–000064).

## Kapan baseline harus diperbarui

Setiap kali ada migration baru (`000066`, `000067`, dst.) yang perubahan
skemanya harus tersedia pada instalasi baru:

1. Tambahkan perubahan ke baseline (cara paling aman: regenerate dari
   database bersih yang menjalankan seluruh migration).
2. Pastikan record migration baru ikut ditulis ke tabel `migrations`.
3. Jalankan verifikasi:

   ```bash
   PGHOST=localhost PGUSER=postgres ./scripts/verify_baseline.sh
   ```

   Script membuat dua database sementara lalu membandingkan kolom, function,
   index, trigger, constraint, sequence, extension, dan data seed. Script
   akan gagal bila ada objek yang tertinggal.

## Regenerasi baseline

Baseline dibuat dari database PostgreSQL bersih yang sudah menjalankan semua
migration:

```bash
createdb byone_baseline_tmp
psql -d byone_baseline_tmp -c "CREATE TABLE migrations (version varchar(20) PRIMARY KEY, filename varchar(255) NOT NULL);"
for f in $(ls migrations/*.up.sql | sort); do
  sed 's/__SP__/byone/g' "$f" | psql -v ON_ERROR_STOP=1 -d byone_baseline_tmp -f -
  v=$(basename "$f" | cut -d_ -f1)
  psql -d byone_baseline_tmp -c "INSERT INTO migrations(version,filename) VALUES ('$v','$(basename "$f")') ON CONFLICT DO NOTHING;"
done
```

Lalu pisahkan dump menjadi tabel + data (`01_tables.sql`) dan function/trigger
(`02_procedures.sql`). Bagian penting yang harus dipertahankan:

- `CREATE EXTENSION IF NOT EXISTS "uuid-ossp";`
- seed user default (`admin`, `kasir`, `owner`) dengan `must_change_password`;
- `app_settings`, voucher `GRATIS`, promo bonus;
- `server_identity` dibuat sekali;
- baris tabel `migrations` untuk semua versi yang tercakup;
- function `byoneUpdateLicenseToken` bila migration `000065` sudah ada.

> Baseline memakai prefix `byone`. Jika client memakai `SP_PREFIX` lain,
> `byone-migrate.exe` mengganti prefix pada file procedures saat dijalankan.

## Verifikasi cepat manual

```bash
# database baseline
createdb cek_base
psql -d cek_base -f migrations_baseline/01_tables.sql
psql -d cek_base -f migrations_baseline/02_procedures.sql

# bandingkan dengan database yang menjalankan semua migration
# (lihat scripts/verify_baseline.sh untuk perbandingan otomatis)
```

Perbedaan teks constraint `CHECK` seperti `ANY (ARRAY[...])` vs `IN (...)`
adalah perbedaan deparse PostgreSQL yang **semantically sama**; script
verifikasi sengaja mengabaikan perbedaan kosmetik ini.

## Alur pengembangan (wajib)

Sebelum mengerjakan fix:

1. **Backup production → restore ke development** dengan script:
   ```bash
   sudo ./scripts/sync_prod_to_dev.sh
   ```
   Script membuat dump di `/opt/byone-arena/backups`, menghapus/membuat ulang
   database `byone_arena`, lalu me-restore data production ke development.
2. Hentikan dev API sebelum restore, lalu jalankan/restart dev API setelahnya.
3. Kerjakan fix dan migration **di development** terlebih dahulu, uji di sana.
4. Setiap perubahan database wajib berupa file migration baru.
5. Setelah migration berubah, regenerasi baseline dan jalankan
   `PGUSER=postgres ./scripts/verify_baseline.sh` sampai lulus.
6. Build aplikasi admin satu kali setelah fix stabil, uji di folder uji,
   baru promosikan ke production. Update aplikasi TV hanya jika memang
   perbaikannya ada di sisi client TV.

## Checklist rilis

- [ ] `scripts/verify_baseline.sh` lulus.
- [ ] `byone-migrate.exe` diuji pada database kosong.
- [ ] `byone-migrate.exe` dijalankan dua kali (idempotent).
- [ ] Installer diuji di Windows 10/11 bersih.
- [ ] Versi di `pkg/version/version.go` dinaikkan.