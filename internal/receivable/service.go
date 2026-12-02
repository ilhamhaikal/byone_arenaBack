// Package receivable mengelola piutang pembayaran pending dan serah terimanya
// antar kasir/shift/admin. Piutang bukan kas: uang baru masuk ke Setoran saat
// pembayaran dikonfirmasi dan received_by tercatat.
package receivable

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"byone-arena/internal/domain/entity"
	"byone-arena/pkg/spname"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

var (
	ErrNotResponsible = errors.New("piutang ini bukan tanggung jawab Anda")
	ErrNotPending     = errors.New("pembayaran sudah tidak pending")
	ErrTargetInvalid  = errors.New("tujuan serah terima tidak valid")
	ErrNoPayments     = errors.New("tidak ada piutang yang dipilih")
)

// HandoverRequiredError dikembalikan saat kasir logout tetapi masih memegang
// piutang yang belum diserahterimakan.
type HandoverRequiredError struct {
	Count       int     `json:"count"`
	Amount      float64 `json:"amount"`
	SuggestedTo *Target `json:"suggestedTo,omitempty"`
}

func (e *HandoverRequiredError) Error() string {
	return fmt.Sprintf(
		"Masih ada %d piutang pending (Rp %.0f) yang harus diserahterimakan "+
			"ke kasir berikutnya atau admin sebelum logout.",
		e.Count, e.Amount)
}

// Item satu piutang pending.
type Item struct {
	PaymentID         uuid.UUID  `json:"paymentId"`
	SessionID         *uuid.UUID `json:"sessionId,omitempty"`
	Amount            float64    `json:"amount"`
	TotalPayment      float64    `json:"totalPayment"`
	PaymentMethod     string     `json:"paymentMethod"`
	CreatedAt         time.Time  `json:"createdAt"`
	CreatedBy         *uuid.UUID `json:"createdBy,omitempty"`
	CreatedByName     string     `json:"createdByName"`
	ResponsibleUserID *uuid.UUID `json:"responsibleUserId,omitempty"`
	ResponsibleName   string     `json:"responsibleName"`
	ConsoleName       string     `json:"consoleName"`
	CustomerName      string     `json:"customerName"`
	SessionStatus     string     `json:"sessionStatus"`
}

// Target tujuan serah terima.
type Target struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Role string    `json:"role"`
}

// HandoverRow riwayat serah terima.
type HandoverRow struct {
	ID          uuid.UUID  `json:"id"          gorm:"column:id"`
	PaymentID   uuid.UUID  `json:"paymentId"   gorm:"column:payment_id"`
	Amount      float64    `json:"amount"      gorm:"column:amount"`
	Status      string     `json:"status"      gorm:"column:status"`
	Notes       string     `json:"notes"       gorm:"column:notes"`
	FromName    string     `json:"fromName"    gorm:"column:from_name"`
	ToName      string     `json:"toName"      gorm:"column:to_name"`
	CreatedAt   time.Time  `json:"createdAt"   gorm:"column:created_at"`
	CollectedAt *time.Time `json:"collectedAt" gorm:"column:collected_at"`
}

// Service mengelola piutang dan serah terimanya.
type Service struct {
	db *gorm.DB
}

func NewService(db *gorm.DB) *Service { return &Service{db: db} }

const pendingSelect = `
	SELECT p.id AS payment_id,
	       p.session_id,
	       p.amount::float8 AS amount,
	       p.total_payment::float8 AS total_payment,
	       p.payment_method,
	       p.created_at,
	       p.created_by,
	       COALESCE(cu.full_name, '') AS created_by_name,
	       p.responsible_user_id,
	       COALESCE(ru.full_name, '') AS responsible_name,
	       COALESCE(c.name, '') AS console_name,
	       COALESCE(cust.name, '') AS customer_name,
	       COALESCE(s.status, '') AS session_status
	FROM payments p
	LEFT JOIN sessions s ON s.id = p.session_id
	LEFT JOIN consoles c ON c.id = s.console_id
	LEFT JOIN customers cust ON cust.id = s.customer_id
	LEFT JOIN users cu ON cu.id = p.created_by
	LEFT JOIN users ru ON ru.id = p.responsible_user_id
	WHERE p.payment_status = 'pending'`

// List mengembalikan piutang yang relevan untuk aktor.
// Kasir hanya melihat piutang yang menjadi tanggung jawabnya; admin/superadmin
// melihat seluruh piutang untuk pengawasan.
func (s *Service) List(ctx context.Context, actor entity.User) ([]Item, error) {
	var rows []Item
	err := s.db.WithContext(ctx).Raw(
		"SELECT * FROM "+spname.Ident("ReceivableList")+"(?, ?)",
		actor.ID, string(actor.Role),
	).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []Item{}
	}
	return rows, nil
}

// Total menghitung jumlah dan nominal piutang aktor.
func (s *Service) Total(ctx context.Context, actor entity.User) (int, float64, error) {
	rows, err := s.List(ctx, actor)
	if err != nil {
		return 0, 0, err
	}
	var amount float64
	for _, row := range rows {
		amount += row.Amount
	}
	return len(rows), amount, nil
}

// Targets daftar user aktif yang boleh menerima serah terima piutang.
func (s *Service) Targets(ctx context.Context, actor entity.User) ([]Target, error) {
	var rows []Target
	err := s.db.WithContext(ctx).Raw(
		"SELECT * FROM "+spname.Ident("ReceivableTargets")+"(?)", actor.ID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []Target{}
	}
	return rows, nil
}

// SuggestedTarget menyarankan kasir aktif lain, lalu admin, lalu superadmin.
func (s *Service) SuggestedTarget(ctx context.Context, actor entity.User) *Target {
	targets, err := s.Targets(ctx, actor)
	if err != nil || len(targets) == 0 {
		return nil
	}
	for i := range targets {
		if targets[i].Role == string(entity.UserRoleKasir) {
			return &targets[i]
		}
	}
	for i := range targets {
		if targets[i].Role == string(entity.UserRoleAdmin) {
			return &targets[i]
		}
	}
	return &targets[0]
}

// Handover memindahkan tanggung jawab penagihan tanpa memindahkan kas.
func (s *Service) Handover(ctx context.Context, actor entity.User, paymentIDs []uuid.UUID, toUserID uuid.UUID, notes string) (int, float64, error) {
	if len(paymentIDs) == 0 {
		return 0, 0, ErrNoPayments
	}
	if toUserID == actor.ID {
		return 0, 0, ErrTargetInvalid
	}
	raw, err := json.Marshal(paymentIDs)
	if err != nil {
		return 0, 0, err
	}
	var result struct {
		Count  int     `gorm:"column:handled_count"`
		Amount float64 `gorm:"column:total_amount"`
	}
	err = s.db.WithContext(ctx).Raw(
		"SELECT * FROM "+spname.Ident("HandoverReceivable")+"(?::jsonb, ?, ?, ?, ?)",
		string(raw), actor.ID, string(actor.Role), toUserID, strings.TrimSpace(notes),
	).Scan(&result).Error
	if err != nil {
		return 0, 0, mapHandoverError(err)
	}
	return result.Count, result.Amount, nil
}

func mapHandoverError(err error) error {
	msg := strings.ToUpper(err.Error())
	switch {
	case strings.Contains(msg, "NOT_RESPONSIBLE"):
		return ErrNotResponsible
	case strings.Contains(msg, "INVALID_TARGET"):
		return ErrTargetInvalid
	case strings.Contains(msg, "NO_PAYMENTS"):
		return ErrNoPayments
	case strings.Contains(msg, "NOT_PENDING"),
		strings.Contains(msg, "PAYMENT_NOT_FOUND"):
		return ErrNotPending
	default:
		return err
	}
}

// CheckLogout memastikan kasir tidak meninggalkan piutang tanpa serah terima.
func (s *Service) CheckLogout(ctx context.Context, user entity.User) error {
	if user.Role != entity.UserRoleKasir {
		return nil
	}
	count, amount, err := s.Total(ctx, user)
	if err != nil {
		return err
	}
	if count == 0 {
		return nil
	}
	return &HandoverRequiredError{
		Count:       count,
		Amount:      amount,
		SuggestedTo: s.SuggestedTarget(ctx, user),
	}
}

// History riwayat serah terima. Kasir hanya melihat yang melibatkan dirinya.
func (s *Service) History(ctx context.Context, actor entity.User, limit int) ([]HandoverRow, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	var rows []HandoverRow
	err := s.db.WithContext(ctx).Raw(
		"SELECT * FROM "+spname.Ident("ReceivableHistory")+"(?, ?, ?)",
		actor.ID, string(actor.Role), limit,
	).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []HandoverRow{}
	}
	return rows, nil
}
