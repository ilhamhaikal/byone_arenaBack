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

## Cakupan saat ini (v1.1.2)

- Setara dengan `migrations/000001` sampai `000061`, `000065`, `000066`, `000067`, `000068`, `000069`, dan `000070`.
- `000062`–`000064` sudah dihapus pada refactor lisensi dan tidak dipakai lagi.
- Berisi function `byoneUpdateLicenseToken` (dari `000065`), hitungan unit konsol (dari `000066`),
  tabel setoran tunai `cash_deposits`/`cash_deposit_items` (dari `000067`), kolom penerima kas dan tabel serah terima piutang `receivable_handovers` (dari `000068`), seluruh function setoran/piutang/laporan setoran (dari `000069`), serta opsi bayar di awal/bayar nanti pada sesi rental (dari `000070`).
- Record migrasi di tabel `migrations`: 67 baris (000001–000061 + 000065 + 000066 + 000067 + 000068 + 000069 + 000070).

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
for f in $(ls migrations/*.up.sql | sort); do
  sed 's/__SP__/byone/g' "$f" | psql -v ON_ERROR_STOP=1 -d byone_baseline_tmp -f -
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

## Checklist rilis

- [ ] `scripts/verify_baseline.sh` lulus.
- [ ] `byone-migrate.exe` diuji pada database kosong.
- [ ] `byone-migrate.exe` dijalankan dua kali (idempotent).
- [ ] Installer diuji di Windows 10/11 bersih.
- [ ] Versi di `pkg/version/version.go` dinaikkan.