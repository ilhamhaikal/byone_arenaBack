# Panduan Install Byone Arena di Windows

Panduan ini untuk **Windows 10/11 64-bit**. Installer sudah menyiapkan hampir
semua hal; Anda hanya perlu mengisi konfigurasi PostgreSQL.

> **Yang perlu Anda siapkan:** PostgreSQL 16 atau lebih baru, dan password
> user `postgres` yang dibuat saat instalasi PostgreSQL.

---

## 1. Install PostgreSQL (sekali saja)

1. Unduh PostgreSQL dari <https://www.enterprisedb.com/downloads/postgres-postgresql-downloads>.
   Pilih **Windows x86-64**, versi 16 atau lebih baru.
2. Jalankan installer PostgreSQL, klik **Next** sampai halaman **Password**.
3. Isi password untuk user `postgres`, lalu **catat password tersebut**.
4. Biarkan port default **5432**. Selesaikan instalasi.

Setelah selesai, PostgreSQL otomatis berjalan sebagai Windows Service.
Anda tidak perlu membuka pgAdmin untuk membuat database — installer Byone
Arena akan membuatnya.

---

## 2. Jalankan Installer Byone Arena

1. Klik dua kali `byone-arena-setup-1.1.1.exe`.
2. Jika muncul **"Windows protected your PC"**:
   - Klik **More info** → **Run anyway** (hanya jika file berasal dari kami
     dan checksum-nya cocok), atau
   - gunakan rilis yang sudah **ditandatangani** agar nama penerbit muncul.
3. Klik **Next** sampai halaman **Konfigurasi Database**.
4. Isi kolom berikut:

   | Kolom | Contoh | Keterangan |
   |---|---|---|
   | Host | `localhost` | Biarkan default bila PostgreSQL di komputer ini |
   | Port | `5432` | Port default PostgreSQL |
   | User | `postgres` | User database |
   | Password | *(password Anda)* | Password yang dibuat saat install PostgreSQL |
   | Nama database | `byone_arena` | Akan dibuat otomatis bila belum ada |

5. Biarkan opsi **"Jalankan backend otomatis saat Windows menyala"** tercentang.
6. Klik **Install**. Installer akan:
   - menulis file `.env` (hanya SYSTEM/Administrator yang bisa membaca),
   - membuat database bila belum ada,
   - menjalankan **baseline** (2 file: tabel + stored procedure) lalu migration tambahan,
   - memasang **Windows Service** `ByoneArenaServer`,
   - menambahkan aturan firewall port **8080**,
   - membuat shortcut Start Menu.
7. Setelah selesai, buka browser: **<http://localhost:8080>**.
8. **Aktivasi lisensi wajib dilakukan sebelum menu bisa dipakai.** Di halaman
   Lisensi, salin **ID Server** dan **ID Perangkat**, kirim ke vendor, lalu
   impor file `.lic` (bisa offline) atau gunakan Aktivasi Online jika ada
   internet. Selama lisensi belum aktif, seluruh menu terkunci.

Login awal:

```text
Username: admin
Password: admin123
```

> Segera ganti password setelah login pertama.

---

## 3. Yang Sudah Diatur Otomatis

| Pengaturan | Nilai |
|---|---|
| Port backend | `8080` |
| License server | `https://license.byonebilling.id` |
| JWT secret | dibuat otomatis di `C:\ProgramData\ByoneArena\jwt.secret` |
| Public key lisensi | tertanam di binary |
| Database timezone | `Asia/Jakarta` |
| Auto-start | Windows Service `ByoneArenaServer` |
| Log server | `C:\ProgramData\ByoneArena\logs\server.log` |

File konfigurasi: `C:\Program Files\Byone Arena\.env`

---

## 4. Perintah Service (opsional)

Buka **Command Prompt sebagai Administrator**:

```bat
sc query ByoneArenaServer
sc stop ByoneArenaServer
sc start ByoneArenaServer
```

Jika service berhenti karena crash, Windows otomatis mencoba menjalankannya
lagi setelah 60 detik (konfigurasi recovery dari installer).

---

## 5. Jika Perlu Setup Database Ulang

Buka **Start Menu → Byone Arena → Setup Database**.

Perintah tersebut akan meminta hak Administrator, menjalankan
`byone-migrate.exe`, lalu memastikan service berjalan.

Jika ingin menjalankan manual dari Command Prompt (Administrator):

```bat
cd "C:\Program Files\Byone Arena"
byone-migrate.exe -create-db
```

- Instalasi baru memakai `migrations_baseline\01_tables.sql` dan
  `02_procedures.sql` (2 file).
- Folder `migrations\` dipakai untuk upgrade versi berikutnya.
- Migration yang sudah pernah dijalankan dicatat di tabel `migrations`,
  sehingga aman dijalankan berulang.

---

## 6. Menjalankan Tanpa Auto-start

Jika opsi auto-start tidak dicentang:

- **Start Menu → Byone Arena → Start Server**, atau
- buka Command Prompt di folder instalasi lalu jalankan `byone-server.exe`.

Jendela console harus tetap terbuka selama server dipakai.

---

## 7. Update ke Versi Baru

1. Unduh installer versi terbaru.
2. Jalankan installer. File `.env` **tidak ditimpa**.
3. Installer menjalankan baseline/migration tambahan dan memperbarui service.

Database dan password tidak berubah. Tetap buat backup database sebelum update.

---

## 8. Troubleshooting

### "Setup database gagal"

- Pastikan PostgreSQL berjalan: buka **Services** → cari `postgresql-x64-16`.
- Periksa kembali password di `.env` atau di halaman installer.
- Pastikan user punya hak membuat database, atau buat database manual di
  pgAdmin dengan nama yang sama.

### Dashboard tidak terbuka

```bat
sc query ByoneArenaServer
type C:\ProgramData\ByoneArena\logs\server.log
```

Penyebab umum:

- Port 8080 dipakai aplikasi lain → hentikan aplikasi tersebut.
- Password database berubah setelah instalasi → edit `.env`, lalu jalankan
  **Setup Database** lagi.
- PostgreSQL belum jalan.

### Windows Firewall

Installer menambahkan aturan untuk **private/domain network**. Jika komputer
berada di jaringan **Public**, ubah jaringan menjadi Private atau tambahkan
aturan manual:

```bat
netsh advfirewall firewall add rule name="Byone Arena Server" dir=in action=allow protocol=TCP localport=8080
```

### "Windows protected your PC" / antivirus

- Pastikan file diunduh dari sumber resmi dan cocokkan SHA-256 dengan
  `SHA256SUMS.txt`.
- File yang dikirim lewat ZIP/WhatsApp dapat membawa tanda "Mark of the Web".
  Klik kanan file → **Properties** → centang **Unblock**.
- Jangan mematikan Windows Defender. Jika terjadi false positive, laporkan ke
  Microsoft (lihat `docs/WINDOWS_CODE_SIGNING.md`).
- Rilis resmi sebaiknya ditandatangani secara digital (code signing).

### Uninstall

**Settings → Apps → Byone Arena → Uninstall**, atau jalankan `uninstall.exe`
di folder instalasi. Database PostgreSQL **tidak dihapus**. File `.env`
sengaja dipertahankan agar password database tidak hilang; hapus manual bila
tidak diperlukan lagi.

---

## 9. Untuk Vendor: Membuat Installer

```bash
VERSION=1.1.1 ./scripts/build_windows.sh

# dengan code signing
SIGN_PFX=/path/cert.pfx SIGN_PFX_PASSWORD=rahasia \
  VERSION=1.1.1 ./scripts/build_windows.sh
```

Hasil di `dist/windows/`:

```text
byone-arena-setup-1.1.1.exe
payload/byone-server.exe
payload/byone-migrate.exe
SHA256SUMS.txt
```

Uji installer di Windows 10/11 bersih sebelum dikirim ke client.