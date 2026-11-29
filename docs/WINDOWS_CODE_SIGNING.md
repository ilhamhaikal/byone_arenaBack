# Windows: Code Signing & Mengurangi Blokir SmartScreen

Dokumen ini untuk **vendor/developer**. Tujuan: meminimalkan kasus
`byone-server.exe` atau installer diblokir Windows Defender/SmartScreen.

> Penting: **code signing** di sini adalah *Authenticode* (identitas penerbit
> untuk Windows), **bukan** signature lisensi Ed25519. Keduanya berbeda.

## 1. Kenapa sering diblokir

- EXE/installer tidak ditandatangani → penerbit "Unknown".
- Belum punya reputasi (baru, sedikit pengguna, dikirim lewat ZIP/WhatsApp).
- Heuristik antivirus sering salah tuduh binary Go yang statically linked.
- File hasil unduhan membawa *Mark-of-the-Web*.
- Server membuka port → memicu prompt firewall (bukan antivirus).

## 2. Mitigasi yang sudah disiapkan

- **Icon + version info** ditempel ke EXE (CompanyName, ProductName,
  FileDescription, FileVersion, LegalCopyright, OriginalFilename).
- **Manifest** `asInvoker`, kompatibel Windows 10/11, long-path aware.
- **Installer NSIS** yang memasang ke `Program Files`, menulis `.env`,
  menjalankan baseline, memasang **Windows Service**, dan membuka port 8080
  hanya untuk profil private/domain.
- **Checksum SHA-256** (`dist/windows/SHA256SUMS.txt`).
- **Rotation log** di `C:\ProgramData\ByoneArena\logs`.
- Binary tidak di-pack/obfuscate (UPX dsb.) agar tidak memicu heuristik.

### Build paket Windows

```bash
# sekali saja
go install github.com/josephspurrier/goversioninfo/cmd/goversioninfo@latest
sudo apt-get install -y nsis osslsigncode

# setiap rilis
VERSION=1.1.1 ./scripts/build_windows.sh
```

Hasil:

```text
dist/windows/byone-arena-setup-1.1.1.exe
dist/windows/payload/byone-server.exe
dist/windows/payload/byone-migrate.exe
dist/windows/SHA256SUMS.txt
```

## 3. Code signing otomatis dari build script

Build script akan menandatangani kedua EXE **dan** installer bila variabel
berikut diisi:

```bash
SIGN_PFX=/path/ke/cert.pfx \
SIGN_PFX_PASSWORD='password-pfx' \
VERSION=1.1.1 \
./scripts/build_windows.sh
```

Urutannya: build EXE → sign EXE → build installer → sign installer → checksum.
Timestamp default: `http://timestamp.digicert.com` (bisa diganti lewat
`SIGN_TIMESTAMP_URL`).

Jika `SIGN_PFX` diisi tetapi `osslsigncode` tidak tersedia, build berhenti
dengan error — lebih baik gagal daripada diam-diam menghasilkan file unsigned.

### Manual (Windows, signtool)

```bat
signtool sign /fd SHA256 /tr http://timestamp.digicert.com /td SHA256 /a ^
  "dist\windows\payload\byone-server.exe"
signtool sign /fd SHA256 /tr http://timestamp.digicert.com /td SHA256 /a ^
  "dist\windows\payload\byone-migrate.exe"
signtool sign /fd SHA256 /tr http://timestamp.digicert.com /td SHA256 /a ^
  "dist\windows\byone-arena-setup-1.1.1.exe"
```

### Manual (Linux, osslsigncode)

```bash
osslsigncode sign -pkcs12 cert.pfx -pass "$PFX_PASS" \
  -n "Byone Arena" -i "https://byonebilling.id" \
  -ts http://timestamp.digicert.com \
  -in dist/windows/payload/byone-server.exe \
  -out dist/windows/payload/byone-server-signed.exe
```

Lakukan untuk `byone-server.exe`, `byone-migrate.exe`, lalu bangun ulang
installer dengan file yang sudah ditandatangani.

## 4. Jenis sertifikat

| Opsi | Biaya (kisaran) | Efek | Catatan |
|---|---|---|---|
| OV certificate | ±Rp 3–6 jt/tahun | Nama penerbit muncul; reputasi SmartScreen bertahap | Perlu dokumen usaha |
| EV certificate | ±Rp 6–12 jt/tahun | Kepercayaan SmartScreen instan | Biasanya hardware token |
| Azure Trusted Signing | Langganan bulanan | Mirip OV/EV, tanpa token fisik | Ada syarat kelayakan |

Code signing **tidak menjamin 0 peringatan**, tetapi menghilangkan
"Unknown publisher" dan menurunkan drastis flag AV.

## 5. Lapor false positive (gratis, wajib dicoba lebih dulu)

1. Buka <https://www.microsoft.com/en-us/wdsi/filesubmission>.
2. Pilih **Home customer** / **Software developer**.
3. Unggah installer atau EXE yang dituduh.
4. Deskripsi: "Legitimate Point-of-Sale server for game rental, built with Go. False positive."
5. Sertakan SHA-256 dari `SHA256SUMS.txt`.

Jika file berubah (versi baru), mungkin perlu lapor lagi.

## 6. Batasan yang jujur

| Kondisi | Tanpa sertifikat | Dengan sertifikat |
|---|---|---|
| Defender salah tuduh | Bisa dilaporkan, menunggu | Lebih jarang |
| SmartScreen "Unknown publisher" | Muncul untuk file baru | Berkurang/hilang |
| Windows 11 Smart App Control | **Bisa blokir total** | Diperlukan signing |
| Banyak klien & sering update | Reputasi tidak terbangun | Lebih stabil |

> **Jangan** menonaktifkan Windows Defender atau menambahkan exclusion di
> komputer client. Itu menurunkan keamanan dan bukan solusi distribusi.

## 7. Checklist setiap rilis

- [ ] Naikkan `pkg/version/version.go` (mis. `1.1.1`).
- [ ] Jalankan `VERSION=1.1.1 ./scripts/build_windows.sh`.
- [ ] (Disarankan) tanda tangani dengan `SIGN_PFX`.
- [ ] Uji installer di Windows 10/11 bersih: database baru, service jalan,
      dashboard terbuka, reboot tetap jalan.
- [ ] Cek di <https://www.virustotal.com>.
- [ ] Jika ada flag: lapor false positive + simpan nomor tiket.
- [ ] Simpan `SHA256SUMS.txt` bersama rilis.