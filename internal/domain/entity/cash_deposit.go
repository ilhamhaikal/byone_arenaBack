package entity

import (
	"time"

	"github.com/google/uuid"
)

// CashDeposit adalah setoran tunai. Rental dan makanan/minuman selalu
// merupakan record terpisah; menu hanya menggabungkan keduanya secara visual.
type CashDeposit struct {
	ID          uuid.UUID `json:"id"            gorm:"type:uuid;primaryKey"`
	DepositCode string    `json:"depositCode"   gorm:"column:deposit_code"`
	DepositType string    `json:"depositType"   gorm:"column:deposit_type"` // rental | food
	Level       string    `json:"level"         gorm:"column:level"`        // cashier_admin | admin_superadmin

	FromUserID uuid.UUID `json:"fromUserId" gorm:"column:from_user_id"`
	FromRole   string    `json:"fromRole"   gorm:"column:from_role"`
	ToUserID   uuid.UUID `json:"toUserId"   gorm:"column:to_user_id"`
	ToRole     string    `json:"toRole"     gorm:"column:to_role"`

	ObligationDate *time.Time `json:"obligationDate,omitempty" gorm:"column:obligation_date"`
	PeriodStart    time.Time  `json:"periodStart"               gorm:"column:period_start"`
	PeriodEnd      time.Time  `json:"periodEnd"                 gorm:"column:period_end"`

	SystemAmount float64 `json:"systemAmount" gorm:"column:system_amount"`
	Status       string  `json:"status"       gorm:"column:status"`

	Notes          string     `json:"notes"           gorm:"column:notes"`
	ConfirmedBy    *uuid.UUID `json:"confirmedBy,omitempty"    gorm:"column:confirmed_by"`
	ConfirmedAt    *time.Time `json:"confirmedAt,omitempty"    gorm:"column:confirmed_at"`
	RejectedReason string     `json:"rejectedReason,omitempty" gorm:"column:rejected_reason"`

	CreatedAt time.Time `json:"createdAt" gorm:"column:created_at"`
	UpdatedAt time.Time `json:"updatedAt" gorm:"column:updated_at"`

	FromName   string `json:"fromName,omitempty" gorm:"column:from_name;->"`
	ToName     string `json:"toName,omitempty"   gorm:"column:to_name;->"`
	TotalCount int64  `json:"-"                 gorm:"column:total_count;->"`
}

func (CashDeposit) TableName() string { return "cash_deposits" }

// CashDepositItem mengikat satu sumber tunai ke setoran agar tidak dihitung
// dua kali.
type CashDepositItem struct {
	ID         uuid.UUID `json:"id"         gorm:"type:uuid;primaryKey"`
	DepositID  uuid.UUID `json:"depositId"  gorm:"column:deposit_id"`
	SourceType string    `json:"sourceType" gorm:"column:source_type"`
	SourceID   uuid.UUID `json:"sourceId"   gorm:"column:source_id"`
	Amount     float64   `json:"amount"     gorm:"column:amount"`
	CreatedAt  time.Time `json:"createdAt"  gorm:"column:created_at"`
}

func (CashDepositItem) TableName() string { return "cash_deposit_items" }
