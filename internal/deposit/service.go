// Package deposit mengelola setoran tunai kasir -> admin dan admin -> superadmin.
// Setoran rental dan makanan/minuman selalu terpisah pada level data.
package deposit

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"byone-arena/internal/domain/entity"
	"byone-arena/pkg/spname"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	TypeRental = "rental"
	TypeFood   = "food"

	LevelCashierAdmin = "cashier_admin"
	LevelAdminSuper   = "admin_superadmin"

	StatusPending   = "pending"
	StatusConfirmed = "confirmed"
	StatusRejected  = "rejected"

	SourceRentalPayment  = "rental_payment"
	SourceFoodOrder      = "food_order"
	SourceCashierDeposit = "cashier_deposit"
)

var (
	ErrNoCash                 = errors.New("tidak ada tunai yang perlu disetor pada periode ini")
	ErrInvalidType            = errors.New("jenis setoran tidak valid")
	ErrInvalidPeriod          = errors.New("periode setoran tidak valid")
	ErrPeriodAlreadyDeposited = errors.New("periode setoran sudah pernah disetor")
	ErrForbidden              = errors.New("tidak berhak melakukan aksi ini")
	ErrAlreadyProcessed       = errors.New("setoran sudah diproses")
	ErrTargetNotFound         = errors.New("tujuan setoran tidak ditemukan")
	ErrCashierPending         = errors.New("masih ada tunai kasir yang belum disetor atau belum dikonfirmasi")
)

// OutstandingError mengembalikan rincian tunai yang belum disetor saat logout.
type OutstandingError struct {
	Rental float64
	Food   float64
}

func (e *OutstandingError) Error() string {
	return fmt.Sprintf(
		"Setoran belum lengkap: rental Rp %.0f, makanan/minuman Rp %.0f. "+
			"Buat setoran ke admin terlebih dahulu sebelum logout.",
		e.Rental, e.Food)
}

// Summary ringkasan tunai untuk tab rental atau food.
type Summary struct {
	Type        string  `json:"type"`
	Start       string  `json:"start"`
	End         string  `json:"end"`
	CashRevenue float64 `json:"cashRevenue"`
	Outstanding float64 `json:"outstanding"`
	// OutstandingAll = seluruh tunai yang belum disetor (termasuk carry over
	// dari periode lama). Dipakai tombol "Setor Semua".
	OutstandingAll  float64          `json:"outstandingAll"`
	CarryOver       float64          `json:"carryOver"`
	PendingAmount   float64          `json:"pendingAmount"`
	ConfirmedAmount float64          `json:"confirmedAmount"`
	CanCreate       bool             `json:"canCreate"`
	Message         string           `json:"message"`
	Missing         []MissingCashier `json:"missing,omitempty"`
	TargetUserID    string           `json:"targetUserId,omitempty"`
	TargetName      string           `json:"targetName,omitempty"`
	TargetRole      string           `json:"targetRole,omitempty"`
	// LastConfirmedEnd = akhir periode setoran admin terakhir yang sudah
	// dikonfirmasi. Dipakai UI untuk mencegah memilih periode yang sudah
	// disetor.
	LastConfirmedEnd *time.Time `json:"lastConfirmedEnd,omitempty"`
}

// MissingCashier adalah sumber tunai kasir yang belum masuk setoran confirmed.
type MissingCashier struct {
	UserID string  `json:"userId" gorm:"column:user_id"`
	Name   string  `json:"name"   gorm:"column:name"`
	Date   string  `json:"date"   gorm:"column:date"`
	Amount float64 `json:"amount" gorm:"column:amount"`
}

// CreateInput input pembuatan setoran. Nominal selalu dihitung server.
type CreateInput struct {
	Actor entity.User
	Type  string
	Date  time.Time
	Start time.Time
	End   time.Time
	Notes string
	// All = setor seluruh tunai yang belum disetor, tanpa batas periode manual.
	All bool
}

// ListFilter filter daftar setoran.
type ListFilter struct {
	Type    string
	Status  string
	Page    int
	PerPage int
}

// Service mengelola setoran.
type Service struct {
	db *gorm.DB
}

func NewService(db *gorm.DB) *Service { return &Service{db: db} }

func jakarta() *time.Location {
	loc, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		return time.FixedZone("WIB", 7*60*60)
	}
	return loc
}

func dayStart(t time.Time) time.Time {
	t = t.In(jakarta())
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, jakarta())
}

func dayEnd(t time.Time) time.Time { return dayStart(t).Add(24 * time.Hour) }

func normalizeType(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value != TypeRental && value != TypeFood {
		return "", ErrInvalidType
	}
	return value, nil
}

func isCashierRole(role entity.UserRole) bool { return role == entity.UserRoleKasir }

type source struct {
	ID         uuid.UUID `gorm:"column:source_id"`
	Amount     float64   `gorm:"column:amount"`
	SourceType string    `gorm:"column:source_type"`
}

func sumSources(rows []source) float64 {
	var total float64
	for _, row := range rows {
		total += row.Amount
	}
	return total
}

func (s *Service) sources(ctx context.Context, db *gorm.DB, depositType string, ownerID *uuid.UUID, start, end time.Time, onlyUnallocated bool) ([]source, error) {
	var owner any
	if ownerID != nil {
		owner = *ownerID
	}
	var rows []source
	err := db.WithContext(ctx).Raw(
		fmt.Sprintf("SELECT * FROM %s(?, ?, ?, ?, ?)", spname.Ident("DepositSources")),
		depositType, owner, start, end, onlyUnallocated,
	).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []source{}
	}
	return rows, nil
}

func (s *Service) cashierSources(ctx context.Context, db *gorm.DB, depositType string, start, end time.Time, onlyUnallocated bool) ([]source, error) {
	var rows []source
	err := db.WithContext(ctx).Raw(
		fmt.Sprintf("SELECT * FROM %s(?, ?, ?, ?)", spname.Ident("DepositCashierSources")),
		depositType, start, end, onlyUnallocated,
	).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []source{}
	}
	return rows, nil
}

func (s *Service) lastConfirmedAdminDepositEnd(ctx context.Context, db *gorm.DB, adminID uuid.UUID, depositType string) *time.Time {
	var row struct {
		End *time.Time `gorm:"column:period_end"`
	}
	err := db.WithContext(ctx).Raw(
		"SELECT "+spname.Ident("DepositLastConfirmedEnd")+"(?, ?) AS period_end",
		adminID, depositType).Scan(&row).Error
	if err != nil {
		return nil
	}
	return row.End
}

func (s *Service) missingCashier(ctx context.Context, depositType string, start, end time.Time) ([]MissingCashier, error) {
	var rows []MissingCashier
	err := s.db.WithContext(ctx).Raw(
		fmt.Sprintf("SELECT * FROM %s(?, ?, ?)", spname.Ident("DepositMissingCashier")),
		depositType, start, end,
	).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []MissingCashier{}
	}
	return rows, nil
}

func (s *Service) targetUser(ctx context.Context, role string) (*entity.User, error) {
	var rows []struct {
		ID       uuid.UUID `gorm:"column:id"`
		FullName string    `gorm:"column:full_name"`
		Role     string    `gorm:"column:role"`
	}
	err := s.db.WithContext(ctx).Raw(
		"SELECT * FROM "+spname.Ident("DepositTargetUser")+"(?)", role).Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return nil, ErrTargetNotFound
	}
	return &entity.User{
		ID: rows[0].ID, FullName: rows[0].FullName,
		Role: entity.UserRole(rows[0].Role),
	}, nil
}

// Summary menghitung ringkasan setoran untuk satu jenis.
func (s *Service) Summary(ctx context.Context, actor entity.User, depositType string, start, end time.Time) (*Summary, error) {
	depositType, err := normalizeType(depositType)
	if err != nil {
		return nil, err
	}
	start, end = dayStart(start), dayEnd(end)
	if !end.After(start) {
		return nil, ErrInvalidPeriod
	}
	result := &Summary{
		Type:  depositType,
		Start: start.Format("2006-01-02"),
		End:   end.Add(-time.Nanosecond).Format("2006-01-02"),
	}

	var lastConfirmedEnd *time.Time
	if actor.Role == entity.UserRoleAdmin {
		lastConfirmedEnd = s.lastConfirmedAdminDepositEnd(ctx, s.db, actor.ID, depositType)
		result.LastConfirmedEnd = lastConfirmedEnd
	}

	own, err := s.sources(ctx, s.db, depositType, &actor.ID, start, end, false)
	if err != nil {
		return nil, err
	}
	result.CashRevenue = sumSources(own)

	// Admin/superadmin memakai angka tunai periode yang sama dengan Laporan
	// Setoran: seluruh tunai rental/food pada periode, bukan hanya milik
	// dirinya atau setoran yang sudah masuk. Kasir tetap melihat tunai miliknya.
	if actor.Role != entity.UserRoleKasir {
		allRows, err := s.sources(ctx, s.db, depositType, nil, start, end, false)
		if err != nil {
			return nil, err
		}
		result.CashRevenue = sumSources(allRows)
	}

	outstandingRows, err := s.sources(ctx, s.db, depositType, &actor.ID, time.Time{}, end, true)
	if err != nil {
		return nil, err
	}
	result.Outstanding = sumSources(outstandingRows)

	var amounts struct {
		Pending   float64 `gorm:"column:pending"`
		Confirmed float64 `gorm:"column:confirmed"`
	}
	_ = s.db.WithContext(ctx).Raw(
		"SELECT * FROM "+spname.Ident("DepositSummaryAmounts")+"(?, ?, ?, ?)",
		actor.ID, depositType, start, end).Scan(&amounts).Error
	result.PendingAmount = amounts.Pending
	result.ConfirmedAmount = amounts.Confirmed
	if actor.Role == entity.UserRoleKasir || actor.Role == entity.UserRoleAdmin {
		targetRole := "admin"
		if actor.Role == entity.UserRoleAdmin {
			targetRole = "superadmin"
		}
		if target, err := s.targetUser(ctx, targetRole); err == nil {
			result.TargetUserID = target.ID.String()
			result.TargetName = target.FullName
			result.TargetRole = string(target.Role)
		}
	}

	// Superadmin adalah level tertinggi: tidak pernah membuat setoran.
	// Halaman Setoran hanya menampilkan setoran masuk dari admin untuk
	// dikonfirmasi.
	if actor.Role == entity.UserRoleSuperAdmin {
		var incoming struct {
			Pending   float64 `gorm:"column:pending"`
			Confirmed float64 `gorm:"column:confirmed"`
		}
		_ = s.db.WithContext(ctx).Raw(
			"SELECT * FROM "+spname.Ident("DepositIncomingAmounts")+"(?, ?, ?, ?)",
			actor.ID, depositType, start, end).Scan(&incoming).Error
		result.PendingAmount = incoming.Pending
		result.ConfirmedAmount = incoming.Confirmed
		result.Outstanding = 0
		result.CanCreate = false
		result.Message = ""
		if incoming.Pending > 0 {
			result.Message = "Ada setoran yang menunggu konfirmasi Anda."
		}
		return result, nil
	}

	if actor.Role == entity.UserRoleAdmin {
		// Outstanding periode ini + saldo lama sebelum periode.
		ownOutstanding, err := s.sources(ctx, s.db, depositType, &actor.ID, start, end, true)
		if err != nil {
			return nil, err
		}
		ownCarry, err := s.sources(ctx, s.db, depositType, &actor.ID, time.Time{}, start, true)
		if err != nil {
			return nil, err
		}
		cashierOutstanding, err := s.cashierSources(ctx, s.db, depositType, start, end, true)
		if err != nil {
			return nil, err
		}
		cashierCarry, err := s.cashierSources(ctx, s.db, depositType, time.Time{}, start, true)
		if err != nil {
			return nil, err
		}
		result.Outstanding = sumSources(ownOutstanding) + sumSources(cashierOutstanding)
		result.CarryOver = sumSources(ownCarry) + sumSources(cashierCarry)
		// Total seluruh tunai yang belum disetor, termasuk carry over.
		allOwn, err := s.sources(ctx, s.db, depositType, &actor.ID, time.Time{}, end, true)
		if err != nil {
			return nil, err
		}
		allCashier, err := s.cashierSources(ctx, s.db, depositType, time.Time{}, end, true)
		if err != nil {
			return nil, err
		}
		result.OutstandingAll = sumSources(allOwn) + sumSources(allCashier)
		missing, err := s.missingCashier(ctx, depositType, time.Time{}, end)
		if err != nil {
			return nil, err
		}
		result.Missing = missing
		if len(missing) > 0 {
			result.CanCreate = false
			result.Message = "Masih ada tunai kasir yang belum disetor atau belum dikonfirmasi. Selesaikan setoran harian kasir terlebih dahulu."
		} else {
			result.CanCreate = result.OutstandingAll > 0
			if !result.CanCreate {
				if result.PendingAmount > 0 {
					result.Message = "Setoran sudah dibuat dan menunggu konfirmasi superadmin."
				} else {
					result.Message = "Tidak ada tunai yang perlu disetor."
				}
			}
		}
		// Pesan bantu bila periode manual yang dipilih sudah pernah disetor.
		if lastConfirmedEnd != nil && !end.After(*lastConfirmedEnd) {
			result.Message = "Periode ini sudah disetor sampai " +
				lastConfirmedEnd.In(jakarta()).Format("02 Jan 2006 15:04") +
				". Gunakan tombol Setor Semua atau pilih tanggal akhir hari ini."
		}
	} else if isCashierRole(actor.Role) {
		result.CanCreate = result.Outstanding > 0
		if !result.CanCreate {
			if result.PendingAmount > 0 {
				result.Message = "Setoran sudah dibuat dan menunggu konfirmasi admin."
			} else {
				result.Message = "Tidak ada tunai yang perlu disetor."
			}
		}
	}
	return result, nil
}

// Create membuat setoran. Nominal dan item sumber ditentukan server.
func (s *Service) Create(ctx context.Context, in CreateInput) (*entity.CashDeposit, error) {
	depositType, err := normalizeType(in.Type)
	if err != nil {
		return nil, err
	}
	if !isCashierRole(in.Actor.Role) && in.Actor.Role != entity.UserRoleAdmin {
		return nil, ErrForbidden
	}

	var deposit *entity.CashDeposit
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		start, end := dayStart(in.Date), dayEnd(in.Date)
		level := LevelCashierAdmin
		targetRole := "admin"
		queryStart := start
		if in.Actor.Role == entity.UserRoleAdmin {
			level = LevelAdminSuper
			targetRole = "superadmin"
			start = dayStart(in.Start)
			end = dayEnd(in.End)
			if in.All {
				// Mode "Setor Semua": abaikan periode manual, ambil seluruh
				// tunai yang belum disetor sampai waktu sekarang.
				end = now
				queryStart = time.Time{}
				if prev := s.lastConfirmedAdminDepositEnd(ctx, tx, in.Actor.ID, depositType); prev != nil && prev.Before(now) {
					start = *prev
				} else {
					start = dayStart(now)
				}
			} else {
				// Jika tanggal akhir adalah hari ini, cutoff tepat pada waktu
				// setoran. Transaksi setelah setoran masuk periode berikutnya.
				if !dayStart(in.End).Before(dayStart(now)) {
					end = now
				}
				queryStart = start
				// Periode menyambung dari setoran admin terakhir yang confirmed.
				if prev := s.lastConfirmedAdminDepositEnd(ctx, tx, in.Actor.ID, depositType); prev != nil {
					p := *prev
					if !p.Before(end) {
						return fmt.Errorf("%w: sudah disetor sampai %s",
							ErrPeriodAlreadyDeposited,
							p.In(jakarta()).Format("02 Jan 2006 15:04"))
					}
					if p.After(start) {
						start = p
					}
					queryStart = start
				}
				if !end.After(start) {
					return ErrInvalidPeriod
				}
			}
		}
		target, err := s.targetUser(ctx, targetRole)
		if err != nil {
			return err
		}

		var rows []source
		if level == LevelCashierAdmin {
			rows, err = s.sources(ctx, tx, depositType, &in.Actor.ID, time.Time{}, end, true)
			if err != nil {
				return err
			}
		} else {
			// Tunai admin pada rentang periode yang belum disetor. Mode All
			// memakai queryStart nol agar carry over lama ikut tersetor.
			own, err := s.sources(ctx, tx, depositType, &in.Actor.ID, queryStart, end, true)
			if err != nil {
				return err
			}
			rows = append(rows, own...)
			cashier, err := s.cashierSources(ctx, tx, depositType, queryStart, end, true)
			if err != nil {
				return err
			}
			rows = append(rows, cashier...)
			missing, err := s.missingCashier(ctx, depositType, queryStart, end)
			if err != nil {
				return err
			}
			if len(missing) > 0 {
				return ErrCashierPending
			}
		}
		if len(rows) == 0 {
			return ErrNoCash
		}

		date := dayStart(in.Date)
		var obligation *time.Time
		if level == LevelCashierAdmin {
			obligation = &date
		}
		deposit = &entity.CashDeposit{
			ID:             uuid.New(),
			DepositCode:    "DEP-" + now.Format("20060102") + "-" + strings.ToUpper(uuid.NewString()[:6]),
			DepositType:    depositType,
			Level:          level,
			FromUserID:     in.Actor.ID,
			FromRole:       string(in.Actor.Role),
			ToUserID:       target.ID,
			ToRole:         string(target.Role),
			ObligationDate: obligation,
			PeriodStart:    start,
			PeriodEnd:      end,
			SystemAmount:   sumSources(rows),
			Status:         StatusPending,
			Notes:          strings.TrimSpace(in.Notes),
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := tx.Create(deposit).Error; err != nil {
			return err
		}

		items := make([]entity.CashDepositItem, 0, len(rows))
		for _, row := range rows {
			items = append(items, entity.CashDepositItem{
				ID: uuid.New(), DepositID: deposit.ID, SourceType: row.SourceType,
				SourceID: row.ID, Amount: row.Amount, CreatedAt: now,
			})
		}
		if err := tx.Create(&items).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) || strings.Contains(strings.ToLower(err.Error()), "duplicate") {
			return nil, errors.New("sebagian transaksi sudah masuk setoran lain. Muat ulang halaman lalu coba lagi")
		}
		return nil, err
	}
	return deposit, nil
}

// Confirm mengonfirmasi setoran sesuai level.
func (s *Service) Confirm(ctx context.Context, actor entity.User, depositID uuid.UUID) (*entity.CashDeposit, error) {
	return s.setStatus(ctx, actor, depositID, StatusConfirmed, "")
}

// Reject menolak setoran dan membebaskan sumbernya.
func (s *Service) Reject(ctx context.Context, actor entity.User, depositID uuid.UUID, reason string) (*entity.CashDeposit, error) {
	return s.setStatus(ctx, actor, depositID, StatusRejected, reason)
}

func (s *Service) setStatus(ctx context.Context, actor entity.User, depositID uuid.UUID, status, reason string) (*entity.CashDeposit, error) {
	var result entity.CashDeposit
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&result, "id = ?", depositID).Error; err != nil {
			return err
		}
		if result.Status != StatusPending {
			return ErrAlreadyProcessed
		}
		if result.Level == LevelCashierAdmin {
			if actor.Role != entity.UserRoleAdmin && actor.Role != entity.UserRoleSuperAdmin {
				return ErrForbidden
			}
		} else if actor.Role != entity.UserRoleSuperAdmin {
			return ErrForbidden
		}
		if result.FromUserID == actor.ID {
			return ErrForbidden
		}
		now := time.Now()
		updates := map[string]any{"status": status, "updated_at": now}
		if status == StatusConfirmed {
			updates["confirmed_by"] = actor.ID
			updates["confirmed_at"] = now
		} else {
			updates["rejected_reason"] = strings.TrimSpace(reason)
			if err := tx.Where("deposit_id = ?", result.ID).Delete(&entity.CashDepositItem{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&entity.CashDeposit{}).Where("id = ?", result.ID).Updates(updates).Error; err != nil {
			return err
		}
		return tx.First(&result, "id = ?", result.ID).Error
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// List daftar setoran sesuai role.
func (s *Service) List(ctx context.Context, actor entity.User, filter ListFilter) ([]entity.CashDeposit, int, error) {
	if filter.PerPage <= 0 || filter.PerPage > 100 {
		filter.PerPage = 50
	}
	if filter.Page <= 0 {
		filter.Page = 1
	}
	if filter.Type != "" {
		depositType, err := normalizeType(filter.Type)
		if err != nil {
			return nil, 0, err
		}
		filter.Type = depositType
	}
	if filter.Status != "" &&
		filter.Status != StatusPending && filter.Status != StatusConfirmed && filter.Status != StatusRejected {
		return nil, 0, errors.New("status setoran tidak valid")
	}

	var rows []entity.CashDeposit
	err := s.db.WithContext(ctx).Raw(
		"SELECT * FROM "+spname.Ident("DepositList")+"(?, ?, ?, ?, ?, ?)",
		actor.ID, string(actor.Role), filter.Type, filter.Status,
		filter.PerPage, (filter.Page-1)*filter.PerPage,
	).Scan(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	if rows == nil {
		rows = []entity.CashDeposit{}
		total := 0
		return rows, total, nil
	}
	total := int(rows[0].TotalCount)
	return rows, total, nil
}

// CheckCashierLogout menolak logout kasir selama masih ada tunai belum disetor.
func (s *Service) CheckCashierLogout(ctx context.Context, user entity.User) error {
	if user.Role != entity.UserRoleKasir {
		return nil
	}
	now := time.Now()
	rows, err := s.sources(ctx, s.db, TypeRental, &user.ID, time.Time{}, now.Add(time.Minute), true)
	if err != nil {
		return err
	}
	rental := sumSources(rows)
	rows, err = s.sources(ctx, s.db, TypeFood, &user.ID, time.Time{}, now.Add(time.Minute), true)
	if err != nil {
		return err
	}
	food := sumSources(rows)
	if rental > 0 || food > 0 {
		return &OutstandingError{Rental: rental, Food: food}
	}
	return nil
}
