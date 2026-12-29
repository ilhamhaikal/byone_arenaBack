package correction

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"byone-arena/internal/domain/entity"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrNotFound dikembalikan bila sesi tidak ada.
var ErrNotFound = errors.New("sesi tidak ditemukan")

// UserError adalah kesalahan validasi yang aman ditampilkan ke pengguna.
type UserError struct {
	Message string
}

func (e *UserError) Error() string { return e.Message }

func userError(format string, args ...any) error {
	return &UserError{Message: fmt.Sprintf(format, args...)}
}

// ListFilter adalah filter daftar transaksi yang bisa dikoreksi.
type ListFilter struct {
	StartDate string
	EndDate   string
	Status    string
	Query     string
}

// ListItem ringkasan satu sesi/transaksi.
type ListItem struct {
	ID                    uuid.UUID  `json:"id"`
	ConsoleID             uuid.UUID  `json:"consoleId"`
	ConsoleName           string     `json:"consoleName"`
	CustomerName          string     `json:"customerName"`
	Status                string     `json:"status"`
	StartTime             time.Time  `json:"startTime"`
	EndTime               *time.Time `json:"endTime,omitempty"`
	EndScheduledAt        *time.Time `json:"endScheduledAt,omitempty"`
	BookedDurationMinutes int        `json:"bookedDurationMinutes"`
	DurationMinutes       int        `json:"durationMinutes"`
	RentalAmount          float64    `json:"rentalAmount"`
	ExtraStickCount       int        `json:"extraStickCount"`
	ExtraStickAmount      float64    `json:"extraStickAmount"`
	PaidTotal             float64    `json:"paidTotal"`
	PaymentCount          int        `json:"paymentCount"`
	CanCorrect            bool       `json:"canCorrect"`
	CannotReason          string     `json:"cannotReason,omitempty"`
}

// PaymentItem ringkasan pembayaran sesi untuk dialog koreksi.
type PaymentItem struct {
	ID            uuid.UUID  `json:"id"`
	Amount        float64    `json:"amount"`
	TotalPayment  float64    `json:"totalPayment"`
	CashReceived  float64    `json:"cashReceived"`
	ChangeAmount  float64    `json:"changeAmount"`
	PaymentMethod string     `json:"paymentMethod"`
	PaymentStatus string     `json:"paymentStatus"`
	PaymentKind   string     `json:"paymentKind"`
	Notes         string     `json:"notes,omitempty"`
	PaidAt        *time.Time `json:"paidAt,omitempty"`
	CreatedAt     time.Time  `json:"createdAt"`
}

// Detail adalah data lengkap satu transaksi untuk form koreksi.
type Detail struct {
	ListItem
	PricePerHour   float64       `json:"pricePerHour"`
	ElapsedMinutes int           `json:"elapsedMinutes"`
	StickPrice     float64       `json:"stickPrice"`
	StickEnabled   bool          `json:"stickEnabled"`
	PaidRental     float64       `json:"paidRental"`
	PaidStick      float64       `json:"paidStick"`
	Payments       []PaymentItem `json:"payments"`
}

// ApplyRequest adalah nilai koreksi yang dikirim admin.
type ApplyRequest struct {
	DurationMinutes int     `json:"durationMinutes" validate:"required,min=1,max=10080"`
	RentalAmount    float64 `json:"rentalAmount" validate:"required,gt=0"`
	ExtraStickCount int     `json:"extraStickCount" validate:"min=0,max=10"`
	Reason          string  `json:"reason" validate:"required,min=5,max=500"`
}

// ApplyResult membawa nilai lama/baru untuk audit dan respons.
type ApplyResult struct {
	SessionID          uuid.UUID `json:"sessionId"`
	ConsoleID          uuid.UUID `json:"consoleId"`
	Status             string    `json:"status"`
	Detail             *Detail   `json:"detail"`
	OldDurationMinutes int       `json:"oldDurationMinutes"`
	NewDurationMinutes int       `json:"newDurationMinutes"`
	OldRentalAmount    float64   `json:"oldRentalAmount"`
	NewRentalAmount    float64   `json:"newRentalAmount"`
	OldStickCount      int       `json:"oldStickCount"`
	NewStickCount      int       `json:"newStickCount"`
	OldStickAmount     float64   `json:"oldStickAmount"`
	NewStickAmount     float64   `json:"newStickAmount"`
	OldPaidTotal       float64   `json:"oldPaidTotal"`
	NewPaidTotal       float64   `json:"newPaidTotal"`
	Reason             string    `json:"reason"`
}

type Service struct {
	db *gorm.DB
}

func NewService(db *gorm.DB) *Service { return &Service{db: db} }

type listRow struct {
	ID                     uuid.UUID  `gorm:"column:id"`
	ConsoleID              uuid.UUID  `gorm:"column:console_id"`
	ConsoleName            string     `gorm:"column:console_name"`
	CustomerName           string     `gorm:"column:customer_name"`
	Status                 string     `gorm:"column:status"`
	StartTime              time.Time  `gorm:"column:start_time"`
	EndTime                *time.Time `gorm:"column:end_time"`
	EndScheduledAt         *time.Time `gorm:"column:end_scheduled_at"`
	BookedDurationMinutes  int        `gorm:"column:booked_duration_minutes"`
	DurationMinutes        int        `gorm:"column:duration_minutes"`
	RentalAmount           float64    `gorm:"column:rental_amount"`
	ExtraStickCount        int        `gorm:"column:extra_stick_count"`
	ExtraStickAmount       float64    `gorm:"column:extra_stick_amount"`
	PaidTotal              float64    `gorm:"column:paid_total"`
	PaymentCount           int        `gorm:"column:payment_count"`
	IsPackage              bool       `gorm:"column:is_package"`
	TimeBankMinutesUsed    int        `gorm:"column:time_bank_minutes_used"`
	BonusMinutesFromPoints int        `gorm:"column:bonus_minutes_from_points"`
	PromoBonusMinutes      int        `gorm:"column:promo_bonus_minutes"`
}

// List mengembalikan transaksi aktif/selesai pada rentang tanggal.
func (s *Service) List(ctx context.Context, f ListFilter) ([]ListItem, error) {
	start, end := f.StartDate, f.EndDate
	if start == "" || end == "" {
		now := time.Now()
		if end == "" {
			end = now.Format("2006-01-02")
		}
		if start == "" {
			start = now.AddDate(0, 0, -6).Format("2006-01-02")
		}
	}

	query := `
WITH pay AS (
    SELECT session_id,
           COALESCE(SUM(CASE WHEN payment_status = 'paid' THEN total_payment ELSE 0 END), 0) AS paid_total,
           COUNT(CASE WHEN payment_status = 'paid' THEN 1 END) AS payment_count
      FROM payments
     GROUP BY session_id
)
SELECT s.id,
       s.console_id,
       c.name AS console_name,
       COALESCE(cu.name, '') AS customer_name,
       s.status::text AS status,
       s.start_time,
       s.end_time,
       s.end_scheduled_at,
       s.booked_duration_minutes,
       s.duration_minutes,
       s.total_price AS rental_amount,
       s.extra_stick_count,
       s.extra_stick_amount,
       COALESCE(pay.paid_total, 0) AS paid_total,
       COALESCE(pay.payment_count, 0) AS payment_count,
       s.is_package,
       s.time_bank_minutes_used,
       s.bonus_minutes_from_points,
       s.promo_bonus_minutes
  FROM sessions s
  JOIN consoles c ON c.id = s.console_id
  LEFT JOIN customers cu ON cu.id = s.customer_id
  LEFT JOIN pay ON pay.session_id = s.id
 WHERE s.status IN ('active', 'completed')
   AND s.start_time::date BETWEEN ?::date AND ?::date`
	args := []any{start, end}

	switch f.Status {
	case "active", "completed":
		query += " AND s.status = ?"
		args = append(args, f.Status)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + q + "%"
		query += " AND (c.name ILIKE ? OR COALESCE(cu.name, '') ILIKE ? OR s.id::text ILIKE ?)"
		args = append(args, like, like, like)
	}
	query += " ORDER BY s.start_time DESC LIMIT 200"

	var rows []listRow
	if err := s.db.WithContext(ctx).Raw(query, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	items := make([]ListItem, 0, len(rows))
	for _, r := range rows {
		item := ListItem{
			ID: r.ID, ConsoleID: r.ConsoleID, ConsoleName: r.ConsoleName,
			CustomerName: r.CustomerName, Status: r.Status,
			StartTime: r.StartTime, EndTime: r.EndTime,
			EndScheduledAt:        r.EndScheduledAt,
			BookedDurationMinutes: r.BookedDurationMinutes,
			DurationMinutes:       r.DurationMinutes,
			RentalAmount:          r.RentalAmount,
			ExtraStickCount:       r.ExtraStickCount,
			ExtraStickAmount:      r.ExtraStickAmount,
			PaidTotal:             r.PaidTotal, PaymentCount: r.PaymentCount,
		}
		item.CanCorrect, item.CannotReason = basicCorrectionReason(
			entity.SessionStatus(r.Status), r.IsPackage, r.TimeBankMinutesUsed,
			r.BonusMinutesFromPoints, r.PromoBonusMinutes, r.PaidTotal, r.PaymentCount,
		)
		items = append(items, item)
	}
	return items, nil
}

// Detail mengambil satu transaksi beserta pembayarannya.
func (s *Service) Detail(ctx context.Context, id uuid.UUID) (*Detail, error) {
	var session entity.Session
	err := s.db.WithContext(ctx).
		Preload("Console").
		Preload("Customer").
		First(&session, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	var payments []entity.Payment
	if err := s.db.WithContext(ctx).
		Where("session_id = ?", id).
		Order("created_at ASC").
		Find(&payments).Error; err != nil {
		return nil, err
	}

	sum := summarizePayments(payments)
	stickPrice, stickEnabled, err := s.stickSettings(ctx)
	if err != nil {
		return nil, err
	}

	item := listItemFromSession(session, sum)
	detail := &Detail{
		ListItem:       item,
		PricePerHour:   consolePrice(session),
		ElapsedMinutes: elapsedMinutes(session),
		StickPrice:     stickPrice,
		StickEnabled:   stickEnabled,
		PaidRental:     sum.PaidRental,
		PaidStick:      sum.PaidStick,
		Payments:       paymentItems(payments),
	}
	if detail.PaidRental > 0 {
		detail.RentalAmount = detail.PaidRental
	}
	detail.CanCorrect, detail.CannotReason = correctionReason(session, sum)
	return detail, nil
}

type paymentSummary struct {
	PaidTotal      float64
	PaidRental     float64
	PaidStick      float64
	PaymentCount   int
	PendingCount   int
	PaidRentalRows []entity.Payment
	PaidStickRows  []entity.Payment
	HasDiscount    bool
}

func summarizePayments(payments []entity.Payment) paymentSummary {
	var sum paymentSummary
	for _, p := range payments {
		if p.PaymentStatus == entity.PaymentStatusPending {
			sum.PendingCount++
		}
		if p.PaymentStatus != entity.PaymentStatusPaid {
			continue
		}
		sum.PaymentCount++
		sum.PaidTotal += p.TotalPayment
		if p.VoucherID != nil || p.DiscountAmount > 0 || p.AutoDiscountAmount > 0 {
			sum.HasDiscount = true
		}
		if p.PaymentKind == "stick" {
			sum.PaidStick += p.TotalPayment
			sum.PaidStickRows = append(sum.PaidStickRows, p)
		} else {
			sum.PaidRental += p.TotalPayment
			sum.PaidRentalRows = append(sum.PaidRentalRows, p)
		}
	}
	return sum
}

func listItemFromSession(session entity.Session, sum paymentSummary) ListItem {
	customerName := ""
	if session.Customer != nil {
		customerName = session.Customer.Name
	}
	item := ListItem{
		ID: session.ID, ConsoleID: session.ConsoleID,
		ConsoleName: "", CustomerName: customerName,
		Status:    string(session.Status),
		StartTime: session.StartTime, EndTime: session.EndTime,
		EndScheduledAt:        session.EndScheduledAt,
		BookedDurationMinutes: session.BookedDurationMinutes,
		DurationMinutes:       session.DurationMinutes,
		RentalAmount:          session.TotalPrice,
		ExtraStickCount:       session.ExtraStickCount,
		ExtraStickAmount:      session.ExtraStickAmount,
		PaidTotal:             sum.PaidTotal, PaymentCount: sum.PaymentCount,
	}
	if session.Console != nil {
		item.ConsoleName = session.Console.Name
	}
	item.CanCorrect, item.CannotReason = correctionReason(session, sum)
	return item
}

func consolePrice(session entity.Session) float64 {
	if session.Console == nil {
		return 0
	}
	return session.Console.PricePerHour
}

func elapsedMinutes(session entity.Session) int {
	if session.Status != entity.SessionStatusActive {
		return 0
	}
	m := int(math.Ceil(time.Since(session.StartTime).Minutes()))
	if m < 0 {
		return 0
	}
	return m
}

func (s *Service) stickSettings(ctx context.Context) (float64, bool, error) {
	var rows []struct {
		Key   string `gorm:"column:key"`
		Value string `gorm:"column:value"`
	}
	if err := s.db.WithContext(ctx).Table("app_settings").
		Select("key, value").
		Where("key IN ?", []string{"extra_stick_price", "extra_stick_enabled"}).
		Scan(&rows).Error; err != nil {
		return 0, false, err
	}
	var price float64
	var enabled bool
	for _, r := range rows {
		switch r.Key {
		case "extra_stick_price":
			price, _ = strconv.ParseFloat(strings.TrimSpace(r.Value), 64)
		case "extra_stick_enabled":
			v := strings.ToLower(strings.TrimSpace(r.Value))
			enabled = v == "true" || v == "1" || v == "yes"
		}
	}
	return price, enabled, nil
}

func basicCorrectionReason(status entity.SessionStatus, isPackage bool, timeBankUsed, pointsUsed, promoBonus int, paidTotal float64, paymentCount int) (bool, string) {
	if status != entity.SessionStatusActive && status != entity.SessionStatusCompleted {
		return false, "Hanya sesi aktif atau selesai yang bisa dikoreksi"
	}
	if isPackage {
		return false, "Sesi paket rental tidak bisa dikoreksi lewat menu ini"
	}
	if timeBankUsed > 0 || pointsUsed > 0 || promoBonus > 0 {
		return false, "Sesi dengan bank waktu/poin/bonus promo tidak bisa dikoreksi lewat menu ini"
	}
	if paidTotal <= 0 || paymentCount <= 0 {
		return false, "Sesi belum memiliki pembayaran lunas"
	}
	return true, ""
}

func correctionReason(session entity.Session, sum paymentSummary) (bool, string) {
	if ok, reason := basicCorrectionReason(
		session.Status, session.IsPackage, session.TimeBankMinutesUsed,
		session.BonusMinutesFromPoints, session.PromoBonusMinutes,
		sum.PaidTotal, sum.PaymentCount,
	); !ok {
		return false, reason
	}
	if sum.PendingCount > 0 {
		return false, "Masih ada pembayaran pending pada sesi ini; selesaikan dulu"
	}
	if sum.HasDiscount {
		return false, "Sesi memiliki diskon/voucher; koreksi komposisi tidak didukung"
	}
	if len(sum.PaidRentalRows) != 1 {
		if len(sum.PaidRentalRows) == 0 {
			return false, "Tidak ada pembayaran rental lunas yang bisa dikoreksi"
		}
		return false, "Ada lebih dari satu pembayaran rental (perpanjangan); koreksi manual diperlukan"
	}
	return true, ""
}

func paymentItems(payments []entity.Payment) []PaymentItem {
	out := make([]PaymentItem, 0, len(payments))
	for _, p := range payments {
		out = append(out, PaymentItem{
			ID: p.ID, Amount: p.Amount, TotalPayment: p.TotalPayment,
			CashReceived: p.CashReceived, ChangeAmount: p.ChangeAmount,
			PaymentMethod: string(p.PaymentMethod),
			PaymentStatus: string(p.PaymentStatus),
			PaymentKind:   p.PaymentKind, Notes: p.Notes,
			PaidAt: p.PaidAt, CreatedAt: p.CreatedAt,
		})
	}
	return out
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// Apply menerapkan koreksi komposisi/waktu dengan total pembayaran tetap.
func (s *Service) Apply(ctx context.Context, id uuid.UUID, req ApplyRequest, actor uuid.UUID) (*ApplyResult, error) {
	now := time.Now()
	result := &ApplyResult{
		SessionID: id, Reason: req.Reason,
		OldDurationMinutes: 0, NewDurationMinutes: req.DurationMinutes,
		OldRentalAmount: 0, NewRentalAmount: round2(req.RentalAmount),
		OldStickCount: 0, NewStickCount: req.ExtraStickCount,
		OldStickAmount: 0, NewStickAmount: 0,
		OldPaidTotal: 0, NewPaidTotal: 0,
	}
	newRental := round2(req.RentalAmount)

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var session entity.Session
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Preload("Console").
			First(&session, "id = ?", id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}

		var payments []entity.Payment
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("session_id = ?", id).
			Order("created_at ASC").
			Find(&payments).Error; err != nil {
			return err
		}

		sum := summarizePayments(payments)
		if ok, reason := correctionReason(session, sum); !ok {
			return userError("%s", reason)
		}
		rentalPayment := sum.PaidRentalRows[0]
		if rentalPayment.PaymentMethod != entity.PaymentMethodCash &&
			rentalPayment.PaymentMethod != entity.PaymentMethodQRIS &&
			rentalPayment.PaymentMethod != entity.PaymentMethodTransfer {
			return userError("Metode pembayaran sesi tidak didukung untuk koreksi")
		}

		stickPrice, stickEnabled, err := s.stickSettings(ctx)
		if err != nil {
			return err
		}
		if req.ExtraStickCount > 0 && (!stickEnabled || stickPrice <= 0) {
			return userError("Fitur/harga tambah stik belum diatur")
		}
		newStick := round2(float64(req.ExtraStickCount) * stickPrice)
		newTotal := round2(newRental + newStick)
		if math.Abs(newTotal-sum.PaidTotal) > 0.01 {
			return userError(
				"Total koreksi Rp%s harus sama dengan total pembayaran saat ini Rp%s. "+
					"Menu ini hanya mengoreksi komposisi/waktu, belum refund atau selisih.",
				formatMoney(newTotal), formatMoney(sum.PaidTotal),
			)
		}

		newEnd := session.StartTime.Add(time.Duration(req.DurationMinutes) * time.Minute)
		if session.Status == entity.SessionStatusActive {
			minDuration := elapsedMinutes(session)
			if req.DurationMinutes < minDuration {
				return userError(
					"Durasi baru %d menit lebih kecil dari waktu berjalan %d menit",
					req.DurationMinutes, minDuration,
				)
			}
		} else {
			var overlapping int64
			if err := tx.Model(&entity.Session{}).
				Where("console_id = ? AND id <> ? AND status IN ? AND start_time > ? AND start_time < ?",
					session.ConsoleID, id,
					[]entity.SessionStatus{entity.SessionStatusActive, entity.SessionStatusCompleted},
					session.StartTime, newEnd,
				).Count(&overlapping).Error; err != nil {
				return err
			}
			if overlapping > 0 {
				return userError("Waktu baru bertabrakan dengan sesi lain di konsol yang sama")
			}
		}

		updates := map[string]any{
			"booked_duration_minutes": req.DurationMinutes,
			"paid_duration_minutes":   req.DurationMinutes,
			"end_scheduled_at":        newEnd,
			"total_price":             newRental,
			"extra_stick_count":       req.ExtraStickCount,
			"extra_stick_amount":      newStick,
			"updated_at":              now,
		}
		if session.Status == entity.SessionStatusCompleted {
			updates["duration_minutes"] = req.DurationMinutes
			updates["end_time"] = newEnd
		}
		if err := tx.Model(&entity.Session{}).
			Where("id = ?", id).
			Updates(updates).Error; err != nil {
			return err
		}

		oldChange := rentalPayment.ChangeAmount
		if oldChange < 0 {
			oldChange = 0
		}
		if err := tx.Model(&entity.Payment{}).
			Where("id = ?", rentalPayment.ID).
			Updates(map[string]any{
				"amount":        newRental,
				"total_payment": newRental,
				"cash_received": newRental + oldChange,
				"change_amount": oldChange,
				"updated_at":    now,
			}).Error; err != nil {
			return err
		}

		var refundedBy *uuid.UUID
		if actor != uuid.Nil {
			refundedBy = &actor
		}
		for _, p := range sum.PaidStickRows {
			if err := tx.Model(&entity.Payment{}).
				Where("id = ?", p.ID).
				Updates(map[string]any{
					"payment_status": entity.PaymentStatusRefunded,
					"refunded_by":    refundedBy,
					"refunded_at":    now,
					"updated_at":     now,
				}).Error; err != nil {
				return err
			}
		}

		if newStick > 0 {
			paidAt := rentalPayment.PaidAt
			if paidAt == nil {
				paidAt = &now
			}
			createdAt := rentalPayment.CreatedAt
			if createdAt.IsZero() {
				createdAt = now
			}
			newPayment := entity.Payment{
				ID:            uuid.New(),
				SessionID:     session.ID,
				Amount:        newStick,
				TotalPayment:  newStick,
				CashReceived:  newStick,
				ChangeAmount:  0,
				PaymentMethod: rentalPayment.PaymentMethod,
				PaymentStatus: entity.PaymentStatusPaid,
				PaymentKind:   "stick",
				PaidAt:        paidAt,
				Notes:         "Tambah stik",
				CreatedAt:     createdAt,
				UpdatedAt:     now,
				CreatedBy:     rentalPayment.CreatedBy,
				ReceivedBy:    rentalPayment.ReceivedBy,
				ReceivedAt:    rentalPayment.ReceivedAt,
			}
			if err := tx.Create(&newPayment).Error; err != nil {
				return err
			}
		}

		result.ConsoleID = session.ConsoleID
		result.Status = string(session.Status)
		result.OldDurationMinutes = session.BookedDurationMinutes
		result.OldRentalAmount = round2(rentalPayment.TotalPayment)
		result.OldStickCount = session.ExtraStickCount
		result.OldStickAmount = round2(sum.PaidStick)
		result.OldPaidTotal = round2(sum.PaidTotal)
		result.NewStickAmount = newStick
		result.NewPaidTotal = newTotal
		result.Detail = &Detail{
			ListItem: ListItem{
				ID: session.ID, ConsoleID: session.ConsoleID,
				ConsoleName:  itemConsoleName(session),
				CustomerName: itemCustomerName(session),
				Status:       result.Status, StartTime: session.StartTime,
				EndTime: session.EndTime, EndScheduledAt: &newEnd,
				BookedDurationMinutes: req.DurationMinutes,
				DurationMinutes:       session.DurationMinutes,
				RentalAmount:          newRental,
				ExtraStickCount:       req.ExtraStickCount,
				ExtraStickAmount:      newStick,
				PaidTotal:             newTotal, PaymentCount: sum.PaymentCount,
				CanCorrect: true,
			},
			PricePerHour:   consolePrice(session),
			ElapsedMinutes: elapsedMinutes(session),
			StickPrice:     stickPrice, StickEnabled: stickEnabled,
			PaidRental: newRental, PaidStick: newStick,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Ambil detail final dari DB supaya pembayaran/relasi konsisten.
	if detail, detailErr := s.Detail(ctx, id); detailErr == nil {
		result.Detail = detail
	}
	return result, nil
}

func itemConsoleName(session entity.Session) string {
	if session.Console != nil {
		return session.Console.Name
	}
	return ""
}

func itemCustomerName(session entity.Session) string {
	if session.Customer != nil {
		return session.Customer.Name
	}
	return ""
}

func formatMoney(v float64) string {
	n := int64(math.Round(v))
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	b.Grow(len(s) + len(s)/3)
	for i := 0; i < len(s); i++ {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
