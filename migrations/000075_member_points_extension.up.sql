-- 000075_member_points_extension.up.sql
-- Poin member: 1 poin per jam bermain (ceil), termasuk perpanjangan & paket.
-- Juga sinkronkan memberships.points dengan customers.loyalty_points.

CREATE OR REPLACE FUNCTION "__SP__StartSessionWithPayment"(p_console_id uuid, p_customer_id uuid, p_notes text, p_booked_duration_minutes integer, p_cash_received numeric, p_voucher_code character varying DEFAULT NULL::character varying, p_use_time_bank_minutes integer DEFAULT 0, p_redeem_point_units integer DEFAULT 0, p_pay_now boolean DEFAULT true) RETURNS TABLE(session_id uuid, session_status character varying, session_start_time timestamp with time zone, session_booked_minutes integer, session_end_scheduled timestamp with time zone, payment_id uuid, base_amount numeric, discount_amount numeric, auto_discount_amount numeric, total_payment numeric, cash_received numeric, change_amount numeric, voucher_id uuid, paid_at timestamp with time zone, paid_duration_minutes integer, time_bank_minutes_used integer, bonus_minutes_from_points integer, points_redeemed integer, points_earned integer, customer_time_balance_after integer, customer_points_after integer)
    LANGUAGE plpgsql
    AS $$
DECLARE
    v_session_id UUID;
    v_payment_id UUID;
    v_console_status VARCHAR;
    v_price_per_hour NUMERIC(10,2);
    v_end_scheduled TIMESTAMPTZ;
    v_amount NUMERIC(10,2):=0;
    v_voucher_discount NUMERIC(10,2):=0;
    v_auto_discount NUMERIC(10,2):=0;
    v_total_discount NUMERIC(10,2):=0;
    v_final_amount NUMERIC(10,2):=0;
    v_change NUMERIC(10,2):=0;
    v_voucher_id UUID:=NULL;
    v_is_member BOOLEAN:=FALSE;
    v_now TIMESTAMPTZ:=NOW();
    v_customer customers%ROWTYPE;
    v_threshold INT;
    v_redeem_minutes INT;
    v_points_needed INT:=0;
    v_bonus_from_points INT:=0;
    v_points_earned INT:=0;
    v_time_balance_after INT:=0;
    v_points_after INT:=0;
    v_total_minutes INT;
    v_is_unlimited BOOLEAN:=FALSE;
    v_unlimited_max INT:=1440;
BEGIN
    IF p_use_time_bank_minutes<0 THEN p_use_time_bank_minutes:=0; END IF;
    IF p_redeem_point_units<0 THEN p_redeem_point_units:=0; END IF;
    IF p_booked_duration_minutes<0 THEN p_booked_duration_minutes:=0; END IF;

    -- Deteksi voucher unlimited_play
    IF p_voucher_code IS NOT NULL AND TRIM(p_voucher_code)!='' THEN
        SELECT v.id, v.discount_value INTO v_voucher_id, v_voucher_discount
        FROM vouchers v
        WHERE v.code=UPPER(p_voucher_code)
          AND v.is_active=TRUE
          AND v.discount_type='unlimited_play'
          AND (v.expires_at IS NULL OR v.expires_at>v_now)
          AND (v.max_usage=0 OR v.usage_count<v.max_usage);
        IF FOUND THEN
            v_is_unlimited:=TRUE;
            SELECT COALESCE(value::INT,1440) INTO v_unlimited_max FROM app_settings WHERE key='unlimited_max_minutes';
        END IF;
    END IF;

    IF v_is_unlimited THEN
        p_booked_duration_minutes:=v_unlimited_max;
    END IF;

    IF p_booked_duration_minutes=0 AND p_use_time_bank_minutes=0 AND p_redeem_point_units=0 THEN
        RAISE EXCEPTION 'INVALID_DURATION: minimal 1 menit (bayar atau bonus)';
    END IF;

    SELECT c.status,c.price_per_hour INTO v_console_status,v_price_per_hour FROM consoles c WHERE c.id=p_console_id FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'CONSOLE_NOT_FOUND'; END IF;
    IF v_console_status!='available' THEN RAISE EXCEPTION 'CONSOLE_NOT_AVAILABLE: %',v_console_status; END IF;
    IF EXISTS(SELECT 1 FROM sessions s2 WHERE s2.console_id=p_console_id AND s2.status='active') THEN RAISE EXCEPTION 'SESSION_ALREADY_ACTIVE'; END IF;

    IF p_customer_id IS NOT NULL THEN
        SELECT * INTO v_customer FROM customers WHERE id=p_customer_id FOR UPDATE;
        IF FOUND THEN v_is_member:=COALESCE(v_customer.is_member,FALSE); END IF;
    END IF;

    -- Voucher main sepuasnya HANYA untuk member
    IF v_is_unlimited AND NOT v_is_member THEN
        RAISE EXCEPTION 'NOT_A_MEMBER: voucher main sepuasnya hanya untuk member';
    END IF;

    IF p_use_time_bank_minutes>0 THEN
        IF NOT v_is_member THEN RAISE EXCEPTION 'NOT_A_MEMBER: bank waktu hanya untuk member'; END IF;
        IF p_use_time_bank_minutes>v_customer.time_balance_minutes THEN
            RAISE EXCEPTION 'INSUFFICIENT_TIME_BANK: saldo bank waktu hanya % menit',v_customer.time_balance_minutes;
        END IF;
    END IF;

    IF p_redeem_point_units>0 THEN
        IF NOT v_is_member THEN RAISE EXCEPTION 'NOT_A_MEMBER: tukar poin hanya untuk member'; END IF;
        SELECT COALESCE(value::INT,15) INTO v_threshold FROM app_settings WHERE key='loyalty_point_threshold';
        SELECT COALESCE(value::INT,60) INTO v_redeem_minutes FROM app_settings WHERE key='loyalty_point_redeem_minutes';
        v_points_needed:=p_redeem_point_units*v_threshold;
        IF v_points_needed>v_customer.loyalty_points THEN
            RAISE EXCEPTION 'INSUFFICIENT_POINTS: butuh % poin, saldo hanya % poin',v_points_needed,v_customer.loyalty_points;
        END IF;
        v_bonus_from_points:=p_redeem_point_units*v_redeem_minutes;
    END IF;

    -- Harga: unlimited = flat dari voucher, normal = CalculatePrice
    IF v_is_unlimited THEN
        v_amount:=v_voucher_discount;
        v_voucher_discount:=0;
    ELSIF p_booked_duration_minutes>0 THEN
        SELECT pc.base_amount INTO v_amount FROM "__SP__CalculatePrice"(p_console_id,p_booked_duration_minutes) pc;
    END IF;

    v_total_minutes:=p_booked_duration_minutes+p_use_time_bank_minutes+v_bonus_from_points;
    IF v_total_minutes<1 THEN v_total_minutes:=1; END IF;
    v_end_scheduled:=v_now+(v_total_minutes*INTERVAL'1 minute');

    IF NOT v_is_unlimited AND v_amount>0 THEN
        v_auto_discount:="__SP__EvaluateDiscountRules"(v_amount,v_now,v_is_member);
        IF p_voucher_code IS NOT NULL AND TRIM(p_voucher_code)!='' AND v_voucher_id IS NULL THEN
            BEGIN
                SELECT va.voucher_id,va.discount_amount INTO v_voucher_id,v_voucher_discount FROM "__SP__ApplyVoucher"(p_voucher_code,v_amount) va;
                UPDATE vouchers SET usage_count=usage_count+1,updated_at=v_now WHERE id=v_voucher_id;
            EXCEPTION WHEN OTHERS THEN
                v_voucher_discount:=0; v_voucher_id:=NULL;
            END;
        END IF;
        v_total_discount:=v_auto_discount+v_voucher_discount;
        IF v_total_discount>v_amount THEN
            v_total_discount:=v_amount;
            IF v_auto_discount>v_amount THEN v_auto_discount:=v_amount; v_voucher_discount:=0;
            ELSE v_voucher_discount:=v_amount-v_auto_discount;
            END IF;
        END IF;
        v_final_amount:=GREATEST(v_amount-v_total_discount,0);
    ELSIF v_is_unlimited THEN
        v_final_amount:=v_amount;
        IF v_voucher_id IS NOT NULL THEN
            UPDATE vouchers SET usage_count=usage_count+1,updated_at=v_now WHERE id=v_voucher_id;
        END IF;
    END IF;

    IF v_final_amount<=0 THEN
        p_pay_now:=TRUE; -- tagihan nol tetap dianggap lunas
    END IF;
    IF p_pay_now THEN
        IF v_final_amount>0 AND p_cash_received<v_final_amount THEN
            RAISE EXCEPTION 'INSUFFICIENT_CASH: butuh Rp %.0f',v_final_amount;
        END IF;
        v_change:=GREATEST(p_cash_received-v_final_amount,0);
    ELSE
        p_cash_received:=0;
        v_change:=0;
    END IF;

    v_session_id:=uuid_generate_v4();
    INSERT INTO sessions(id,console_id,customer_id,start_time,booked_duration_minutes,end_scheduled_at,total_price,status,notes,paid_duration_minutes,time_bank_minutes_used,bonus_minutes_from_points,points_redeemed,points_earned,created_at,updated_at)
    VALUES(v_session_id,p_console_id,p_customer_id,v_now,v_total_minutes,v_end_scheduled,v_amount,'active',p_notes,p_booked_duration_minutes,p_use_time_bank_minutes,v_bonus_from_points,v_points_needed,0,v_now,v_now);
    UPDATE consoles SET status='in_use',updated_at=v_now WHERE consoles.id=p_console_id;
    INSERT INTO tv_activity_logs(id,console_id,event,session_id,is_authorized,created_at) VALUES(uuid_generate_v4(),p_console_id,'on',v_session_id,TRUE,v_now);

    v_payment_id:=uuid_generate_v4();
    INSERT INTO payments(id,session_id,amount,discount_amount,auto_discount_amount,total_payment,payment_method,payment_status,cash_received,change_amount,voucher_id,notes,paid_at,created_at,updated_at)
    VALUES(v_payment_id,v_session_id,v_amount,
           CASE WHEN v_is_unlimited THEN 0 ELSE v_voucher_discount END,
           v_auto_discount,v_final_amount,'cash',
           CASE WHEN p_pay_now THEN 'paid' ELSE 'pending' END,
           CASE WHEN p_pay_now THEN p_cash_received ELSE 0 END,
           CASE WHEN p_pay_now THEN v_change ELSE 0 END,
           v_voucher_id,p_notes,
           CASE WHEN p_pay_now THEN v_now ELSE NULL END,
           v_now,v_now);

    v_time_balance_after:=COALESCE(v_customer.time_balance_minutes,0);
    v_points_after:=COALESCE(v_customer.loyalty_points,0);

    IF v_is_member THEN
        IF p_use_time_bank_minutes>0 THEN
            v_time_balance_after:=v_time_balance_after-p_use_time_bank_minutes;
            INSERT INTO customer_time_bank_logs(customer_id,session_id,change_type,minutes,balance_after,created_at)
            VALUES(p_customer_id,v_session_id,'use',p_use_time_bank_minutes,v_time_balance_after,v_now);
        END IF;
        IF v_points_needed>0 THEN
            v_points_after:=v_points_after-v_points_needed;
            INSERT INTO customer_point_logs(customer_id,session_id,change_type,points,balance_after,created_at)
            VALUES(p_customer_id,v_session_id,'redeem',v_points_needed,v_points_after,v_now);
        END IF;
        v_points_earned:=CEIL(v_total_minutes/60.0)::INT;
        IF v_points_earned>0 THEN
            v_points_after:=v_points_after+v_points_earned;
            INSERT INTO customer_point_logs(customer_id,session_id,change_type,points,balance_after,created_at)
            VALUES(p_customer_id,v_session_id,'earn',v_points_earned,v_points_after,v_now);
        END IF;
        UPDATE customers SET time_balance_minutes=v_time_balance_after,loyalty_points=v_points_after,updated_at=v_now WHERE id=p_customer_id;
        UPDATE memberships SET points=v_points_after, updated_at=v_now WHERE customer_id=p_customer_id;
        UPDATE sessions SET points_earned=v_points_earned WHERE id=v_session_id;
    END IF;

    RETURN QUERY SELECT v_session_id,'active'::VARCHAR,v_now,v_total_minutes,v_end_scheduled,
        v_payment_id,v_amount,CASE WHEN v_is_unlimited THEN 0 ELSE v_voucher_discount END,
        v_auto_discount,v_final_amount,
        CASE WHEN p_pay_now THEN p_cash_received ELSE 0 END,
        CASE WHEN p_pay_now THEN v_change ELSE 0 END,
        v_voucher_id,
        CASE WHEN p_pay_now THEN v_now ELSE NULL END,
        p_booked_duration_minutes,p_use_time_bank_minutes,v_bonus_from_points,
        v_points_needed,v_points_earned,v_time_balance_after,v_points_after;
END;
$$;

CREATE OR REPLACE FUNCTION "__SP__ExtendSession"(p_session_id uuid, p_additional_minutes integer, p_cash_received numeric, p_pay_now boolean DEFAULT true, p_voucher_code character varying DEFAULT NULL::character varying, p_notes text DEFAULT NULL::text) RETURNS TABLE(session_id uuid, session_booked_minutes integer, session_end_scheduled timestamp with time zone, payment_id uuid, payment_amount numeric, payment_discount numeric, payment_total numeric, payment_cash_received numeric, payment_change numeric, payment_voucher_id uuid, payment_status character varying, payment_paid_at timestamp with time zone)
    LANGUAGE plpgsql
    AS $$
DECLARE
    v_session sessions%ROWTYPE;
    v_payment_id UUID;
    v_amount NUMERIC(10,2):=0;
    v_voucher_discount NUMERIC(10,2):=0;
    v_voucher_id UUID:=NULL;
    v_final_amount NUMERIC(10,2):=0;
    v_change NUMERIC(10,2):=0;
    v_new_booked INT;
    v_new_paid INT;
    v_old_paid INT;
    v_new_end TIMESTAMPTZ;
    v_now TIMESTAMPTZ:=NOW();
    v_status VARCHAR;
    v_paid_at TIMESTAMPTZ;
    v_customer customers%ROWTYPE;
    v_points_total INT:=0;
    v_points_award INT:=0;
    v_points_after INT:=0;
BEGIN
    SELECT * INTO v_session FROM sessions WHERE sessions.id=p_session_id FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'SESSION_NOT_FOUND'; END IF;
    IF v_session.status!='active' THEN RAISE EXCEPTION 'SESSION_NOT_ACTIVE'; END IF;
    IF p_additional_minutes<=0 THEN RAISE EXCEPTION 'INVALID_DURATION: minimal 1 menit'; END IF;
    IF v_session.is_package
       OR EXISTS (SELECT 1 FROM rental_packages p WHERE p.name = v_session.notes)
    THEN
        RAISE EXCEPTION 'PACKAGE_NO_EXTEND';
    END IF;

    -- Kunci: hitung dari PAID duration, bukan BOOKED (yg sudah termasuk bank waktu & poin)
    v_old_paid:=COALESCE(v_session.paid_duration_minutes,0);
    v_new_paid:=v_old_paid+p_additional_minutes;
    v_new_booked:=v_session.booked_duration_minutes+p_additional_minutes;

    -- Harga = selisih CalculatePrice(paid_baru) - CalculatePrice(paid_lama)
    DECLARE
        v_old_paid_price NUMERIC(10,2):=0;
        v_new_paid_price NUMERIC(10,2);
    BEGIN
        SELECT pc.base_amount INTO v_new_paid_price FROM "__SP__CalculatePrice"(v_session.console_id, v_new_paid) pc;
        IF v_old_paid>0 THEN
            SELECT pc2.base_amount INTO v_old_paid_price FROM "__SP__CalculatePrice"(v_session.console_id, v_old_paid) pc2;
        END IF;
        v_amount:=GREATEST(v_new_paid_price-v_old_paid_price,0);
    END;

    IF p_voucher_code IS NOT NULL AND TRIM(p_voucher_code)!='' AND v_amount>0 THEN
        BEGIN
            SELECT va.voucher_id,va.discount_amount INTO v_voucher_id,v_voucher_discount FROM "__SP__ApplyVoucher"(p_voucher_code,v_amount) va;
        EXCEPTION WHEN OTHERS THEN
            v_voucher_discount:=0; v_voucher_id:=NULL;
        END;
        IF v_voucher_id IS NOT NULL THEN
            UPDATE vouchers SET usage_count=usage_count+1,updated_at=v_now WHERE id=v_voucher_id;
        END IF;
    END IF;

    IF v_voucher_discount>v_amount THEN v_voucher_discount:=v_amount; END IF;
    v_final_amount:=GREATEST(v_amount-v_voucher_discount,0);

    IF p_pay_now THEN
        IF p_cash_received<v_final_amount THEN RAISE EXCEPTION 'INSUFFICIENT_CASH: butuh Rp %.0f',v_final_amount; END IF;
        v_change:=p_cash_received-v_final_amount;
        v_status:='paid';
        v_paid_at:=v_now;
    ELSE
        v_change:=0;
        v_status:='pending';
        v_paid_at:=NULL;
    END IF;

    -- BUGFIX: sesi yang sudah overtime harus mendapat tambahan penuh dari NOW().
    -- Sebelumnya memakai end_scheduled_at lama, sehingga end baru bisa tetap
    -- di masa lalu dan waktu yang dibayar hangus.
    v_new_end:=GREATEST(COALESCE(v_session.end_scheduled_at,v_now),v_now)
               +(p_additional_minutes*INTERVAL'1 minute');

    -- BUGFIX: total_price ikut bertambah sebesar amount extension.
    UPDATE sessions
       SET booked_duration_minutes=v_new_booked,
           paid_duration_minutes=v_new_paid,
           end_scheduled_at=v_new_end,
           total_price=COALESCE(v_session.total_price,0)+v_amount,
           updated_at=v_now
     WHERE sessions.id=p_session_id;

    v_payment_id:=uuid_generate_v4();
    INSERT INTO payments(id,session_id,amount,discount_amount,auto_discount_amount,total_payment,payment_method,payment_status,cash_received,change_amount,voucher_id,notes,paid_at,created_at,updated_at)
    VALUES(v_payment_id,p_session_id,v_amount,v_voucher_discount,0,v_final_amount,'cash',v_status,
           CASE WHEN p_pay_now THEN p_cash_received ELSE 0 END, v_change,v_voucher_id,p_notes,v_paid_at,v_now,v_now);

    -- Poin member: 1 poin per jam bermain (dibulatkan ke atas), termasuk perpanjangan.
    IF v_session.customer_id IS NOT NULL THEN
        SELECT * INTO v_customer FROM customers WHERE id=v_session.customer_id FOR UPDATE;
        IF FOUND AND COALESCE(v_customer.is_member,FALSE) THEN
            v_points_total:=CEIL(v_new_booked/60.0)::INT;
            v_points_award:=GREATEST(v_points_total-COALESCE(v_session.points_earned,0),0);
            IF v_points_award>0 THEN
                v_points_after:=COALESCE(v_customer.loyalty_points,0)+v_points_award;
                INSERT INTO customer_point_logs(customer_id,session_id,change_type,points,balance_after,created_at)
                VALUES(v_session.customer_id,p_session_id,'earn',v_points_award,v_points_after,v_now);
                UPDATE customers SET loyalty_points=v_points_after,updated_at=v_now WHERE id=v_session.customer_id;
                UPDATE memberships SET points=v_points_after,updated_at=v_now WHERE customer_id=v_session.customer_id;
                UPDATE sessions SET points_earned=v_points_total WHERE id=p_session_id;
            END IF;
        END IF;
    END IF;

    RETURN QUERY SELECT p_session_id,v_new_booked,v_new_end,
        v_payment_id,v_amount,v_voucher_discount,v_final_amount,
        CASE WHEN p_pay_now THEN p_cash_received ELSE 0 END, v_change,v_voucher_id,v_status,v_paid_at;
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
    v_customer customers%ROWTYPE;
    v_points INT:=0;
    v_points_after INT:=0;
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

    -- Poin member untuk paket: 1 poin per jam durasi paket (dibulatkan ke atas).
    IF p_customer_id IS NOT NULL THEN
        SELECT * INTO v_customer FROM customers WHERE id=p_customer_id FOR UPDATE;
        IF FOUND AND COALESCE(v_customer.is_member,FALSE) THEN
            v_points:=CEIL(v_duration/60.0)::INT;
            IF v_points>0 THEN
                v_points_after:=COALESCE(v_customer.loyalty_points,0)+v_points;
                INSERT INTO customer_point_logs(customer_id,session_id,change_type,points,balance_after,created_at)
                VALUES(p_customer_id,v_session_id,'earn',v_points,v_points_after,v_now);
                UPDATE customers SET loyalty_points=v_points_after,updated_at=v_now WHERE id=p_customer_id;
                UPDATE memberships SET points=v_points_after,updated_at=v_now WHERE customer_id=p_customer_id;
                UPDATE sessions SET points_earned=v_points WHERE id=v_session_id;
            END IF;
        END IF;
    END IF;

    RETURN QUERY SELECT v_session_id, 'active'::VARCHAR, v_now, v_duration, v_end_scheduled,
        v_payment_id, v_pkg.price, p_cash_received, v_change, v_now, v_pkg.name;
END;
$$;
