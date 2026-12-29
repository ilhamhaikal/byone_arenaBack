package entity

import (
	"time"

	"github.com/google/uuid"
)

// PaymentMethod mendefinisikan metode pembayaran.
type PaymentMethod string

const (
	PaymentMethodCash     PaymentMethod = "cash"
	PaymentMethodQRIS     PaymentMethod = "qris"
	PaymentMethodTransfer PaymentMethod = "transfer"
	PaymentMethodPoints   PaymentMethod = "points"
)

// PaymentStatus mendefinisikan status pembayaran
type PaymentStatus string

const (
	PaymentStatusPending  PaymentStatus = "pending"
	PaymentStatusPaid     PaymentStatus = "paid"
	PaymentStatusRefunded PaymentStatus = "refunded"
)

// Payment merepresentasikan transaksi pembayaran tunai dari satu sesi rental
type Payment struct {
	ID                 uuid.UUID     `json:"id"              gorm:"type:uuid;primaryKey;default:uuid_generate_v4()"`
	SessionID          uuid.UUID     `json:"sessionId"       gorm:"type:uuid;not null;index"`
	VoucherID          *uuid.UUID    `json:"voucherId,omitempty" gorm:"type:uuid;index"`
	Amount             float64       `json:"amount"          gorm:"not null;type:numeric(10,2)"`
	DiscountAmount     float64       `json:"discountAmount"  gorm:"not null;default:0;type:numeric(10,2)"` // nominal diskon yang diberikan
	PaymentMethod      PaymentMethod `json:"paymentMethod"   gorm:"not null;default:'cash';size:20"`
	PaymentStatus      PaymentStatus `json:"paymentStatus"   gorm:"not null;default:'pending';size:20;index"`
	PaidAt             *time.Time    `json:"paidAt,omitempty"`
	CashReceived       float64       `json:"cashReceived"        gorm:"not null;default:0;type:numeric(10,2)"` // uang yang diterima
	ChangeAmount       float64       `json:"changeAmount"        gorm:"not null;default:0;type:numeric(10,2)"` // kembalian
	AutoDiscountAmount float64       `json:"autoDiscountAmount" gorm:"not null;default:0;type:numeric(10,2)"`  // diskon otomatis (happy hour, member, dll)
	TotalPayment       float64       `json:"totalPayment"       gorm:"not null;default:0;type:numeric(10,2)"`  // jumlah final dibayar = amount - discount - auto_discount
	Notes              string        `json:"notes,omitempty"    gorm:"type:text"`
	// PaymentKind membedakan payment sewa/perpanjangan dengan add-on stik.
	// Payment stik tidak menghalangi pembayaran sewa yang masih pending.
	PaymentKind string `json:"paymentKind" gorm:"not null;default:'rental';size:20"`
	// CreatedBy = petugas yang membuat/mencatat pembayaran.
	CreatedBy *uuid.UUID `json:"createdBy,omitempty" gorm:"type:uuid;index"`
	// ReceivedBy = petugas yang benar-benar menerima uang saat pembayaran
	// dikonfirmasi. Ini yang dipakai untuk atribusi kas/setoran.
	ReceivedBy *uuid.UUID `json:"receivedBy,omitempty" gorm:"column:received_by;type:uuid;index"`
	ReceivedAt *time.Time `json:"receivedAt,omitempty" gorm:"column:received_at"`
	// ResponsibleUserID = penanggung jawab penagihan untuk payment pending.
	ResponsibleUserID *uuid.UUID `json:"responsibleUserId,omitempty" gorm:"column:responsible_user_id;type:uuid;index"`
	ResponsibleSince  *time.Time `json:"responsibleSince,omitempty"  gorm:"column:responsible_since"`
	CreatedAt         time.Time  `json:"createdAt"       gorm:"autoCreateTime"`
	UpdatedAt         time.Time  `json:"updatedAt"       gorm:"autoUpdateTime"`

	// Relasi
	Session *Session `json:"session,omitempty"  gorm:"foreignKey:SessionID"`
	Voucher *Voucher `json:"voucher,omitempty"  gorm:"foreignKey:VoucherID"`

	// Field transient — hanya untuk dikirim ke stored procedure, tidak disimpan langsung
	VoucherCode string `json:"-" gorm:"-"`
}

func (Payment) TableName() string { return "payments" }

// RentalTransactionRow adalah satu baris tagihan rental untuk halaman Riwayat.
// Satu sesi = satu baris; pembayaran awal, perpanjangan, poin, dan pelunasan
// digabung. PaymentStatus menentukan apakah tagihan masih pending.
type RentalTransactionRow struct {
	PaymentID uuid.UUID  `json:"paymentId"             gorm:"column:payment_id"`
	SessionID uuid.UUID  `json:"sessionId"             gorm:"column:session_id"`
	PaidAt    *time.Time `json:"paidAt"                gorm:"column:paid_at"`
	CreatedAt time.Time  `json:"createdAt"             gorm:"column:created_at"`
	// SessionTotal = total seluruh pembayaran sesi (paid+pending, bukan
	// refunded). Dipakai halaman Riwayat agar invoice menampilkan total sesi.
	SessionTotal          float64    `json:"sessionTotal"          gorm:"column:session_total"`
	Amount                float64    `json:"amount"                gorm:"column:amount"`
	DiscountAmount        float64    `json:"discountAmount"        gorm:"column:discount_amount"`
	AutoDiscountAmount    float64    `json:"autoDiscountAmount"    gorm:"column:auto_discount_amount"`
	TotalPayment          float64    `json:"totalPayment"          gorm:"column:total_payment"`
	PaymentMethod         string     `json:"paymentMethod"         gorm:"column:payment_method"`
	PaymentKind           string     `json:"paymentKind"           gorm:"column:payment_kind"`
	PaymentStatus         string     `json:"paymentStatus"         gorm:"column:payment_status"`
	PaidAmount            float64    `json:"paidAmount"            gorm:"column:paid_amount"`
	PendingAmount         float64    `json:"pendingAmount"         gorm:"column:pending_amount"`
	PaymentCount          int        `json:"paymentCount"          gorm:"column:payment_count"`
	Notes                 string     `json:"notes"                 gorm:"column:notes"`
	ConsoleName           string     `json:"consoleName"           gorm:"column:console_name"`
	ConsoleType           string     `json:"consoleType"           gorm:"column:console_type"`
	CustomerName          string     `json:"customerName"          gorm:"column:customer_name"`
	SessionStatus         string     `json:"sessionStatus"         gorm:"column:session_status"`
	StartTime             time.Time  `json:"startTime"             gorm:"column:start_time"`
	EndTime               *time.Time `json:"endTime"               gorm:"column:end_time"`
	BookedDurationMinutes int        `json:"bookedDurationMinutes" gorm:"column:booked_duration_minutes"`
	IsOpenEnded           bool       `json:"isOpenEnded"           gorm:"column:is_open_ended"`
	PaymentSeq            int        `json:"paymentSeq"            gorm:"column:payment_seq"`
	// TransactionNo = nomor urut transaksi (1,2,3,...) pada rentang yang
	// diminta. Dipakai halaman Riwayat agar mudah diaudit.
	TransactionNo int  `json:"transactionNo" gorm:"column:transaction_no"`
	IsExtension   bool `json:"isExtension"   gorm:"-"`
}
