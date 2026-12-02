package handler

import (
	"errors"

	"byone-arena/internal/receivable"
	"byone-arena/pkg/audit"
	"byone-arena/pkg/response"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ReceivableHandler menangani piutang pending dan serah terimanya.
type ReceivableHandler struct {
	svc *receivable.Service
	db  *gorm.DB
}

func NewReceivableHandler(svc *receivable.Service, db *gorm.DB) *ReceivableHandler {
	return &ReceivableHandler{svc: svc, db: db}
}

func receivableError(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, receivable.ErrNotResponsible):
		return response.Forbidden(c, err.Error())
	case errors.Is(err, receivable.ErrNotPending):
		return response.Conflict(c, err.Error())
	case errors.Is(err, receivable.ErrTargetInvalid), errors.Is(err, receivable.ErrNoPayments):
		return response.BadRequest(c, err.Error())
	default:
		return response.InternalServerError(c, err.Error())
	}
}

// List GET /api/v1/receivables
func (h *ReceivableHandler) List(c *fiber.Ctx) error {
	actor, err := currentUser(c)
	if err != nil {
		return response.Unauthorized(c, err.Error())
	}
	items, err := h.svc.List(c.Context(), actor)
	if err != nil {
		return receivableError(c, err)
	}
	var total float64
	for _, item := range items {
		total += item.Amount
	}
	return response.OK(c, "Daftar piutang pending", fiber.Map{
		"count": len(items), "total": total, "items": items,
	})
}

// Targets GET /api/v1/receivables/targets
func (h *ReceivableHandler) Targets(c *fiber.Ctx) error {
	actor, err := currentUser(c)
	if err != nil {
		return response.Unauthorized(c, err.Error())
	}
	targets, err := h.svc.Targets(c.Context(), actor)
	if err != nil {
		return receivableError(c, err)
	}
	var suggested *receivable.Target
	if s := h.svc.SuggestedTarget(c.Context(), actor); s != nil {
		suggested = s
	}
	return response.OK(c, "Tujuan serah terima", fiber.Map{
		"targets": targets, "suggested": suggested,
	})
}

type handoverRequest struct {
	PaymentIDs []string `json:"paymentIds"`
	ToUserID   string   `json:"toUserId"`
	Notes      string   `json:"notes"`
}

// Handover POST /api/v1/receivables/handover
func (h *ReceivableHandler) Handover(c *fiber.Ctx) error {
	actor, err := currentUser(c)
	if err != nil {
		return response.Unauthorized(c, err.Error())
	}
	req := new(handoverRequest)
	if err := c.BodyParser(req); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	toUserID, err := uuid.Parse(req.ToUserID)
	if err != nil {
		return response.BadRequest(c, "Tujuan serah terima tidak valid")
	}
	ids := make([]uuid.UUID, 0, len(req.PaymentIDs))
	for _, raw := range req.PaymentIDs {
		id, parseErr := uuid.Parse(raw)
		if parseErr != nil {
			return response.BadRequest(c, "ID pembayaran tidak valid")
		}
		ids = append(ids, id)
	}

	count, total, err := h.svc.Handover(c.Context(), actor, ids, toUserID, req.Notes)
	if err != nil {
		return receivableError(c, err)
	}
	audit.Log(h.db, c, "receivable.handover", "payment", nil, map[string]any{
		"count": count, "amount": total, "toUserId": toUserID,
	})
	return response.OK(c, "Piutang berhasil diserahterimakan", fiber.Map{
		"count": count, "amount": total,
	})
}

// History GET /api/v1/receivables/handovers
func (h *ReceivableHandler) History(c *fiber.Ctx) error {
	actor, err := currentUser(c)
	if err != nil {
		return response.Unauthorized(c, err.Error())
	}
	rows, err := h.svc.History(c.Context(), actor, 100)
	if err != nil {
		return receivableError(c, err)
	}
	return response.OK(c, "Riwayat serah terima piutang", fiber.Map{
		"items": rows,
	})
}
