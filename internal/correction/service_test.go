package correction

import (
	"testing"
	"time"

	"byone-arena/internal/domain/entity"

	"github.com/google/uuid"
)

func TestSummarizePayments(t *testing.T) {
	discountID := uuid.New()
	payments := []entity.Payment{
		{ID: uuid.New(), PaymentStatus: entity.PaymentStatusPaid, PaymentKind: "rental", TotalPayment: 6000, VoucherID: &discountID},
		{ID: uuid.New(), PaymentStatus: entity.PaymentStatusPaid, PaymentKind: "stick", TotalPayment: 1000},
		{ID: uuid.New(), PaymentStatus: entity.PaymentStatusRefunded, PaymentKind: "stick", TotalPayment: 1000},
		{ID: uuid.New(), PaymentStatus: entity.PaymentStatusPending, PaymentKind: "rental", TotalPayment: 500},
	}
	sum := summarizePayments(payments)
	if sum.PaidTotal != 7000 {
		t.Fatalf("PaidTotal = %v, want 7000", sum.PaidTotal)
	}
	if sum.PaidRental != 6000 || sum.PaidStick != 1000 {
		t.Fatalf("rental/stick = %v/%v", sum.PaidRental, sum.PaidStick)
	}
	if sum.PendingCount != 1 || sum.PaymentCount != 2 {
		t.Fatalf("pending/count = %d/%d", sum.PendingCount, sum.PaymentCount)
	}
	if !sum.HasDiscount {
		t.Fatal("voucher harus terdeteksi sebagai diskon")
	}
	if len(sum.PaidRentalRows) != 1 || len(sum.PaidStickRows) != 1 {
		t.Fatalf("rows rental/stick = %d/%d", len(sum.PaidRentalRows), len(sum.PaidStickRows))
	}
}

func TestBasicCorrectionReason(t *testing.T) {
	if ok, _ := basicCorrectionReason(entity.SessionStatusActive, false, 0, 0, 0, 7000, 1); !ok {
		t.Fatal("sesi aktif sederhana harus bisa dikoreksi")
	}
	if ok, _ := basicCorrectionReason(entity.SessionStatusActive, true, 0, 0, 0, 7000, 1); ok {
		t.Fatal("sesi paket tidak boleh dikoreksi")
	}
	if ok, _ := basicCorrectionReason(entity.SessionStatusCancelled, false, 0, 0, 0, 7000, 1); ok {
		t.Fatal("sesi cancelled tidak boleh dikoreksi")
	}
}

func TestCorrectionReasonRejectsMultiRental(t *testing.T) {
	session := entity.Session{
		Status:    entity.SessionStatusActive,
		StartTime: time.Now().Add(-time.Minute),
	}
	payments := []entity.Payment{
		{PaymentStatus: entity.PaymentStatusPaid, PaymentKind: "rental", TotalPayment: 3000},
		{PaymentStatus: entity.PaymentStatusPaid, PaymentKind: "rental", TotalPayment: 3000},
	}
	ok, reason := correctionReason(session, summarizePayments(payments))
	if ok || reason == "" {
		t.Fatalf("multi rental harus ditolak, got ok=%v reason=%q", ok, reason)
	}
}

func TestFormatMoney(t *testing.T) {
	cases := map[float64]string{
		0: "0", 1000: "1.000", 7000: "7.000", 1006250: "1.006.250",
	}
	for in, want := range cases {
		if got := formatMoney(in); got != want {
			t.Fatalf("formatMoney(%v) = %q, want %q", in, got, want)
		}
	}
}
