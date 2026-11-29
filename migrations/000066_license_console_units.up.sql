-- 000066_license_console_units.up.sql
-- Unit lisensi dihitung dari jumlah konsol yang terdaftar, bukan hanya
-- konsol yang sudah dipasangi TV. Ini membuat batas paket "4 konsol",
-- "12 konsol", dst. benar-benar membatasi penambahan unit.
CREATE OR REPLACE FUNCTION "__SP__CountLicensedUnits"()
RETURNS TABLE(units integer)
LANGUAGE sql AS $$
    SELECT COUNT(*)::INT AS units
      FROM consoles;
$$;
