-- 000112_cctv_cameras.up.sql
-- Registry kamera CCTV IP di LAN. Password kamera disimpan terenkripsi
-- (AES-256-GCM, lihat internal/cctv/cipher.go) dan tidak pernah dikirim
-- kembali ke aplikasi client.
--
-- Satu kamera hanya membuka SATU sesi RTSP (stream utama). Server yang
-- menurunkan resolusi/fps untuk grid & fullscreen, sehingga kamera tidak
-- kehabisan slot koneksi ketika ada beberapa penonton.
CREATE TABLE IF NOT EXISTS cctv_cameras (
    id           uuid PRIMARY KEY DEFAULT uuid_generate_v4(),
    name         varchar(100) NOT NULL,
    location     varchar(150) NOT NULL DEFAULT '',
    host         varchar(255) NOT NULL,
    port         integer NOT NULL DEFAULT 554,
    username     varchar(100) NOT NULL DEFAULT '',
    password_enc text NOT NULL DEFAULT '',
    stream_path  varchar(255) NOT NULL DEFAULT '/onvif1',
    enabled      boolean NOT NULL DEFAULT true,
    sort_order   integer NOT NULL DEFAULT 0,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT cctv_cameras_port_check CHECK (port BETWEEN 1 AND 65535)
);

CREATE INDEX IF NOT EXISTS idx_cctv_cameras_sort
    ON cctv_cameras (enabled DESC, sort_order, name);

-- Admin/superadmin yang sudah ada harus langsung mendapat menu CCTV.
-- Superadmin sebenarnya selalu lolos di middleware, tetapi menambahkan
-- key-nya membuat form Manajemen User konsisten. Kasir tidak diberi akses.
UPDATE users
   SET permissions = (
           SELECT COALESCE(jsonb_agg(p ORDER BY p), '[]'::jsonb)
             FROM (
                   SELECT DISTINCT value AS p
                     FROM jsonb_array_elements_text(
                              permissions || '["cctv","cctv.write","cctv.delete"]'::jsonb
                          )
                  ) AS s
       ),
       updated_at = now()
 WHERE role IN ('admin', 'superadmin');
