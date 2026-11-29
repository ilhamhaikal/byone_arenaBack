-- 000066_license_console_units.down.sql
CREATE OR REPLACE FUNCTION "__SP__CountLicensedUnits"()
RETURNS TABLE(units integer)
LANGUAGE sql AS $$
    SELECT COUNT(*)::INT AS units
      FROM consoles
     WHERE device_id IS NOT NULL;
$$;
