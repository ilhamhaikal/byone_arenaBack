# UAT & Dry-Run Report — Byone Arena 1.1.2

Tanggal: 5 Desember 2026
Lingkungan: development (clone database, bukan produksi)
Versi backend/frontend: 1.1.2

## Ringkasan

| Area | Hasil |
|---|---|
| Smoke test API | PASS |
| UAT alur API (auth, sesi, bayar, setoran, piutang, laporan) | **40/40 PASS** |
| Integrasi lisensi billing ↔ license server vendor | **70/70 PASS** |
| UAT UI portal vendor (Playwright) | **3/3 PASS** |
| `go test ./...` | PASS |
| `flutter test` | **38/38 PASS** |
| `flutter analyze` | **0 issue** (setelah cleanup) |
| Dry-run fresh install (baseline + 000070) | PASS |
| Dry-run upgrade database produksi lama (000018 → 000070) | PASS |
| Verifikasi baseline | PASS |
| TV pairing + tampilan konsol | PASS (1 unit) |
| Volume TV audible | BELUM diverifikasi |

## Database UAT

- `byone_uat_dev` — clone development, data bisnis dibersihkan, backend `:8083`.
- `byonearena_petugas_uat` — clone database produksi lama (`byone_arena_prod`, migration 000018), di-upgrade ke 000070.
- `byone_uat_fresh` — instalasi baru dari baseline + seluruh migration.
- Database dev asli dan TV tidak diubah oleh UAT.

## Alur yang lulus UAT

1. Login owner, admin, kasir.
2. Lisensi aktif dan `canStartBusiness=true`.
3. Konsol publik / overview.
4. Kasir ditolak membuka laporan.
5. Mulai sesi **bayar sekarang** → payment `paid`, kembalian benar.
6. Ringkasan setoran kasir.
7. Setoran kasir rental → konfirmasi admin.
8. Setoran admin rental → konfirmasi superadmin.
9. Admin tidak bisa mengonfirmasi setorannya sendiri.
10. Setoran makanan/minuman (kasir → admin → superadmin).
11. Mulai sesi **bayar nanti** → payment `pending`, kas `0`.
12. Piutang muncul di daftar kasir.
13. Serah terima piutang kasir → admin.
14. Admin menerima pembayaran → `received_by=admin`.
15. Logout kasir diblokir selama masih memegang piutang.
16. Batal sesi menghapus tagihan pending.
17. Logout kasir berhasil setelah bersih.
18. Laporan setoran rental dan makanan.
19. Laporan per petugas (login/logout/shift).
20. Laporan ringkasan.
21. Endpoint volume TV.

## Bug yang ditemukan dan diperbaiki selama UAT

- `CancelSession` gagal scan `console_id` (string → UUID) saat membatalkan sesi. Sudah diperbaiki.
- Pesan sukses mulai sesi selalu “pembayaran lunas” meskipun pending. Sudah diperbaiki.
- Test widget Controller Health gagal karena provider tidak bisa diinjeksi sumber simulasi. Sudah diperbaiki dengan parameter `source` khusus test.
- UAT awal memakai durasi 1 menit sehingga nominal prorata Rp 83; bukan bug aplikasi. UAT diulang dengan 60 menit dan lulus.
- 158 warning/info analyzer dibersihkan: `dart fix --apply` (136 fix) + perbaikan manual. Hasil akhir `No issues found`.

## UAT integrasi lisensi

Uji integrasi billing ↔ license server dijalankan terpisah dengan database UAT sendiri:

- **70/70 skenario PASS**: trial, aktivasi QR, perpanjangan, upgrade paket, revoke/reactivate, suspend, grace, expired, offline `.lic`, seat limit, hardware binding, rotasi kunci, dan penolakan request.
- **3/3 UAT UI portal vendor PASS** (login, ringkasan, client, lisensi, aktivasi, perpanjangan, audit, paket, logout).
- Migrasi fresh `0001`–`0012` dan upgrade `0010` → `0012` PASS.
- Mode produksi: cookie `HttpOnly`/`Secure`/`SameSite`, HSTS, CSP, dan CSRF PASS.

Detail lengkap: `byone_vendorBack/docs/UAT_LICENSE_2026-12-05.md`.

## Blocker sebelum release produksi

1. **Windows frontend masih 1.1.1** — belum ada Setoran, piutang, bayar nanti, volume, laporan setoran.
2. **Database produksi belum dimigrasikan secara nyata** — dry-run pada clone lulus, tetapi produksi asli belum.
3. **User/database produksi `byonearena_petugas` belum dibuat/dikonfigurasi.**
4. **License server/portal belum di-deploy ke produksi** — integrasi dan UAT lokal sudah lulus 70/70, tetapi service, database, domain HTTPS, dan lisensi produksi belum disiapkan.
5. **Installer Windows/Linux belum ditandatangani.**
6. **Domain API + HTTPS belum final.**
7. **UAT UI manual** (klik langsung di aplikasi admin) belum dijalankan penuh; UAT saat ini berbasis API + build/analyze.
8. **Volume TV audible** belum terverifikasi di speaker/HDMI; perintah sudah sampai ke client.
9. **TV unit lain** (`192.168.100.20–22`) masih offline.
10. ~~158 warning/info analyzer~~ **SELESAI** — analyzer sekarang 0 issue.

## Rekomendasi

- UAT development: **LULUS**.
- Status: **siap masuk tahap persiapan release**, belum siap langsung dilepas ke produksi umum.
- Urutan berikutnya:
  1. Siapkan database/user produksi `byonearena_petugas` + backup.
  2. Migrasi/baseline produksi dan verifikasi.
  3. Rebuild + tanda tangani frontend Windows 1.1.2.
  4. Jalankan license API/portal, terbitkan lisensi produksi, uji aktivasi.
  5. Finalisasi domain HTTPS.
  6. UAT UI manual + TV kedua/ketiga.
  7. Baru release.
