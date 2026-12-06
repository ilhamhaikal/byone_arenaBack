# Deployment Produksi Client Byone Arena — Garut

Tanggal: 5 Desember 2026

## Client

| Item | Nilai |
|---|---|
| Nama usaha | Byone Arena |
| Alamat | Garut |
| No. HP | 085973303899 |
| Client ID | `CL-HGCF735J` |
| License | **belum diterbitkan/diaktifkan** |

## Backend produksi

| Item | Nilai |
|---|---|
| Versi | 1.1.2 |
| Release | `/opt/byone-arena/releases/1.1.2` |
| Binary | `/opt/byone-arena/current/backend/byone-arena` |
| Service | `byone-arena-api` — active, enabled |
| Port | `8080` |
| Discovery TV | UDP `47823` |
| Database | `byone_arena_prod`, migration `000070` |
| License server | `https://license.byonearenabilling.id` |

Database produksi masih kosong:

```text
licenses : 0
consoles : 0
sessions : 0
```

## Admin Ubuntu

Paket:

```text
https://license.byonearenabilling.id/downloads/byone-arena-1.1.2-admin-linux-x64.tar.gz
```

Jalankan:

```bash
tar -xzf byone-arena-1.1.2-admin-linux-x64.tar.gz
cd bundle
./byone_arena
```

Default server: `http://localhost:8080/api/v1` jika admin dan backend satu mesin.
Jika beda mesin, isi `http://IP-SERVER:8080/api/v1` di halaman login.

Login awal:

```text
username: owner
password: owner123
```

Ganti password saat diminta.

## TV Android

APK:

```text
https://license.byonearenabilling.id/downloads/byone-arena-1.1.2.apk
```

Versi `1.1.2` (versionCode 8), package `com.byonearena.app`.
Install lewat flashdisk, lalu sambungkan TV ke LAN yang sama dengan server.
Jika discovery gagal, isi `http://IP-SERVER:8080/api/v1`.

## Paket lengkap

```text
https://license.byonearenabilling.id/downloads/client-byonearena-1.1.2-garut.tar.gz
```

Isi: backend Linux, admin Linux, APK TV, panduan aktivasi, checksum.

Checksum:

```text
https://license.byonearenabilling.id/downloads/SHA256SUMS.txt
```

## Aktivasi lisensi

Belum dilakukan. Alur client:

1. Login aplikasi admin sebagai `owner`.
2. Jika lisensi kosong, aplikasi otomatis membuka layar Lisensi dan membuat
   request aktivasi ke license server.
3. Login portal vendor:
   `https://byonearenabilling.id/admin/login`
   `byonearena@gmail.com` / password portal.
4. Pilih client **Byone Arena**, setujui/terbitkan lisensi.
5. Aplikasi polling dan aktif otomatis; jika perlu impor `.lic` manual.

## Catatan jaringan

Firewall server saat ini mengizinkan `8080/tcp` dan `47823/udp` dari
`192.168.100.0/24`. Admin/TV harus berada di LAN tersebut, memakai Tailscale,
atau firewall disesuaikan dengan subnet client.
