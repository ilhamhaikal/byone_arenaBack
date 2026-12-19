-- 000077_active_session_sticks.up.sql
-- Tambah stik/controller pada sesi aktif. Harga flat per stik (sekali tambah),
-- dibayar langsung, dan tidak ditagih ulang saat sesi diperpanjang.

ALTER TABLE public.consoles ADD COLUMN IF NOT EXISTS included_sticks integer NOT NULL DEFAULT 2;
ALTER TABLE public.consoles ADD COLUMN IF NOT EXISTS extra_stick_price numeric(10,2) NOT NULL DEFAULT 0;

ALTER TABLE public.sessions ADD COLUMN IF NOT EXISTS extra_stick_count integer NOT NULL DEFAULT 0;
ALTER TABLE public.sessions ADD COLUMN IF NOT EXISTS extra_stick_amount numeric(10,2) NOT NULL DEFAULT 0;

ALTER TABLE public.payments ADD COLUMN IF NOT EXISTS payment_kind character varying(20) NOT NULL DEFAULT 'rental';

-- Payment stik tidak boleh menghalangi pembayaran sewa yang masih pending.
CREATE OR REPLACE FUNCTION "__SP__CreatePayment"(p_session_id uuid, p_cash_received numeric, p_notes text DEFAULT NULL::text, p_voucher_code character varying DEFAULT NULL::character varying) RETURNS TABLE(payment_id uuid, amount numeric, discount_amount numeric, auto_discount_amount numeric, total_payment numeric, cash_received numeric, change_amount numeric, voucher_id uuid, paid_at timestamp with time zone)
    LANGUAGE plpgsql
    AS $$ DECLARE v_session sessions%ROWTYPE; v_payment_id UUID; v_amount NUMERIC(10,2); v_voucher_discount NUMERIC(10,2):=0; v_auto_discount NUMERIC(10,2):=0; v_total_discount NUMERIC(10,2); v_final_amount NUMERIC(10,2); v_change NUMERIC(10,2); v_voucher_id UUID:=NULL; v_is_member BOOLEAN:=FALSE; v_now TIMESTAMPTZ:=NOW(); BEGIN SELECT * INTO v_session FROM sessions WHERE id=p_session_id FOR UPDATE; IF NOT FOUND THEN RAISE EXCEPTION 'SESSION_NOT_FOUND'; END IF; IF v_session.status!='completed' THEN RAISE EXCEPTION 'SESSION_NOT_COMPLETED'; END IF; IF EXISTS(SELECT 1 FROM payments WHERE session_id=p_session_id AND payment_status!='refunded' AND COALESCE(payment_kind,'rental')<>'stick') THEN RAISE EXCEPTION 'PAYMENT_EXISTS'; END IF; v_amount:=v_session.total_price; IF v_session.customer_id IS NOT NULL THEN SELECT COALESCE(is_member,FALSE) INTO v_is_member FROM customers WHERE id=v_session.customer_id; END IF; v_auto_discount:=COALESCE("__SP__EvaluateDiscountRules"(v_amount,v_session.start_time,v_is_member),0); IF p_voucher_code IS NOT NULL AND TRIM(p_voucher_code)!='' THEN BEGIN SELECT va.voucher_id,va.discount_amount INTO v_voucher_id,v_voucher_discount FROM "__SP__ApplyVoucher"(p_voucher_code,v_amount) va; UPDATE vouchers SET usage_count=usage_count+1,updated_at=v_now WHERE id=v_voucher_id; EXCEPTION WHEN OTHERS THEN v_voucher_discount:=0; END; END IF; v_total_discount:=v_auto_discount+v_voucher_discount; IF v_total_discount>v_amount THEN v_total_discount:=v_amount; IF v_auto_discount>v_amount THEN v_auto_discount:=v_amount; v_voucher_discount:=0; ELSE v_voucher_discount:=v_amount-v_auto_discount; END IF; END IF; v_final_amount:=GREATEST(v_amount-v_total_discount,0); IF p_cash_received<v_final_amount THEN RAISE EXCEPTION 'INSUFFICIENT_CASH: butuh Rp %.0f',v_final_amount; END IF; v_change:=p_cash_received-v_final_amount; v_payment_id:=uuid_generate_v4(); INSERT INTO payments(session_id,amount,discount_amount,auto_discount_amount,total_payment,payment_method,payment_status,cash_received,change_amount,voucher_id,notes,paid_at,created_at,updated_at) VALUES(p_session_id,v_amount,v_voucher_discount,v_auto_discount,v_final_amount,'cash','paid',p_cash_received,v_change,v_voucher_id,p_notes,v_now,v_now,v_now); RETURN QUERY SELECT v_payment_id,v_amount,v_voucher_discount,v_auto_discount,v_final_amount,p_cash_received,v_change,v_voucher_id,v_now; END; $$;

-- Payment perpanjangan ditandai agar tidak dianggap payment sewa.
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
    INSERT INTO payments(id,session_id,amount,discount_amount,auto_discount_amount,total_payment,payment_method,payment_status,cash_received,change_amount,voucher_id,notes,paid_at,created_at,updated_at,payment_kind)
    VALUES(v_payment_id,p_session_id,v_amount,v_voucher_discount,0,v_final_amount,'cash',v_status,
           CASE WHEN p_pay_now THEN p_cash_received ELSE 0 END, v_change,v_voucher_id,p_notes,v_paid_at,v_now,v_now,'extension');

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

CREATE OR REPLACE FUNCTION "__SP__AddSessionStick"(p_session_id uuid, p_quantity integer DEFAULT 1, p_cash_received numeric DEFAULT 0, p_notes text DEFAULT NULL::text) RETURNS TABLE(session_id uuid, console_id uuid, included_sticks integer, extra_stick_count integer, total_stick_count integer, extra_stick_price numeric, extra_stick_amount numeric, payment_id uuid, payment_amount numeric, payment_cash_received numeric, payment_change numeric, payment_paid_at timestamp with time zone, message character varying)
    LANGUAGE plpgsql
    AS $$
DECLARE
    v_session sessions%ROWTYPE;
    v_console consoles%ROWTYPE;
    v_qty INT;
    v_price NUMERIC(10,2);
    v_change NUMERIC(10,2);
    v_payment_id UUID;
    v_new_count INT;
    v_new_amount NUMERIC(10,2);
    v_now TIMESTAMPTZ:=NOW();
BEGIN
    v_qty:=COALESCE(p_quantity,1);
    IF v_qty<1 THEN RAISE EXCEPTION 'INVALID_QUANTITY'; END IF;
    IF v_qty>10 THEN RAISE EXCEPTION 'QUANTITY_TOO_LARGE'; END IF;

    SELECT * INTO v_session FROM sessions WHERE sessions.id=p_session_id FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'SESSION_NOT_FOUND'; END IF;
    IF v_session.status!='active' THEN RAISE EXCEPTION 'SESSION_NOT_ACTIVE'; END IF;

    SELECT * INTO v_console FROM consoles WHERE consoles.id=v_session.console_id;
    IF NOT FOUND THEN RAISE EXCEPTION 'CONSOLE_NOT_FOUND'; END IF;

    v_price:=COALESCE(v_console.extra_stick_price,0)*v_qty;
    IF v_price<=0 THEN RAISE EXCEPTION 'STICK_PRICE_NOT_SET'; END IF;
    IF p_cash_received IS NULL OR p_cash_received<v_price THEN
        RAISE EXCEPTION 'INSUFFICIENT_CASH: butuh Rp %.0f',v_price;
    END IF;

    v_change:=p_cash_received-v_price;
    v_payment_id:=uuid_generate_v4();
    INSERT INTO payments(id,session_id,amount,discount_amount,auto_discount_amount,total_payment,payment_method,payment_status,cash_received,change_amount,notes,paid_at,created_at,updated_at,payment_kind)
    VALUES(v_payment_id,p_session_id,v_price,0,0,v_price,'cash','paid',p_cash_received,v_change,
           COALESCE(NULLIF(TRIM(p_notes),''),'Tambah stik'),v_now,v_now,v_now,'stick');

    UPDATE sessions s
       SET extra_stick_count=COALESCE(s.extra_stick_count,0)+v_qty,
           extra_stick_amount=COALESCE(s.extra_stick_amount,0)+v_price,
           updated_at=v_now
     WHERE s.id=p_session_id;

    SELECT s.extra_stick_count,s.extra_stick_amount
      INTO v_new_count,v_new_amount
      FROM sessions s WHERE s.id=p_session_id;

    RETURN QUERY SELECT p_session_id,v_session.console_id,COALESCE(v_console.included_sticks,2),
        v_new_count,COALESCE(v_console.included_sticks,2)+v_new_count,
        COALESCE(v_console.extra_stick_price,0),v_new_amount,
        v_payment_id,v_price,p_cash_received,v_change,v_now,
        ('Stik ditambahkan: +'||v_qty::TEXT||' (total '||(COALESCE(v_console.included_sticks,2)+v_new_count)::TEXT||' stik)')::VARCHAR;
END;
$$;
