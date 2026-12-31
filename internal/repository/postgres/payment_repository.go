package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"byone-arena/internal/domain/entity"
	"byone-arena/internal/domain/repository"
	"byone-arena/pkg/paymentmethod"
	"byone-arena/pkg/spname"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type paymentRepository struct {
	db *gorm.DB
}

// NewPaymentRepository membuat instance baru PaymentRepository berbasis GORM + Stored Procedure
func NewPaymentRepository(db *gorm.DB) repository.PaymentRepository {
	return &paymentRepository{db: db}
}

func (r *paymentRepository) FindAll(ctx context.Context) ([]*entity.Payment, error) {
	var payments []*entity.Payment
	result := r.db.WithContext(ctx).Preload("Session").Order("created_at DESC").Find(&payments)
	return payments, result.Error
}

func (r *paymentRepository) FindByID(ctx context.Context, id uuid.UUID) (*entity.Payment, error) {
	var payment entity.Payment
	result := r.db.WithContext(ctx).Preload("Session").First(&payment, "id = ?", id)
	if result.Error != nil {
		if result.Error == gorm.ErrRecordNotFound {
			return nil, nil
		}
		return nil, result.Error
	}
	return &payment, nil
}

func (r *paymentRepository) FindBySessionID(ctx context.Context, sessionID uuid.UUID) (*entity.Payment, error) {
	var payment entity.Payment
	result := r.db.WithContext(ctx).Where("session_id = ?", sessionID).First(&payment)
	if result.Error != nil {
		if result.Error == gorm.ErrRecordNotFound {
			return nil, nil
		}
		return nil, result.Error
	}
	return &payment, nil
}

func (r *paymentRepository) FindAllBySessionID(ctx context.Context, sessionID uuid.UUID) ([]*entity.Payment, error) {
	var payments []*entity.Payment
	// Preload voucher agar struk bisa menampilkan kode/nama voucher dan
	// nominal diskonnya.
	result := r.db.WithContext(ctx).Preload("Voucher").
		Where("session_id = ?", sessionID).Order("created_at ASC").Find(&payments)
	if result.Error != nil {
		return nil, result.Error
	}
	return payments, nil
}

// Create menggunakan byoneCreatePayment untuk validasi dan atomisitas
func (r *paymentRepository) Create(ctx context.Context, payment *entity.Payment) error {
	type spResult struct {
		PaymentID          uuid.UUID  `gorm:"column:payment_id"`
		Amount             float64    `gorm:"column:amount"`
		DiscountAmount     float64    `gorm:"column:discount_amount"`
		AutoDiscountAmount float64    `gorm:"column:auto_discount_amount"`
		TotalPayment       float64    `gorm:"column:total_payment"`
		CashReceived       float64    `gorm:"column:cash_received"`
		ChangeAmount       float64    `gorm:"column:change_amount"`
		VoucherID          *uuid.UUID `gorm:"column:voucher_id"`
	}

	var result spResult
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Raw(
			fmt.Sprintf("SELECT * FROM %s(?, ?, ?, ?)", spname.Ident("CreatePayment")),
			payment.SessionID,
			payment.CashReceived,
			payment.Notes,
			payment.VoucherCode, // field sementara, tidak di-persist langsung
		).Scan(&result).Error; err != nil {
			return parseStoredProcError(err)
		}
		if err := paymentmethod.Finalize(tx, result.PaymentID, string(payment.PaymentMethod)); err != nil {
			return err
		}
		if payment.CreatedBy != nil {
			now := time.Now()
			return tx.Model(&entity.Payment{}).
				Where("id = ?", result.PaymentID).
				Updates(map[string]any{
					"created_by":  *payment.CreatedBy,
					"received_by": *payment.CreatedBy,
					"received_at": now,
					"updated_at":  now,
				}).Error
		}
		return nil
	})
	if err != nil {
		return err
	}

	payment.ID = result.PaymentID
	payment.Amount = result.Amount
	payment.DiscountAmount = result.DiscountAmount
	payment.AutoDiscountAmount = result.AutoDiscountAmount
	payment.TotalPayment = result.TotalPayment
	payment.CashReceived = result.CashReceived
	payment.ChangeAmount = result.ChangeAmount
	payment.VoucherID = result.VoucherID
	payment.PaymentStatus = entity.PaymentStatusPaid
	return nil
}

func (r *paymentRepository) Update(ctx context.Context, payment *entity.Payment) error {
	return r.db.WithContext(ctx).Save(payment).Error
}

func (r *paymentRepository) UpdateStatus(ctx context.Context, id uuid.UUID, status entity.PaymentStatus) error {
	if status == entity.PaymentStatusRefunded {
		// Gunakan stored procedure untuk refund
		tx := r.db.WithContext(ctx).Exec(fmt.Sprintf("SELECT %s(?)", spname.Ident("RefundPayment")), id)
		return parseStoredProcError(tx.Error)
	}
	return r.db.WithContext(ctx).
		Model(&entity.Payment{}).
		Where("id = ?", id).
		Update("payment_status", status).Error
}

// GetDashboardSummary memanggil byoneDashboardSummary untuk ringkasan pendapatan
func (r *paymentRepository) GetDashboardSummary(ctx context.Context, date string) (*entity.DashboardSummary, error) {
	// Default: hari ini jika date kosong
	if date == "" {
		date = time.Now().Format("2006-01-02")
	}

	type spResult struct {
		TotalRevenue        float64 `gorm:"column:total_revenue"`
		TotalBaseAmount     float64 `gorm:"column:total_base_amount"`
		TotalTransactions   int64   `gorm:"column:total_transactions"`
		TotalDiscount       float64 `gorm:"column:total_discount"`
		TotalAutoDiscount   float64 `gorm:"column:total_auto_discount"`
		VoucherUsageCount   int64   `gorm:"column:voucher_usage_count"`
		TotalCashReceived   float64 `gorm:"column:total_cash_received"`
		TotalChange         float64 `gorm:"column:total_change"`
		DailyRentalRevenue  float64 `gorm:"column:daily_rental_revenue"`
		DailyRentalCount    int64   `gorm:"column:daily_rental_count"`
		MembershipRevenue   float64 `gorm:"column:membership_revenue"`
		MembershipCount     int64   `gorm:"column:membership_count"`
		FoodSalesRevenue    float64 `gorm:"column:food_sales_revenue"`
		FoodOrderCount      int64   `gorm:"column:food_order_count"`
		FoodSalesHPP        float64 `gorm:"column:food_sales_hpp"`
		FoodSalesNetRevenue float64 `gorm:"column:food_sales_net_revenue"`
		PendingFoodOrders   int     `gorm:"column:pending_food_orders"`
		ActiveSessions      int     `gorm:"column:active_sessions"`
		AvailableConsoles   int     `gorm:"column:available_consoles"`
		TotalConsoles       int     `gorm:"column:total_consoles"`
		VoucherDetailsRaw   []byte  `gorm:"column:voucher_details;type:jsonb"`
	}

	var result spResult
	tx := r.db.WithContext(ctx).Raw(
		fmt.Sprintf("SELECT * FROM %s(?::DATE)", spname.Ident("DashboardSummary")),
		date,
	).Scan(&result)

	if tx.Error != nil {
		return nil, parseStoredProcError(tx.Error)
	}

	// Parse voucher detail dari JSONB
	var voucherDetails []entity.VoucherUsageDetail
	if len(result.VoucherDetailsRaw) > 0 {
		if err := json.Unmarshal(result.VoucherDetailsRaw, &voucherDetails); err != nil {
			voucherDetails = []entity.VoucherUsageDetail{}
		}
	} else {
		voucherDetails = []entity.VoucherUsageDetail{}
	}

	summary := &entity.DashboardSummary{
		Date:                date,
		TotalRevenue:        result.TotalRevenue,
		TotalBaseAmount:     result.TotalBaseAmount,
		TotalTransactions:   result.TotalTransactions,
		TotalDiscount:       result.TotalDiscount,
		TotalAutoDiscount:   result.TotalAutoDiscount,
		VoucherUsageCount:   result.VoucherUsageCount,
		TotalCashReceived:   result.TotalCashReceived,
		TotalChange:         result.TotalChange,
		DailyRentalRevenue:  result.DailyRentalRevenue,
		DailyRentalCount:    result.DailyRentalCount,
		MembershipRevenue:   result.MembershipRevenue,
		MembershipCount:     result.MembershipCount,
		FoodSalesRevenue:    result.FoodSalesRevenue,
		FoodOrderCount:      result.FoodOrderCount,
		FoodSalesHPP:        result.FoodSalesHPP,
		FoodSalesNetRevenue: result.FoodSalesNetRevenue,
		PendingFoodOrders:   result.PendingFoodOrders,
		ActiveSessions:      result.ActiveSessions,
		AvailableConsoles:   result.AvailableConsoles,
		TotalConsoles:       result.TotalConsoles,
		VoucherDetails:      voucherDetails,
		GeneratedAt:         time.Now(),
	}

	return summary, nil
}

// GetReportSummary memanggil byoneReportSummary untuk laporan komprehensif
func (r *paymentRepository) GetReportSummary(ctx context.Context, startDate, endDate string) (*entity.ReportSummary, error) {
	if startDate == "" {
		startDate = time.Now().AddDate(0, 0, -7).Format("2006-01-02")
	}
	if endDate == "" {
		endDate = time.Now().Format("2006-01-02")
	}

	type spResult struct {
		Report json.RawMessage `gorm:"column:report;type:jsonb"`
	}

	var result spResult
	tx := r.db.WithContext(ctx).Raw(
		fmt.Sprintf(`SELECT * FROM %s(?::DATE, ?::DATE)`, spname.Ident("ReportSummary")),
		startDate, endDate,
	).Scan(&result)

	if tx.Error != nil {
		return nil, parseStoredProcError(tx.Error)
	}

	var summary entity.ReportSummary
	if err := json.Unmarshal(result.Report, &summary); err != nil {
		return nil, err
	}

	return &summary, nil
}

// GetPaymentMethodSummary memanggil SP ringkasan per metode pembayaran.
func (r *paymentRepository) GetPaymentMethodSummary(ctx context.Context, startDate, endDate string) ([]entity.ReportPaymentMethod, error) {
	if startDate == "" {
		startDate = time.Now().AddDate(0, 0, -7).Format("2006-01-02")
	}
	if endDate == "" {
		endDate = time.Now().Format("2006-01-02")
	}

	type row struct {
		Method string  `gorm:"column:payment_method"`
		Total  float64 `gorm:"column:total"`
		Trx    int     `gorm:"column:trx"`
	}
	var rows []row
	// SP ini opsional antar-versi (ditambahkan oleh migrasi 000021). Bila DB
	// client belum termigrasi, jangan tulis ERROR ke log — cukup kembalikan
	// error agar pemanggil melewatinya dengan halus. Gunakan sesi silent.
	silent := r.db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
	tx := silent.WithContext(ctx).Raw(
		fmt.Sprintf(`SELECT * FROM %s(?::DATE, ?::DATE)`, spname.Ident("PaymentMethodSummary")),
		startDate, endDate,
	).Scan(&rows)
	if tx.Error != nil {
		return nil, parseStoredProcError(tx.Error)
	}

	out := make([]entity.ReportPaymentMethod, 0, len(rows))
	for _, rw := range rows {
		out = append(out, entity.ReportPaymentMethod{
			Method: rw.Method,
			Total:  rw.Total,
			Trx:    rw.Trx,
		})
	}
	return out, nil
}

// FindRentalTransactionHistory mengembalikan SATU baris per sesi rental.
// Pembayaran awal, perpanjangan, dan baris poin digabung; status pembayaran
// pending/paid serta total tagihan sesi ikut dikirim agar Riwayat bisa
// menampilkan Pending/Berjalan/Selesai dengan benar.
// Tanggal filter memakai aktivitas pembayaran terakhir pada sesi tersebut.
func (r *paymentRepository) FindRentalTransactionHistory(ctx context.Context, date string) ([]*entity.RentalTransactionRow, error) {
	var rows []*entity.RentalTransactionRow
	query := `
WITH relevant AS (
    SELECT p.*,
           p.created_at::date AS trx_date
      FROM payments p
     WHERE p.session_id IS NOT NULL
       AND p.payment_status IN ('paid', 'pending')
       -- Abaikan sesi tanpa tagihan rental (mis. baru menambah stik pada
       -- sesi tanpa jam yang belum diakhiri).
       AND (p.payment_kind <> 'stick' OR p.payment_status = 'pending')
),
agg AS (
    SELECT
        p.session_id,
        MIN(p.id::text)::uuid AS payment_id,
        MAX(p.paid_at) FILTER (WHERE p.payment_status = 'paid') AS paid_at,
        MIN(p.created_at) AS created_at,
        MAX(p.created_at) AS last_created_at,
        SUM(p.amount) AS amount,
        SUM(p.discount_amount) AS discount_amount,
        SUM(p.auto_discount_amount) AS auto_discount_amount,
        SUM(p.total_payment) AS total_payment,
        COALESCE(SUM(p.total_payment) FILTER (WHERE p.payment_status = 'paid'), 0) AS paid_amount,
        COALESCE(SUM(p.total_payment) FILTER (WHERE p.payment_status = 'pending'), 0) AS pending_amount,
        COUNT(*)::INT AS payment_count,
        CASE WHEN COUNT(*) FILTER (WHERE p.payment_status = 'pending') > 0
             THEN 'pending' ELSE 'paid' END AS payment_status,
        CASE WHEN COUNT(DISTINCT p.payment_method) FILTER (WHERE p.payment_status = 'paid') > 1
             THEN 'mixed'
             WHEN COUNT(*) FILTER (WHERE p.payment_status = 'paid') = 0
             THEN MIN(p.payment_method)
             ELSE MIN(p.payment_method) FILTER (WHERE p.payment_status = 'paid')
        END AS payment_method,
        COALESCE(STRING_AGG(NULLIF(p.notes, ''), ' | '), '') AS notes
      FROM relevant p
     GROUP BY p.session_id
),
active_open AS (
    -- Sesi tanpa jam yang masih berjalan belum punya baris payment. Tetap
    -- tampilkan di Riwayat sebagai Berjalan/Belum bayar; tagihan baru dibuat
    -- saat sesi diakhiri dan dibayar.
    SELECT s.id AS session_id,
           s.id AS payment_id,
           NULL::timestamptz AS paid_at,
           s.start_time AS created_at,
           s.start_time AS last_created_at,
           0::numeric AS amount,
           0::numeric AS discount_amount,
           0::numeric AS auto_discount_amount,
           0::numeric AS total_payment,
           0::numeric AS paid_amount,
           0::numeric AS pending_amount,
           0::int AS payment_count,
           'pending'::text AS payment_status,
           'cash'::text AS payment_method,
           'Tagihan dihitung saat sesi selesai'::text AS notes
      FROM sessions s
     WHERE s.is_open_ended = TRUE AND s.status = 'active'
       AND NOT EXISTS (
           SELECT 1 FROM payments p
            WHERE p.session_id = s.id AND p.payment_status = 'pending'
       )
       AND NOT EXISTS (
           SELECT 1 FROM payments p
            WHERE p.session_id = s.id AND p.payment_status = 'paid'
              AND p.payment_kind <> 'stick'
       )
),
rows_src AS (
    SELECT * FROM agg
    UNION ALL
    SELECT * FROM active_open
)
SELECT a.payment_id,
       a.session_id,
       a.paid_at,
       a.created_at,
       a.total_payment AS session_total,
       a.amount,
       a.discount_amount,
       a.auto_discount_amount,
       a.total_payment,
       a.payment_method,
       'rental' AS payment_kind,
       a.payment_status,
       a.paid_amount,
       a.pending_amount,
       a.payment_count,
       a.notes,
       c.name AS console_name,
       c.console_type,
       COALESCE(cust.name, 'Umum') AS customer_name,
       s.status AS session_status,
       s.start_time,
       s.end_time,
       s.booked_duration_minutes,
       s.is_open_ended,
       1 AS payment_seq,
       ROW_NUMBER() OVER (ORDER BY a.last_created_at, a.session_id) AS transaction_no
  FROM rows_src a
  JOIN sessions s ON s.id = a.session_id
  JOIN consoles c ON c.id = s.console_id
  LEFT JOIN customers cust ON cust.id = s.customer_id`
	args := []any{}
	if date != "" {
		query += ` WHERE a.last_created_at::date = ?::date`
		args = append(args, date)
	}
	query += ` ORDER BY a.last_created_at DESC, a.session_id`
	if err := r.db.WithContext(ctx).Raw(query, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		row.IsExtension = false
	}
	return rows, nil
}
