package usecase

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"

	"byone-arena/internal/domain/entity"
	"byone-arena/internal/domain/repository"

	"github.com/google/uuid"
)

// RentalPackageUseCase — logika bisnis paket rental.
type RentalPackageUseCase interface {
	List(ctx context.Context) ([]*entity.RentalPackage, error)
	Save(ctx context.Context, req *SaveRentalPackageRequest) (*entity.RentalPackage, error)
	Delete(ctx context.Context, id uuid.UUID) error
	StartWithPackage(ctx context.Context, req *StartWithPackageRequest) (*StartSessionResponse, error)
}

// SaveRentalPackageRequest payload simpan paket.
type SaveRentalPackageRequest struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"      validate:"required,min=2,max=150"`
	StartTime   string    `json:"startTime" validate:"required"` // "HH:MM"
	EndTime     string    `json:"endTime"   validate:"required"` // "HH:MM"
	Price       float64   `json:"price"     validate:"required,gte=0"`
	Description string    `json:"description"`
	IsActive    *bool     `json:"isActive"`
	// DaysOfWeek format DOW PostgreSQL: 0=Minggu .. 6=Sabtu, dipisah koma.
	// Kosong = default 0,6 (Sabtu/Minggu) untuk kompatibilitas paket lama.
	DaysOfWeek string                   `json:"daysOfWeek"`
	Items      []RentalPackageItemInput `json:"items"`
}

// RentalPackageItemInput payload satu baris item bundling.
type RentalPackageItemInput struct {
	MenuItemID uuid.UUID `json:"menuItemId" validate:"required"`
	Quantity   int       `json:"quantity"   validate:"required,min=1"`
}

// StartWithPackageRequest payload memulai sesi dengan paket.
type StartWithPackageRequest struct {
	ConsoleID    uuid.UUID  `json:"consoleId"    validate:"required"`
	CustomerID   *uuid.UUID `json:"customerId"`
	PackageID    uuid.UUID  `json:"packageId"    validate:"required"`
	CashReceived float64    `json:"cashReceived" validate:"omitempty,min=0"`
	Notes        string     `json:"notes"`
	CreatedBy    *uuid.UUID `json:"-"`
}

type rentalPackageUseCase struct {
	repo        repository.RentalPackageRepository
	sessionRepo repository.SessionRepository
}

// NewRentalPackageUseCase membuat instance baru RentalPackageUseCase
func NewRentalPackageUseCase(repo repository.RentalPackageRepository, sessionRepo repository.SessionRepository) RentalPackageUseCase {
	return &rentalPackageUseCase{repo: repo, sessionRepo: sessionRepo}
}

func (uc *rentalPackageUseCase) List(ctx context.Context) ([]*entity.RentalPackage, error) {
	return uc.repo.List(ctx, false)
}

func (uc *rentalPackageUseCase) Save(ctx context.Context, req *SaveRentalPackageRequest) (*entity.RentalPackage, error) {
	if req.StartTime == "" || req.EndTime == "" {
		return nil, errors.New("jam mulai dan selesai wajib diisi")
	}
	days, err := normalizePackageDays(req.DaysOfWeek)
	if err != nil {
		return nil, err
	}
	active := true
	if req.IsActive != nil {
		active = *req.IsActive
	}
	repoItems := make([]repository.RentalPackageItemInput, 0, len(req.Items))
	for _, it := range req.Items {
		repoItems = append(repoItems, repository.RentalPackageItemInput{
			MenuItemID: it.MenuItemID,
			Quantity:   it.Quantity,
		})
	}
	id, err := uc.repo.Save(ctx, &entity.RentalPackage{
		ID:          req.ID,
		Name:        req.Name,
		StartTime:   req.StartTime,
		EndTime:     req.EndTime,
		Price:       req.Price,
		Description: req.Description,
		IsActive:    active,
		DaysOfWeek:  days,
	}, repoItems)
	if err != nil {
		return nil, err
	}
	list, err := uc.repo.List(ctx, true)
	if err != nil {
		return nil, err
	}
	for _, p := range list {
		if p.ID == id {
			return p, nil
		}
	}
	return nil, errors.New("paket tersimpan tetapi tidak ditemukan kembali")
}

func (uc *rentalPackageUseCase) Delete(ctx context.Context, id uuid.UUID) error {
	return uc.repo.Delete(ctx, id)
}

// normalizePackageDays membersihkan, memvalidasi, dan mengurutkan hari aktif
// paket. Kosong = default 0,6 (Sabtu/Minggu) agar paket lama tetap sama.
func normalizePackageDays(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		s = "0,6"
	}
	if err := validateDaysOfWeek(s); err != nil {
		return "", err
	}
	seen := make(map[int]struct{})
	for _, part := range strings.Split(s, ",") {
		d, _ := strconv.Atoi(strings.TrimSpace(part))
		seen[d] = struct{}{}
	}
	days := make([]int, 0, len(seen))
	for d := range seen {
		days = append(days, d)
	}
	sort.Ints(days)
	out := make([]string, 0, len(days))
	for _, d := range days {
		out = append(out, strconv.Itoa(d))
	}
	return strings.Join(out, ","), nil
}

func (uc *rentalPackageUseCase) StartWithPackage(ctx context.Context, req *StartWithPackageRequest) (*StartSessionResponse, error) {
	session, payment, err := uc.repo.StartSessionWithPackage(
		ctx, req.ConsoleID, req.CustomerID, req.PackageID, req.CashReceived, req.Notes, req.CreatedBy)
	if err != nil {
		return nil, err
	}

	// Waktu persiapan konsol gratis, sama seperti sesi per jam. Bisa
	// dimatikan/diatur admin lewat pengaturan toleransi awal sesi.
	if enabled, minutes, cfgErr := uc.sessionRepo.GetSetupGrace(ctx); cfgErr == nil && enabled && minutes > 0 {
		if updated, graceErr := uc.sessionRepo.AddSetupGrace(ctx, session.ID, minutes); graceErr == nil && updated != nil {
			session = updated
		}
	}
	return &StartSessionResponse{Session: session, Payment: payment}, nil
}
