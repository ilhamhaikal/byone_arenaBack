package usecase

import (
	"context"
	"errors"

	"byone-arena/internal/domain/entity"
	"byone-arena/internal/domain/repository"

	"github.com/google/uuid"
)

// PaymentUseCase mendefinisikan logika bisnis untuk manajemen pembayaran tunai
type PaymentUseCase interface {
	GetPaymentByID(ctx context.Context, id uuid.UUID) (*entity.Payment, error)
	GetPaymentBySessionID(ctx context.Context, sessionID uuid.UUID) (*entity.Payment, error)
	// GetPaymentsBySessionID mengembalikan SEMUA payment milik satu sesi (base + tiap perpanjangan)
	GetPaymentsBySessionID(ctx context.Context, sessionID uuid.UUID) ([]*entity.Payment, error)
	// GetRentalTransactionHistory mengambil riwayat transaksi pembayaran rental.
	// date kosong = semua tanggal; format YYYY-MM-DD.
	GetRentalTransactionHistory(ctx context.Context, date string) ([]*entity.RentalTransactionRow, error)
	CreateCashPayment(ctx context.Context, req *CreateCashPaymentRequest) (*entity.Payment, error)
	RefundPayment(ctx context.Context, id uuid.UUID) (*entity.Payment, error)
}

type paymentUseCase struct {
	paymentRepo repository.PaymentRepository
	sessionRepo repository.SessionRepository
}

// NewPaymentUseCase membuat instance baru PaymentUseCase
func NewPaymentUseCase(paymentRepo repository.PaymentRepository, sessionRepo repository.SessionRepository) PaymentUseCase {
	return &paymentUseCase{
		paymentRepo: paymentRepo,
		sessionRepo: sessionRepo,
	}
}

// CreateCashPaymentRequest payload untuk membuat pembayaran tunai
type CreateCashPaymentRequest struct {
	SessionID    uuid.UUID `json:"sessionId"    validate:"required"`
	CashReceived float64   `json:"cashReceived" validate:"required,gt=0"`
	VoucherCode  string    `json:"voucherCode"` // opsional — kode diskon voucher
	Notes        string    `json:"notes"`
	// Metode pembayaran: cash (default), qris, atau transfer.
	PaymentMethod string `json:"paymentMethod" validate:"omitempty,oneof=cash qris transfer"`
	// CreatedBy diisi server dari token, bukan client.
	CreatedBy *uuid.UUID `json:"-"`
}

func (uc *paymentUseCase) GetPaymentByID(ctx context.Context, id uuid.UUID) (*entity.Payment, error) {
	payment, err := uc.paymentRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if payment == nil {
		return nil, errors.New("data pembayaran tidak ditemukan")
	}
	return payment, nil
}

func (uc *paymentUseCase) GetPaymentBySessionID(ctx context.Context, sessionID uuid.UUID) (*entity.Payment, error) {
	return uc.paymentRepo.FindBySessionID(ctx, sessionID)
}

func (uc *paymentUseCase) GetRentalTransactionHistory(ctx context.Context, date string) ([]*entity.RentalTransactionRow, error) {
	return uc.paymentRepo.FindRentalTransactionHistory(ctx, date)
}

func (uc *paymentUseCase) GetPaymentsBySessionID(ctx context.Context, sessionID uuid.UUID) ([]*entity.Payment, error) {
	return uc.paymentRepo.FindAllBySessionID(ctx, sessionID)
}

// CreateCashPayment membuat pembayaran tunai melalui stored procedure
// Validasi, diskon voucher, perhitungan kembalian, dan update status dilakukan di SP
func (uc *paymentUseCase) CreateCashPayment(ctx context.Context, req *CreateCashPaymentRequest) (*entity.Payment, error) {
	// Metode pembayaran: default cash; qris/transfer tetap dicatat meski uang
	// tunai tidak dikirim (SP + finalisasi metode berjalan atomik di repository).
	method := entity.PaymentMethod(req.PaymentMethod)
	if method != entity.PaymentMethodQRIS && method != entity.PaymentMethodTransfer {
		method = entity.PaymentMethodCash
	}

	payment := &entity.Payment{
		SessionID:     req.SessionID,
		PaymentMethod: method,
		CashReceived:  req.CashReceived,
		VoucherCode:   req.VoucherCode,
		Notes:         req.Notes,
		CreatedBy:     req.CreatedBy,
	}

	// byoneCreatePayment menangani: validasi sesi, apply voucher, hitung kembalian, set status paid
	if err := uc.paymentRepo.Create(ctx, payment); err != nil {
		return nil, err
	}
	return payment, nil
}

func (uc *paymentUseCase) RefundPayment(ctx context.Context, id uuid.UUID) (*entity.Payment, error) {
	payment, err := uc.paymentRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if payment == nil {
		return nil, errors.New("data pembayaran tidak ditemukan")
	}

	// byoneRefundPayment menangani validasi status
	if err := uc.paymentRepo.UpdateStatus(ctx, id, entity.PaymentStatusRefunded); err != nil {
		return nil, err
	}

	payment.PaymentStatus = entity.PaymentStatusRefunded
	return payment, nil
}
