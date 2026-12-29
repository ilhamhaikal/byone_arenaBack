package handler

import (
	"errors"
	"strings"

	"byone-arena/internal/correction"
	"byone-arena/internal/delivery/websocket"
	"byone-arena/internal/domain/entity"
	"byone-arena/pkg/audit"
	"byone-arena/pkg/response"
	"byone-arena/pkg/validator"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// TransactionCorrectionHandler menangani menu koreksi transaksi.
type TransactionCorrectionHandler struct {
	db        *gorm.DB
	service   *correction.Service
	validator *validator.Validator
	hub       *websocket.Hub
}

func NewTransactionCorrectionHandler(
	db *gorm.DB,
	service *correction.Service,
	v *validator.Validator,
	hub *websocket.Hub,
) *TransactionCorrectionHandler {
	return &TransactionCorrectionHandler{db: db, service: service, validator: v, hub: hub}
}

// List godoc
// @Summary      Daftar transaksi yang bisa dikoreksi
// @Tags         Koreksi Transaksi
// @Security     BearerAuth
// @Router       /api/v1/transaction-corrections [get]
func (h *TransactionCorrectionHandler) List(c *fiber.Ctx) error {
	items, err := h.service.List(c.Context(), correction.ListFilter{
		StartDate: strings.TrimSpace(c.Query("startDate")),
		EndDate:   strings.TrimSpace(c.Query("endDate")),
		Status:    strings.TrimSpace(c.Query("status")),
		Query:     strings.TrimSpace(c.Query("q")),
	})
	if err != nil {
		return response.InternalServerError(c, "Gagal mengambil daftar transaksi")
	}
	return response.OK(c, "Daftar transaksi", items)
}

// Detail godoc
// @Summary      Detail transaksi untuk koreksi
// @Tags         Koreksi Transaksi
// @Security     BearerAuth
// @Router       /api/v1/transaction-corrections/{id} [get]
func (h *TransactionCorrectionHandler) Detail(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "ID sesi tidak valid")
	}
	detail, err := h.service.Detail(c.Context(), id)
	if err != nil {
		if errors.Is(err, correction.ErrNotFound) {
			return response.NotFound(c, "Sesi tidak ditemukan")
		}
		return response.InternalServerError(c, "Gagal mengambil detail transaksi")
	}
	return response.OK(c, "Detail transaksi", detail)
}

// Apply godoc
// @Summary      Terapkan koreksi transaksi
// @Description  Mengoreksi durasi/harga rental dan jumlah stik dengan total pembayaran tetap.
// @Tags         Koreksi Transaksi
// @Security     BearerAuth
// @Router       /api/v1/transaction-corrections/{id} [post]
func (h *TransactionCorrectionHandler) Apply(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "ID sesi tidak valid")
	}

	req := new(correction.ApplyRequest)
	if err := c.BodyParser(req); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if err := h.validator.ValidateStruct(req); err != nil {
		return response.BadRequest(c, validator.FormatError(err))
	}

	var actor uuid.UUID
	if uid, ok := c.Locals("userID").(uuid.UUID); ok {
		actor = uid
	}

	result, err := h.service.Apply(c.Context(), id, *req, actor)
	if err != nil {
		var userErr *correction.UserError
		switch {
		case errors.Is(err, correction.ErrNotFound):
			return response.NotFound(c, "Sesi tidak ditemukan")
		case errors.As(err, &userErr):
			return response.BadRequest(c, userErr.Message)
		default:
			return response.InternalServerError(c, "Gagal mengoreksi transaksi")
		}
	}

	audit.Log(h.db, c, "transaction_correction.apply", "session", &id, map[string]any{
		"reason":             req.Reason,
		"oldDurationMinutes": result.OldDurationMinutes,
		"newDurationMinutes": result.NewDurationMinutes,
		"oldRentalAmount":    result.OldRentalAmount,
		"newRentalAmount":    result.NewRentalAmount,
		"oldStickCount":      result.OldStickCount,
		"newStickCount":      result.NewStickCount,
		"oldStickAmount":     result.OldStickAmount,
		"newStickAmount":     result.NewStickAmount,
		"oldPaidTotal":       result.OldPaidTotal,
		"newPaidTotal":       result.NewPaidTotal,
	})

	// Sesi aktif: beri tahu TV konsol agar countdown memakai jadwal baru.
	if h.hub != nil && result.Status == string(entity.SessionStatusActive) && result.Detail != nil {
		h.hub.BroadcastSessionExtended(map[string]interface{}{
			"type":               "session_extended",
			"sessionId":          result.SessionID,
			"consoleId":          result.ConsoleID,
			"message":            "Transaksi dikoreksi",
			"totalBookedMinutes": result.NewDurationMinutes,
			"endScheduledAt":     result.Detail.EndScheduledAt,
			"durationChanged":    true,
		}, result.ConsoleID)
	}

	return response.OK(c, "Transaksi berhasil dikoreksi", result.Detail)
}
