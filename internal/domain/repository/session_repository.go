package repository

import (
	"context"

	"byone-arena/internal/domain/entity"

	"github.com/google/uuid"
)

// SessionRepository mendefinisikan kontrak akses data untuk entitas Session
type SessionRepository interface {
	FindAll(ctx context.Context) ([]*entity.Session, error)
	FindByID(ctx context.Context, id uuid.UUID) (*entity.Session, error)
	FindByConsoleID(ctx context.Context, consoleID uuid.UUID) ([]*entity.Session, error)
	FindActiveByConsoleID(ctx context.Context, consoleID uuid.UUID) (*entity.Session, error)
	FindByCustomerID(ctx context.Context, customerID uuid.UUID) ([]*entity.Session, error)
	FindActiveSession(ctx context.Context) ([]*entity.Session, error)
	Create(ctx context.Context, session *entity.Session) error
	// CreateWithPayment membuat sesi + pembayaran pre-pay dalam satu transaksi atomik.
	// useTimeBankMinutes & redeemPointUnits opsional (0 = tidak dipakai) — hanya berlaku untuk member.
	// Mengembalikan entitas Payment yang sudah terisi (amount, diskon, kembalian, dll).
	CreateWithPayment(ctx context.Context, session *entity.Session, cashReceived float64, voucherCode string, useTimeBankMinutes int, redeemPointUnits int, paymentMethod string, createdBy *uuid.UUID, payNow bool) (*entity.Payment, error)
	// StartOpenSession membuat sesi tanpa jam tanpa pembayaran awal.
	StartOpenSession(ctx context.Context, consoleID uuid.UUID, customerID *uuid.UUID, notes string, createdBy *uuid.UUID) (*entity.Session, error)
	// PauseSession / ResumeSession hanya berlaku untuk sesi tanpa jam.
	PauseSession(ctx context.Context, id uuid.UUID) (*entity.Session, error)
	ResumeSession(ctx context.Context, id uuid.UUID) (*entity.Session, error)
	// EndOpenSession mengakhiri sesi tanpa jam + mencatat pembayaran lunas
	// dalam satu transaksi.
	EndOpenSession(ctx context.Context, id uuid.UUID, cashReceived float64, paymentMethod string, createdBy *uuid.UUID) (*entity.Session, *entity.Payment, error)
	// AddSetupGrace menggeser start_time dan end_scheduled_at untuk memberi
	// waktu persiapan konsol di awal sesi, tanpa mengubah menit berbayar/harga.
	AddSetupGrace(ctx context.Context, id uuid.UUID, minutes int) (*entity.Session, error)
	// GetSetupGrace membaca pengaturan toleransi waktu persiapan di awal sesi.
	GetSetupGrace(ctx context.Context, consoleID uuid.UUID) (bool, int, error)
	Update(ctx context.Context, session *entity.Session) error
	UpdateStatus(ctx context.Context, id uuid.UUID, status entity.SessionStatus) error
	// Cancel membatalkan sesi. writeOff=false mempertahankan tagihan pending
	// sebagai piutang; writeOff=true menghapus tagihan (perilaku lama).
	Cancel(ctx context.Context, id uuid.UUID, writeOff bool) error
	Delete(ctx context.Context, id uuid.UUID) error
}
