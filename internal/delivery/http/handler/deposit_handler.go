package handler

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"byone-arena/internal/deposit"
	"byone-arena/internal/domain/entity"
	"byone-arena/pkg/audit"
	"byone-arena/pkg/response"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// DepositHandler menangani setoran tunai.
type DepositHandler struct {
	svc *deposit.Service
	db  *gorm.DB
}

func NewDepositHandler(svc *deposit.Service, db *gorm.DB) *DepositHandler {
	return &DepositHandler{svc: svc, db: db}
}

func currentUser(c *fiber.Ctx) (entity.User, error) {
	uid, ok := c.Locals("userID").(uuid.UUID)
	if !ok {
		return entity.User{}, errors.New("tidak terautentikasi")
	}
	var role entity.UserRole
	switch value := c.Locals("role").(type) {
	case entity.UserRole:
		role = value
	case string:
		role = entity.UserRole(value)
	default:
		return entity.User{}, errors.New("role tidak valid")
	}
	return entity.User{ID: uid, Role: role}, nil
}

func parseDepositDate(value string, fallback time.Time) time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	loc, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		loc = time.FixedZone("WIB", 7*60*60)
	}
	t, err := time.ParseInLocation("2006-01-02", value, loc)
	if err != nil {
		return fallback
	}
	return t
}

func depositError(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, deposit.ErrForbidden):
		return response.Forbidden(c, err.Error())
	case errors.Is(err, deposit.ErrAlreadyProcessed):
		return response.Conflict(c, err.Error())
	case errors.Is(err, deposit.ErrCashierPending):
		return response.ConflictCode(c, "cashier_deposit_pending", err.Error())
	case errors.Is(err, deposit.ErrNoCash), errors.Is(err, deposit.ErrInvalidType),
		errors.Is(err, deposit.ErrInvalidPeriod), errors.Is(err, deposit.ErrTargetNotFound),
		errors.Is(err, deposit.ErrPeriodAlreadyDeposited):
		return response.BadRequest(c, err.Error())
	case errors.Is(err, gorm.ErrRecordNotFound):
		return response.NotFound(c, "Setoran tidak ditemukan")
	default:
		return response.InternalServerError(c, err.Error())
	}
}

// Summary GET /api/v1/deposits/summary?type=&date=&start=&end=
func (h *DepositHandler) Summary(c *fiber.Ctx) error {
	actor, err := currentUser(c)
	if err != nil {
		return response.Unauthorized(c, err.Error())
	}
	depositType := c.Query("type", deposit.TypeRental)
	now := time.Now()
	date := parseDepositDate(c.Query("date"), now)
	start := parseDepositDate(c.Query("start"), date)
	end := parseDepositDate(c.Query("end"), start)
	if actor.Role == entity.UserRoleKasir {
		start, end = date, date
	}
	summary, err := h.svc.Summary(c.Context(), actor, depositType, start, end)
	if err != nil {
		return depositError(c, err)
	}
	return response.OK(c, "Ringkasan setoran", summary)
}

// List GET /api/v1/deposits
func (h *DepositHandler) List(c *fiber.Ctx) error {
	actor, err := currentUser(c)
	if err != nil {
		return response.Unauthorized(c, err.Error())
	}
	page, _ := strconv.Atoi(c.Query("page", "1"))
	perPage, _ := strconv.Atoi(c.Query("perPage", "50"))
	rows, total, err := h.svc.List(c.Context(), actor, deposit.ListFilter{
		Type: c.Query("type"), Status: c.Query("status"), Page: page, PerPage: perPage,
	})
	if err != nil {
		return depositError(c, err)
	}
	return response.OK(c, "Daftar setoran", fiber.Map{
		"items": rows, "page": page, "perPage": perPage, "total": total,
	})
}

type createDepositRequest struct {
	Type  string `json:"type"`
	Date  string `json:"date"`
	Start string `json:"start"`
	End   string `json:"end"`
	Notes string `json:"notes"`
	// All = setor semua tunai yang belum disetor (admin -> superadmin).
	All bool `json:"all"`
}

// Create POST /api/v1/deposits
func (h *DepositHandler) Create(c *fiber.Ctx) error {
	actor, err := currentUser(c)
	if err != nil {
		return response.Unauthorized(c, err.Error())
	}
	req := new(createDepositRequest)
	if err := c.BodyParser(req); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	now := time.Now()
	date := parseDepositDate(req.Date, now)
	start := parseDepositDate(req.Start, date)
	end := parseDepositDate(req.End, start)
	depositRow, err := h.svc.Create(c.Context(), deposit.CreateInput{
		Actor: actor, Type: req.Type, Date: date, Start: start, End: end,
		Notes: req.Notes, All: req.All,
	})
	if err != nil {
		return depositError(c, err)
	}
	audit.Log(h.db, c, "deposit.create", "cash_deposit", &depositRow.ID, map[string]any{
		"code": depositRow.DepositCode, "type": depositRow.DepositType,
		"amount": depositRow.SystemAmount, "level": depositRow.Level,
	})
	return response.Created(c, "Setoran berhasil dibuat, menunggu konfirmasi", depositRow)
}

// Confirm POST /api/v1/deposits/:id/confirm
func (h *DepositHandler) Confirm(c *fiber.Ctx) error {
	return h.setStatus(c, deposit.StatusConfirmed)
}

// Reject POST /api/v1/deposits/:id/reject
func (h *DepositHandler) Reject(c *fiber.Ctx) error {
	return h.setStatus(c, deposit.StatusRejected)
}

func (h *DepositHandler) setStatus(c *fiber.Ctx, status string) error {
	actor, err := currentUser(c)
	if err != nil {
		return response.Unauthorized(c, err.Error())
	}
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "ID setoran tidak valid")
	}
	var row *entity.CashDeposit
	if status == deposit.StatusConfirmed {
		row, err = h.svc.Confirm(c.Context(), actor, id)
	} else {
		var body struct {
			Reason string `json:"reason"`
		}
		_ = c.BodyParser(&body)
		row, err = h.svc.Reject(c.Context(), actor, id, body.Reason)
	}
	if err != nil {
		return depositError(c, err)
	}
	audit.Log(h.db, c, "deposit."+status, "cash_deposit", &row.ID, map[string]any{
		"code": row.DepositCode, "type": row.DepositType, "amount": row.SystemAmount,
	})
	return response.OK(c, "Setoran berhasil diproses", row)
}
