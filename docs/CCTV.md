# CCTV (Kamera IP di LAN)

Menu **CCTV** menampilkan live view kamera IP yang berada di jaringan yang sama
dengan server. Aplikasi client tidak membuka RTSP langsung; server yang menarik
stream, menyimpan frame terakhir di memori, lalu mengirim JPEG ke aplikasi.

## Arsitektur

```
Kamera IP ──RTSP/UDP──> server (ffmpeg) ──JPEG──> API /cctv/cameras/:id/snapshot ──> admin
```

- Satu kamera = **satu proses ffmpeg** (satu sesi RTSP), berapa pun jumlah
  penontonnya. Grid memakai polling 2 fps, fullscreen 8 fps; keduanya membaca
  frame yang sama.
- Stream dimatikan otomatis setelah 45 detik tanpa request, dan dimulai lagi
  saat ada request berikutnya.
- Password kamera disimpan terenkripsi AES-256-GCM (key diturunkan dari JWT
  secret server). Password tidak pernah dikirim kembali ke aplikasi.
- Kamera Yoosee yang diuji memakai stream utama `1920×2160` H.265, hanya
  menerima RTSP via UDP. Server menurunkan resolusi ke 1280 px untuk client.

## Kebutuhan server

- `ffmpeg` dan `ffprobe` tersedia di PATH, atau set:

  ```env
  FFMPEG_PATH=/usr/bin/ffmpeg
  FFPROBE_PATH=/usr/bin/ffprobe
  ```

- Server dan kamera harus saling terhubung di LAN. Untuk Yoosee, aktifkan
  RTSP/ONVIF di aplikasi Yoosee dan atur **password perangkat** (bukan password
  akun cloud Yoosee).
- Port default RTSP `554`. Path Yoosee biasanya `/onvif1`.
  Hikvision: `/Streaming/Channels/101`.
  Dahua: `/cam/realmonitor?channel=1&subtype=0`.

## Menambah kamera

1. Buka **Management → CCTV → Tambah Kamera**.
2. Isi nama, lokasi (opsional), IP/host, port (`554`), username perangkat
   (biasanya `admin`), password perangkat, dan path stream.
3. Klik **Tes Koneksi** untuk memastikan server bisa membuka stream.
4. Simpan. Kamera langsung tampil di grid dan bisa diklik untuk fullscreen.

Hak akses memakai permission `cctv` (lihat menu **User**). Default:
superadmin dan admin. Kasir tidak diberi akses. Aksi tambah/ubah membutuhkan
`cctv.write`; hapus membutuhkan `cctv.delete`.

## Endpoint

| Method | Path | Keterangan |
|---|---|---|
| GET | `/api/v1/cctv/cameras` | Daftar kamera (tanpa password) |
| POST | `/api/v1/cctv/cameras` | Tambah kamera |
| PUT | `/api/v1/cctv/cameras/:id` | Ubah kamera (password kosong = tetap) |
| DELETE | `/api/v1/cctv/cameras/:id` | Hapus kamera |
| POST | `/api/v1/cctv/test` | Tes koneksi memakai nilai form |
| GET | `/api/v1/cctv/cameras/:id/snapshot` | Frame JPEG terbaru |

## Keamanan

- Password kamera tidak dikembalikan oleh API; response hanya memuat
  `hasPassword`.
- Kredensial RTSP tetap terlihat di argumen proses `ffmpeg` pada server
  (`ps`/`/proc`). Batasi akses login ke server dan jalankan service dengan user
  khusus (production sudah memakai `svc-byone`).
- Jangan mengekspos endpoint CCTV ke internet tanpa VPN/reverse proxy yang
  aman. Menu ini dirancang untuk LAN.

## Troubleshooting

- **Tes koneksi gagal / 400 Bad Request**: periksa password perangkat, path,
  dan apakah RTSP diaktifkan di aplikasi kamera.
- **Gambar berhenti**: klik **Muat ulang** di fullscreen. Server akan memulai
  ulang ffmpeg bila frame basi.
- **Kamera tidak muncul di menu User**: berikan permission `cctv` (dan
  `cctv.write`/`cctv.delete` bila perlu) lewat Manajemen User.
- **CPU tinggi**: setiap kamera melakukan decode H.265. Kurangi jumlah kamera
  yang dibuka bersamaan atau turunkan fps/resolusi di
  `internal/delivery/http/handler/cctv_handler.go` (`FPS` dan `MaxWidth`).
- **FFmpeg tidak ditemukan**: pasang ffmpeg atau set `FFMPEG_PATH` dan
  `FFPROBE_PATH` di `.env`, lalu restart server.

## Database

Migration `000112_cctv_cameras` membuat tabel `cctv_cameras` dan memberikan
permission CCTV ke admin/superadmin yang sudah ada. Baseline
`migrations_baseline/` sudah disesuaikan; perubahan berikutnya wajib memakai
migration baru dan memperbarui baseline.
