-- 000074_package_active_days.up.sql
-- Hari aktif per paket rental (DOW PostgreSQL: 0=Minggu .. 6=Sabtu).
-- Default 0,6 = Sabtu/Minggu agar perilaku paket lama tidak berubah.

ALTER TABLE public.rental_packages
    ADD COLUMN IF NOT EXISTS days_of_week varchar(20) NOT NULL DEFAULT '0,6';

-- Return type berubah (tambah days_of_week), jadi fungsi lama di-drop dulu.
DROP FUNCTION IF EXISTS "__SP__ListRentalPackages"(boolean);
CREATE OR REPLACE FUNCTION "__SP__ListRentalPackages"(p_include_inactive boolean DEFAULT false) RETURNS TABLE(id uuid, name character varying, start_time time without time zone, end_time time without time zone, days_of_week character varying, price numeric, duration_minutes integer, description text, is_active boolean, created_at timestamp with time zone, updated_at timestamp with time zone, items jsonb)
    LANGUAGE plpgsql
    AS $$
BEGIN
    RETURN QUERY
    SELECT rp.id, rp.name, rp.start_time, rp.end_time, rp.days_of_week, rp.price,
           "__SP__PackageDurationMinutes"(rp.start_time, rp.end_time) AS duration_minutes,
           rp.description, rp.is_active, rp.created_at, rp.updated_at,
           COALESCE((
               SELECT jsonb_agg(jsonb_build_object(
                          'menuItemId', rpi.menu_item_id,
                          'menuItemName', mi.name,
                          'quantity', rpi.quantity)
                      ORDER BY mi.name)
               FROM rental_package_items rpi
               JOIN menu_items mi ON mi.id = rpi.menu_item_id
               WHERE rpi.package_id = rp.id
           ), '[]'::JSONB) AS items
    FROM rental_packages rp
    WHERE p_include_inactive OR rp.is_active = TRUE
    ORDER BY rp.name ASC;
END;
$$;

-- Signature berubah (tambah p_days_of_week), jadi fungsi lama di-drop dulu.
DROP FUNCTION IF EXISTS "__SP__SaveRentalPackage"(uuid, varchar, time, time, numeric, text, boolean, jsonb);
CREATE OR REPLACE FUNCTION "__SP__SaveRentalPackage"(p_id uuid, p_name character varying, p_start time without time zone, p_end time without time zone, p_price numeric, p_description text, p_is_active boolean, p_items jsonb, p_days_of_week character varying DEFAULT '0,6'::character varying) RETURNS uuid
    LANGUAGE plpgsql
    AS $$
DECLARE v_id UUID;
BEGIN
    IF p_id IS NULL OR NOT EXISTS (SELECT 1 FROM rental_packages WHERE id = p_id) THEN
        v_id := uuid_generate_v4();
        INSERT INTO rental_packages(id, name, start_time, end_time, price, description, is_active, days_of_week, created_at, updated_at)
        VALUES (v_id, p_name, p_start, p_end, p_price, p_description, COALESCE(p_is_active, TRUE), COALESCE(NULLIF(TRIM(p_days_of_week), ''), '0,6'), NOW(), NOW());
    ELSE
        v_id := p_id;
        UPDATE rental_packages
        SET name = p_name, start_time = p_start, end_time = p_end, price = p_price,
            description = p_description, is_active = COALESCE(p_is_active, TRUE),
            days_of_week = COALESCE(NULLIF(TRIM(p_days_of_week), ''), '0,6'),
            updated_at = NOW()
        WHERE id = v_id;
    END IF;

    DELETE FROM rental_package_items WHERE package_id = v_id;
    INSERT INTO rental_package_items(id, package_id, menu_item_id, quantity)
    SELECT uuid_generate_v4(), v_id, (it->>'menuItemId')::UUID, (it->>'quantity')::INT
    FROM jsonb_array_elements(COALESCE(p_items, '[]'::JSONB)) it
    WHERE it->>'menuItemId' IS NOT NULL AND (it->>'quantity')::INT > 0;

    RETURN v_id;
END;
$$;

CREATE OR REPLACE FUNCTION "__SP__StartSessionWithPackage"(p_console_id uuid, p_customer_id uuid, p_package_id uuid, p_cash_received numeric, p_notes text) RETURNS TABLE(session_id uuid, session_status character varying, session_start_time timestamp with time zone, session_booked_minutes integer, session_end_scheduled timestamp with time zone, payment_id uuid, total_payment numeric, cash_received numeric, change_amount numeric, paid_at timestamp with time zone, package_name character varying)
    LANGUAGE plpgsql
    AS $$
DECLARE
    v_session_id UUID;
    v_payment_id UUID;
    v_order_id UUID;
    v_order_number VARCHAR(20);
    v_console_status VARCHAR;
    v_pkg rental_packages%ROWTYPE;
    v_duration INT;
    v_now TIMESTAMPTZ := NOW();
    v_end_scheduled TIMESTAMPTZ;
    v_change NUMERIC(10,2);
    v_item RECORD;
    v_req RECORD;
    v_usable NUMERIC(10,3);
    v_need NUMERIC(10,3);
    v_ing_name VARCHAR;
    v_batch RECORD;
    v_hpp NUMERIC(10,2);
BEGIN
    SELECT * INTO v_pkg FROM rental_packages WHERE id = p_package_id FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'PACKAGE_NOT_FOUND'; END IF;
    IF NOT v_pkg.is_active THEN RAISE EXCEPTION 'PACKAGE_INACTIVE'; END IF;

    -- Hari aktif paket (DOW PostgreSQL: 0=Minggu .. 6=Sabtu).
    -- Kosong/NULL = semua hari (kompatibilitas data lama).
    IF v_pkg.days_of_week IS NOT NULL AND TRIM(v_pkg.days_of_week) <> '' THEN
        IF NOT (EXTRACT(DOW FROM v_now AT TIME ZONE 'Asia/Jakarta')::INT
                = ANY(string_to_array(REPLACE(v_pkg.days_of_week, ' ', ''), ',')::INT[])) THEN
            RAISE EXCEPTION 'PACKAGE_DAY_NOT_ALLOWED: Paket ini hanya bisa dimulai pada hari yang dipilih.';
        END IF;
    END IF;

    SELECT c.status INTO v_console_status FROM consoles c WHERE c.id = p_console_id FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'CONSOLE_NOT_FOUND'; END IF;
    IF v_console_status != 'available' THEN RAISE EXCEPTION 'CONSOLE_NOT_AVAILABLE: %', v_console_status; END IF;
    IF EXISTS (SELECT 1 FROM sessions s2 WHERE s2.console_id = p_console_id AND s2.status = 'active') THEN
        RAISE EXCEPTION 'SESSION_ALREADY_ACTIVE';
    END IF;

    IF p_cash_received < v_pkg.price THEN
        RAISE EXCEPTION 'INSUFFICIENT_CASH: butuh Rp %.0f', v_pkg.price;
    END IF;

    v_duration := "__SP__PackageDurationMinutes"(v_pkg.start_time, v_pkg.end_time);
    v_end_scheduled := v_now + (v_duration * INTERVAL '1 minute');
    v_change := GREATEST(p_cash_received - v_pkg.price, 0);

    -- Konsumsi stok item bundling (resep bahan, FIFO) SEBELUM membuat sesi.
    FOR v_item IN
        SELECT rpi.menu_item_id, rpi.quantity
        FROM rental_package_items rpi
        WHERE rpi.package_id = p_package_id
    LOOP
        IF NOT EXISTS (SELECT 1 FROM menu_item_ingredients mii WHERE mii.menu_item_id = v_item.menu_item_id) THEN
            RAISE EXCEPTION 'MENU_NO_RECIPE: item paket %', v_item.menu_item_id;
        END IF;

        FOR v_req IN
            WITH RECURSIVE req(ingredient_id, qty, depth) AS (
                SELECT mii.ingredient_id, v_item.quantity::NUMERIC * mii.quantity, 1
                FROM menu_item_ingredients mii
                WHERE mii.menu_item_id = v_item.menu_item_id
                UNION ALL
                SELECT ir.component_ingredient_id, r.qty * ir.quantity, r.depth + 1
                FROM req r
                JOIN ingredient_recipes ir ON ir.ingredient_id = r.ingredient_id
                WHERE r.depth < 20
            )
            SELECT ingredient_id, SUM(qty) AS total_qty
            FROM req GROUP BY ingredient_id
        LOOP
            SELECT COALESCE(SUM(remaining),0) INTO v_usable
            FROM ingredient_stock_batches
            WHERE ingredient_id = v_req.ingredient_id AND remaining > 0 AND expires_at >= CURRENT_DATE;

            IF v_usable < v_req.total_qty THEN
                SELECT name INTO v_ing_name FROM ingredients WHERE id = v_req.ingredient_id;
                RAISE EXCEPTION 'INSUFFICIENT_STOCK: bahan %', COALESCE(v_ing_name, v_req.ingredient_id::TEXT);
            END IF;

            v_need := v_req.total_qty;
            FOR v_batch IN
                SELECT id, remaining FROM ingredient_stock_batches
                WHERE ingredient_id = v_req.ingredient_id AND remaining > 0 AND expires_at >= CURRENT_DATE
                ORDER BY expires_at ASC, added_at ASC
                FOR UPDATE
            LOOP
                IF v_need <= 0 THEN EXIT; END IF;
                IF v_batch.remaining >= v_need THEN
                    UPDATE ingredient_stock_batches SET remaining = remaining - v_need WHERE id = v_batch.id;
                    v_need := 0;
                ELSE
                    v_need := v_need - v_batch.remaining;
                    UPDATE ingredient_stock_batches SET remaining = 0 WHERE id = v_batch.id;
                END IF;
            END LOOP;
        END LOOP;
    END LOOP;

    v_session_id := uuid_generate_v4();
    INSERT INTO sessions(id, console_id, customer_id, start_time, booked_duration_minutes,
                         end_scheduled_at, total_price, status, notes,
                         paid_duration_minutes, created_at, updated_at)
    VALUES (v_session_id, p_console_id, p_customer_id, v_now, v_duration,
            v_end_scheduled, v_pkg.price, 'active', COALESCE(p_notes, v_pkg.name),
            v_duration, v_now, v_now);
    UPDATE consoles SET status = 'in_use', updated_at = v_now WHERE consoles.id = p_console_id;
    INSERT INTO tv_activity_logs(id, console_id, event, session_id, is_authorized, created_at)
    VALUES (uuid_generate_v4(), p_console_id, 'on', v_session_id, TRUE, v_now);

    v_payment_id := uuid_generate_v4();
    INSERT INTO payments(id, session_id, amount, discount_amount, auto_discount_amount,
                         total_payment, payment_method, payment_status, cash_received,
                         change_amount, notes, paid_at, created_at, updated_at)
    VALUES (v_payment_id, v_session_id, v_pkg.price, 0, 0, v_pkg.price, 'cash', 'paid',
            p_cash_received, v_change, p_notes, v_now, v_now, v_now);

    -- Catat bundling sebagai HPP (tanpa pendapatan): food_order served, total 0,
    -- unit_hpp diisi harga pokok menu agar masuk food_sales_hpp di laporan.
    IF EXISTS (SELECT 1 FROM rental_package_items rpi WHERE rpi.package_id = p_package_id) THEN
        v_order_id := uuid_generate_v4();
        v_order_number := generate_food_order_number();
        INSERT INTO food_orders(id, order_number, session_id, customer_id, status,
                                total_amount, discount_amount, notes, created_at, updated_at)
        VALUES (v_order_id, v_order_number, v_session_id, p_customer_id, 'served',
                0, 0, 'Bundling paket ' || v_pkg.name || ' (gratis)', v_now, v_now);

        FOR v_item IN
            SELECT rpi.menu_item_id, rpi.quantity
            FROM rental_package_items rpi
            WHERE rpi.package_id = p_package_id
        LOOP
            SELECT COALESCE(hpp, 0) INTO v_hpp FROM menu_items WHERE id = v_item.menu_item_id;
            INSERT INTO food_order_items(id, order_id, menu_item_id, quantity,
                                         unit_price, unit_hpp, subtotal, notes, created_at)
            VALUES (uuid_generate_v4(), v_order_id, v_item.menu_item_id, v_item.quantity,
                    0, v_hpp, 0, 'Bundling paket ' || v_pkg.name, v_now);
        END LOOP;
    END IF;

    RETURN QUERY SELECT v_session_id, 'active'::VARCHAR, v_now, v_duration, v_end_scheduled,
        v_payment_id, v_pkg.price, p_cash_received, v_change, v_now, v_pkg.name;
END;
$$;
