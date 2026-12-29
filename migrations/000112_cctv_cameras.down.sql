-- 000112_cctv_cameras.down.sql
DROP TABLE IF EXISTS cctv_cameras;

-- Cabut izin menu CCTV dari user yang mendapatkannya lewat migration ini.
-- Izin aksi (cctv.write / cctv.delete) juga dibuang.
UPDATE users
   SET permissions = (
           SELECT COALESCE(jsonb_agg(p ORDER BY p), '[]'::jsonb)
             FROM (
                   SELECT DISTINCT value AS p
                     FROM jsonb_array_elements_text(permissions)
                    WHERE value NOT IN ('cctv', 'cctv.write', 'cctv.delete')
                  ) AS s
       ),
       updated_at = now()
 WHERE role IN ('admin', 'superadmin');
