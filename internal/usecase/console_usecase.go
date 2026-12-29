package usecase

import (
	"context"
	"errors"
	"time"

	"byone-arena/internal/domain/entity"
	"byone-arena/internal/domain/repository"

	"github.com/google/uuid"
)

// ConsoleUseCase mendefinisikan logika bisnis untuk manajemen konsol
type ConsoleUseCase interface {
	GetAllConsoles(ctx context.Context) ([]*entity.Console, error)
	GetConsoleByID(ctx context.Context, id uuid.UUID) (*entity.Console, error)
	GetAvailableConsoles(ctx context.Context) ([]*entity.Console, error)
	GetConsoleOverview(ctx context.Context) ([]*ConsoleOverviewItem, error)
	CreateConsole(ctx context.Context, req *CreateConsoleRequest) (*entity.Console, error)
	UpdateConsole(ctx context.Context, id uuid.UUID, req *UpdateConsoleRequest) (*entity.Console, error)
	DeleteConsole(ctx context.Context, id uuid.UUID) error
}

// ConsoleOverviewItem adalah data konsol lengkap dengan sesi aktif yang sedang berjalan
type ConsoleOverviewItem struct {
	entity.Console
	ActiveSession *ActiveSessionInfo `json:"activeSession"`
}

// ActiveSessionInfo ringkasan sesi aktif untuk tampilan dashboard
type ActiveSessionInfo struct {
	ID                    uuid.UUID  `json:"id"`
	CustomerID            *uuid.UUID `json:"customerId"`
	CustomerName          string     `json:"customerName"`
	IsMember              bool       `json:"isMember"`
	IsPackage             bool       `json:"isPackage"`
	ExtraStickCount       int        `json:"extraStickCount"`
	StartTime             time.Time  `json:"startTime"`
	BookedDurationMinutes int        `json:"bookedDurationMinutes"`
	PaidDurationMinutes   int        `json:"paidDurationMinutes"`
	PromoBonusMinutes     int        `json:"promoBonusMinutes"`
	PromoApplyCount       int        `json:"promoApplyCount"`
	PromoAppliedAt        *time.Time `json:"promoAppliedAt,omitempty"`
	EndScheduledAt        *time.Time `json:"endScheduledAt"`
	RemainingMinutes      int        `json:"remainingMinutes"` // -1 = open-ended
	RemainingSeconds      int        `json:"remainingSeconds"` // -1 = open-ended (presisi detik, untuk countdown client)
	IsOpenEnded           bool       `json:"isOpenEnded"`
	PausedAt              *time.Time `json:"pausedAt,omitempty"`
	PausedSeconds         int        `json:"pausedSeconds"`
	Notes                 string     `json:"notes,omitempty"`
}

type consoleUseCase struct {
	consoleRepo repository.ConsoleRepository
	sessionRepo repository.SessionRepository
}

// NewConsoleUseCase membuat instance baru ConsoleUseCase
func NewConsoleUseCase(consoleRepo repository.ConsoleRepository, sessionRepo repository.SessionRepository) ConsoleUseCase {
	return &consoleUseCase{consoleRepo: consoleRepo, sessionRepo: sessionRepo}
}

// CreateConsoleRequest payload untuk membuat konsol / TV Android baru
type CreateConsoleRequest struct {
	// Nama tampilan konsol, contoh: "TV 01"
	Name string `json:"name"         validate:"required,min=2,max=100"                       example:"TV 01"`
	// Tipe konsol: PS3, PS4, PS5, AndroidTV, Switch, atau lainnya
	ConsoleType entity.ConsoleType `json:"consoleType"  validate:"required,min=2,max=50"                       example:"Switch"`
	// Alamat IP TV Android (wajib untuk AndroidTV)
	IPAddress    *string `json:"ipAddress"    validate:"omitempty,max=50"                           example:"192.168.1.101"`
	ADBPort      int     `json:"adbPort"                                                           example:"5555"`
	MACAddress   *string `json:"macAddress"   validate:"omitempty,max=20"                          example:"AA:BB:CC:DD:EE:FF"`
	PricePerHour float64 `json:"pricePerHour" validate:"required,gt=0"                              example:"9000"`
	DailyPrice   float64 `json:"dailyPrice"   validate:"omitempty,gte=0"                            example:"50000"`
	// IncludedSticks = stik bawaan (default 2 bila dikosongkan).
	IncludedSticks int `json:"includedSticks" validate:"omitempty,gte=0" example:"2"`
	// PricingTiers — tarif bertingkat opsional. Kosong = pakai pricePerHour flat.
	// Contoh: jam pertama 9000/jam, jam berikutnya 8000/jam
	PricingTiers entity.PricingTierList `json:"pricingTiers"  example:"[{\"startMinute\":0,\"endMinute\":60,\"price\":9000},{\"startMinute\":60,\"endMinute\":null,\"price\":8000}]"`
	Description  string                 `json:"description"       example:"TV 43 inch ruang A"`
	// SetupGraceMode: inherit|enabled|disabled (kosong = inherit).
	SetupGraceMode    string `json:"setupGraceMode" validate:"omitempty,oneof=inherit enabled disabled"`
	SetupGraceMinutes int    `json:"setupGraceMinutes" validate:"omitempty,gte=0,lte=5"`
}

// UpdateConsoleRequest payload untuk memperbarui data konsol
type UpdateConsoleRequest struct {
	Name           string                  `json:"name"         validate:"omitempty,min=2,max=100"                       example:"TV 01"`
	ConsoleType    entity.ConsoleType      `json:"consoleType"  validate:"omitempty,min=2,max=50"                       example:"Switch"`
	IPAddress      *string                 `json:"ipAddress"    validate:"omitempty,max=50"                           example:"192.168.1.101"`
	ADBPort        *int                    `json:"adbPort"`
	MACAddress     *string                 `json:"macAddress"   validate:"omitempty,max=20"`
	Status         entity.ConsoleStatus    `json:"status"       validate:"omitempty,oneof=available in_use maintenance" example:"available"`
	ScreenStatus   *entity.ScreenStatus    `json:"screenStatus" validate:"omitempty,oneof=on off screensaver"`
	PricePerHour   float64                 `json:"pricePerHour" validate:"omitempty,gt=0"                              example:"9000"`
	DailyPrice     *float64                `json:"dailyPrice"                                                         example:"50000"`
	IncludedSticks *int                    `json:"includedSticks"  validate:"omitempty,gte=0" example:"2"`
	PricingTiers   *entity.PricingTierList `json:"pricingTiers"  example:"[{\"startMinute\":0,\"endMinute\":60,\"price\":9000},{\"startMinute\":60,\"endMinute\":null,\"price\":8000}]"`
	Description    string                  `json:"description"`
	// SetupGraceMode: inherit|enabled|disabled (kosong = jangan ubah).
	SetupGraceMode    string `json:"setupGraceMode" validate:"omitempty,oneof=inherit enabled disabled"`
	SetupGraceMinutes int    `json:"setupGraceMinutes" validate:"omitempty,gte=0,lte=5"`
}

func (uc *consoleUseCase) GetAllConsoles(ctx context.Context) ([]*entity.Console, error) {
	return uc.consoleRepo.FindAll(ctx)
}

func (uc *consoleUseCase) GetConsoleByID(ctx context.Context, id uuid.UUID) (*entity.Console, error) {
	console, err := uc.consoleRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if console == nil {
		return nil, errors.New("konsol tidak ditemukan")
	}
	return console, nil
}

func (uc *consoleUseCase) GetAvailableConsoles(ctx context.Context) ([]*entity.Console, error) {
	return uc.consoleRepo.FindByStatus(ctx, entity.ConsoleStatusAvailable)
}

// GetConsoleOverview mengembalikan semua konsol beserta sesi aktif masing-masing.
// Melakukan 2 query: satu untuk semua konsol, satu untuk semua sesi aktif, lalu digabung di memory.
func (uc *consoleUseCase) GetConsoleOverview(ctx context.Context) ([]*ConsoleOverviewItem, error) {
	consoles, err := uc.consoleRepo.FindAll(ctx)
	if err != nil {
		return nil, err
	}

	activeSessions, err := uc.sessionRepo.FindActiveSession(ctx)
	if err != nil {
		return nil, err
	}

	// Build map consoleID → active session
	activeMap := make(map[uuid.UUID]*entity.Session, len(activeSessions))
	for _, s := range activeSessions {
		activeMap[s.ConsoleID] = s
	}

	items := make([]*ConsoleOverviewItem, 0, len(consoles))
	for _, c := range consoles {
		item := &ConsoleOverviewItem{Console: *c}
		if s, ok := activeMap[c.ID]; ok {
			info := &ActiveSessionInfo{
				ID:                    s.ID,
				CustomerID:            s.CustomerID,
				StartTime:             s.StartTime,
				BookedDurationMinutes: s.BookedDurationMinutes,
				PaidDurationMinutes:   s.PaidDurationMinutes,
				PromoBonusMinutes:     s.PromoBonusMinutes,
				PromoApplyCount:       s.PromoApplyCount,
				PromoAppliedAt:        s.PromoAppliedAt,
				EndScheduledAt:        s.EndScheduledAt,
				RemainingMinutes:      s.RemainingMinutes(),
				RemainingSeconds:      s.RemainingSeconds(),
				IsOpenEnded:           s.IsOpenEnded,
				PausedAt:              s.PausedAt,
				PausedSeconds:         s.PausedSeconds,
				Notes:                 s.Notes,
				ExtraStickCount:       s.ExtraStickCount,
			}
			if s.Customer != nil {
				info.CustomerName = s.Customer.Name
				info.IsMember = s.Customer.IsMember
			}
			info.IsPackage = s.IsPackage
			item.ActiveSession = info
		}
		items = append(items, item)
	}
	return items, nil
}

func applySetupGraceOverride(console *entity.Console, mode string, minutes int) {
	switch mode {
	case "inherit":
		console.SetupGraceEnabled = nil
		console.SetupGraceMinutes = nil
	case "enabled":
		enabled := true
		if minutes < 0 {
			minutes = 0
		}
		if minutes > 5 {
			minutes = 5
		}
		console.SetupGraceEnabled = &enabled
		console.SetupGraceMinutes = &minutes
	case "disabled":
		enabled := false
		console.SetupGraceEnabled = &enabled
		console.SetupGraceMinutes = nil
	}
}

func (uc *consoleUseCase) CreateConsole(ctx context.Context, req *CreateConsoleRequest) (*entity.Console, error) {
	if err := req.PricingTiers.Validate(); err != nil {
		return nil, err
	}

	now := time.Now()
	console := &entity.Console{
		ID:             uuid.New(),
		Name:           req.Name,
		ConsoleType:    req.ConsoleType,
		IPAddress:      req.IPAddress,
		ADBPort:        req.ADBPort,
		MACAddress:     req.MACAddress,
		Status:         entity.ConsoleStatusAvailable,
		ScreenStatus:   entity.ScreenStatusOff,
		PricePerHour:   req.PricePerHour,
		DailyPrice:     req.DailyPrice,
		IncludedSticks: 2,
		PricingTiers:   req.PricingTiers,
		Description:    req.Description,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if req.IncludedSticks > 0 {
		console.IncludedSticks = req.IncludedSticks
	}
	if req.SetupGraceMode == "" {
		req.SetupGraceMode = "inherit"
	}
	applySetupGraceOverride(console, req.SetupGraceMode, req.SetupGraceMinutes)

	if err := uc.consoleRepo.Create(ctx, console); err != nil {
		return nil, err
	}
	return console, nil
}

func (uc *consoleUseCase) UpdateConsole(ctx context.Context, id uuid.UUID, req *UpdateConsoleRequest) (*entity.Console, error) {
	console, err := uc.consoleRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if console == nil {
		return nil, errors.New("konsol tidak ditemukan")
	}

	if req.Name != "" {
		console.Name = req.Name
	}
	if req.ConsoleType != "" {
		console.ConsoleType = req.ConsoleType
	}
	if req.IPAddress != nil {
		console.IPAddress = req.IPAddress
	}
	if req.ADBPort != nil {
		console.ADBPort = *req.ADBPort
	}
	if req.MACAddress != nil {
		console.MACAddress = req.MACAddress
	}
	if req.Status != "" {
		console.Status = req.Status
	}
	if req.ScreenStatus != nil {
		console.ScreenStatus = *req.ScreenStatus
	}
	if req.PricePerHour > 0 {
		console.PricePerHour = req.PricePerHour
	}
	if req.DailyPrice != nil {
		console.DailyPrice = *req.DailyPrice
	}
	if req.IncludedSticks != nil {
		console.IncludedSticks = *req.IncludedSticks
	}
	if req.PricingTiers != nil {
		if err := req.PricingTiers.Validate(); err != nil {
			return nil, err
		}
		console.PricingTiers = *req.PricingTiers
	}
	if req.Description != "" {
		console.Description = req.Description
	}
	if req.SetupGraceMode != "" {
		applySetupGraceOverride(console, req.SetupGraceMode, req.SetupGraceMinutes)
	}
	console.UpdatedAt = time.Now()

	if err := uc.consoleRepo.Update(ctx, console); err != nil {
		return nil, err
	}
	return console, nil
}

func (uc *consoleUseCase) DeleteConsole(ctx context.Context, id uuid.UUID) error {
	console, err := uc.consoleRepo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if console == nil {
		return errors.New("konsol tidak ditemukan")
	}
	if console.Status == entity.ConsoleStatusInUse {
		return errors.New("tidak dapat menghapus konsol yang sedang digunakan")
	}
	return uc.consoleRepo.Delete(ctx, id)
}
