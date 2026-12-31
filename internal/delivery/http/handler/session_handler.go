package handler

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"byone-arena/internal/delivery/websocket"
	"byone-arena/internal/domain/entity"
	"byone-arena/internal/license"
	"byone-arena/internal/promo"
	"byone-arena/internal/usecase"
	"byone-arena/pkg/audit"
	"byone-arena/pkg/response"
	"byone-arena/pkg/spname"
	"byone-arena/pkg/validator"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ExtendSessionRequest payload untuk menambah waktu sewa
type ExtendSessionRequest struct {
	AdditionalMinutes int     `json:"additionalMinutes" validate:"required,min=1" example:"120"`
	PayNow            bool    `json:"payNow"                                        example:"true"`  // true = langsung bayar, false = tunda bayar
	CashReceived      float64 `json:"cashReceived"      validate:"omitempty,gte=0"  example:"50000"` // wajib jika payNow=true
	VoucherCode       string  `json:"voucherCode"                                    example:""`
	Notes             string  `json:"notes"                                          example:"Tambah 2 jam"`
	// Metode pembayaran: cash (default), qris, atau transfer.
	PaymentMethod string `json:"paymentMethod" validate:"omitempty,oneof=cash qris transfer" example:"cash"`
}

// SessionHandler menangani HTTP request untuk manajemen sesi rental
type SessionHandler struct {
	sessionUC usecase.SessionUseCase
	validator *validator.Validator
	hub       *websocket.Hub
	db        *gorm.DB
	license   *license.Service
}

// NewSessionHandler membuat instance baru SessionHandler
func NewSessionHandler(sessionUC usecase.SessionUseCase, v *validator.Validator, hub *websocket.Hub, db *gorm.DB, licenseSvc *license.Service) *SessionHandler {
	return &SessionHandler{sessionUC: sessionUC, validator: v, hub: hub, db: db, license: licenseSvc}
}

// deactivateSessionTvNotifications menonaktifkan notifikasi sistem/transient
// milik satu konsol. Notifikasi tetap tersimpan sebagai riwayat, tetapi tidak
// akan muncul lagi saat sesi baru dimulai. Notifikasi buatan admin (promo/
// himbauan) tidak termasuk karena judulnya berbeda.
//
// Seluruh logika query berada di stored procedure
// "__SP__DeactivateSessionTvNotifications" (migrasi 000047). Jangan menambah
// raw SQL di handler: perbaikan aturan query cukup lewat CREATE OR REPLACE
// FUNCTION di migrasi baru, tanpa build ulang backend.
func deactivateSessionTvNotifications(db *gorm.DB, consoleID uuid.UUID) {
	if db == nil {
		return
	}
	db.Exec(
		"SELECT "+spname.Ident("DeactivateSessionTvNotifications")+"(?::text)",
		consoleID.String())
}

// wibLocation mengembalikan zona Asia/Jakarta (fallback UTC+7).
func wibLocation() *time.Location {
	loc, err := time.LoadLocation("Asia/Jakarta")
	if err == nil {
		return loc
	}
	return time.FixedZone("WIB", 7*60*60)
}

// isWeekendWIBAt true bila tanggal t (dalam WIB) jatuh pada Sabtu/Minggu.
func isWeekendWIBAt(t time.Time) bool {
	t = t.In(wibLocation())
	return t.Weekday() == time.Saturday || t.Weekday() == time.Sunday
}

// isWeekendWIB true bila hari ini Sabtu/Minggu menurut zona Asia/Jakarta.
func isWeekendWIB() bool {
	return isWeekendWIBAt(time.Now())
}

// isPackageRecoveryWindowWIBAt true bila t adalah Sabtu/Minggu pukul 21:00 WIB.
func isPackageRecoveryWindowWIBAt(t time.Time) bool {
	t = t.In(wibLocation())
	return isWeekendWIBAt(t) && t.Hour() == 21
}

// isPackageRecoveryWindowWIB true bila sekarang Sabtu/Minggu pukul 21:00 WIB.
func isPackageRecoveryWindowWIB() bool {
	return isPackageRecoveryWindowWIBAt(time.Now())
}

// saveTimeResult adalah hasil stored procedure SaveNonMemberTime.
type saveTimeResult struct {
	Saved            bool       `gorm:"column:saved"`
	Reason           string     `gorm:"column:reason"`
	SessionID        *uuid.UUID `gorm:"column:session_id"`
	ConsoleID        *uuid.UUID `gorm:"column:console_id"`
	RemainingMinutes int        `gorm:"column:remaining_minutes"`
	ExpiresAt        *time.Time `gorm:"column:expires_at"`
}

// saveNonMemberTime menjalankan SP simpan waktu. Semua aturan (member,
// pembayaran pending, sisa waktu, expiry 24 jam) ada di stored procedure.
func (h *SessionHandler) saveNonMemberTime(c *fiber.Ctx, id uuid.UUID, reason string) (*saveTimeResult, error) {
	var res saveTimeResult
	err := h.db.WithContext(c.Context()).Raw(
		"SELECT * FROM "+spname.Ident("SaveNonMemberTime")+"(?::uuid, ?::text)",
		id, reason,
	).Scan(&res).Error
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// saveTimeReasonMessage menerjemahkan alasan penolakan SP menjadi pesan UI.
func saveTimeReasonMessage(reason string) string {
	switch reason {
	case "member":
		return "Sesi member memakai Bank Waktu. Tombol Simpan Waktu hanya untuk non-member."
	case "pending":
		return "Masih ada pembayaran tertunda. Lunasi pembayaran terlebih dahulu."
	case "unpaid":
		return "Sesi gratis tidak memiliki waktu berbayar untuk disimpan."
	case "no_remaining":
		return "Tidak ada sisa waktu yang bisa disimpan."
	case "not_active":
		return "Sesi sudah tidak aktif."
	case "not_found":
		return "Sesi tidak ditemukan."
	default:
		return "Sisa waktu tidak dapat disimpan."
	}
}

// GetAll godoc
// @Summary      Ambil semua sesi rental
// @Description  Mengembalikan daftar seluruh sesi rental (aktif, selesai, dibatalkan)
// @Tags         Sesi Rental
// @Produce      json
// @Security     BearerAuth
// @Success      200  {object}  response.Response{data=[]entity.Session}
// @Failure      401  {object}  response.ErrorResponse
// @Failure      500  {object}  response.ErrorResponse
// @Router       /api/v1/sessions [get]
func (h *SessionHandler) GetAll(c *fiber.Ctx) error {
	sessions, err := h.sessionUC.GetAllSessions(c.Context())
	if err != nil {
		return response.InternalServerError(c, "Gagal mengambil data sesi")
	}
	return response.OK(c, "Data sesi berhasil diambil", sessions)
}

// GetActive godoc
// @Summary      Ambil semua sesi aktif
// @Description  Mengembalikan sesi yang sedang berjalan saat ini di semua konsol
// @Tags         Sesi Rental
// @Produce      json
// @Security     BearerAuth
// @Success      200  {object}  response.Response{data=[]entity.Session}
// @Failure      401  {object}  response.ErrorResponse
// @Failure      500  {object}  response.ErrorResponse
// @Router       /api/v1/sessions/active [get]
func (h *SessionHandler) GetActive(c *fiber.Ctx) error {
	sessions, err := h.sessionUC.GetActiveSessions(c.Context())
	if err != nil {
		return response.InternalServerError(c, "Gagal mengambil data sesi aktif")
	}
	return response.OK(c, "Sesi aktif berhasil diambil", sessions)
}

// GetByID godoc
// @Summary      Ambil sesi berdasarkan ID
// @Description  Mengembalikan detail satu sesi rental beserta data konsol dan pelanggan
// @Tags         Sesi Rental
// @Produce      json
// @Security     BearerAuth
// @Param        id   path      string  true  "Session ID (UUID)"
// @Success      200  {object}  response.Response{data=entity.Session}
// @Failure      400  {object}  response.ErrorResponse
// @Failure      401  {object}  response.ErrorResponse
// @Failure      404  {object}  response.ErrorResponse
// @Router       /api/v1/sessions/{id} [get]
func (h *SessionHandler) GetByID(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "Format ID tidak valid")
	}

	session, err := h.sessionUC.GetSessionByID(c.Context(), id)
	if err != nil {
		return response.NotFound(c, err.Error())
	}
	return response.OK(c, "Data sesi berhasil diambil", session)
}

// Start godoc
// @Summary      Mulai sesi rental + pembayaran di depan
// @Description  Memulai sesi rental untuk konsol dan langsung menyelesaikan pembayaran di depan dalam satu transaksi.\n\n**Alur:**\n1. Konsol harus berstatus `available`\n2. Harga dihitung dari `bookedDurationMinutes × pricePerHour / 60`\n3. Diskon otomatis (happy hour, member) diterapkan\n4. Voucher opsional diterapkan jika `voucherCode` diberikan\n5. `cashReceived` harus ≥ harga setelah diskon\n\nResponse mencakup `session` (dengan `endScheduledAt` untuk countdown) dan `payment` (dengan `changeAmount` kembalian).\n\nEvent realtime `session_started` dikirim ke semua client WebSocket.
// @Tags         Sesi Rental
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        body  body      usecase.StartSessionRequest   true  "Data sesi dan pembayaran"
// @Success      201   {object}  response.Response{data=usecase.StartSessionResponse}
// @Failure      400   {object}  response.ErrorResponse  "Konsol tidak tersedia, uang kurang, atau voucher tidak valid"
// @Failure      401   {object}  response.ErrorResponse
// @Failure      500   {object}  response.ErrorResponse
// @Router       /api/v1/sessions/start [post]
func (h *SessionHandler) Start(c *fiber.Ctx) error {
	req := new(usecase.StartSessionRequest)
	if err := c.BodyParser(req); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	if err := h.validator.ValidateStruct(req); err != nil {
		return response.BadRequest(c, validator.FormatError(err))
	}

	// Lisensi: blokir sesi baru bila sudah lewat masa tenggang.
	if h.license != nil {
		if err := h.license.EnsureCanStartBusiness(c.Context()); err != nil {
			return response.Forbidden(c, err.Error())
		}
	}

	// Validasi awal promo agar pengguna mendapat pesan jelas sebelum sesi dibuat.
	if req.UsePromoBonus {
		rule, ruleErr := promo.ActiveRuleForCustomer(
			h.db.WithContext(c.Context()), req.CustomerID)
		if ruleErr != nil {
			return response.BadRequest(c, "Tidak ada promo bonus waktu yang berlaku hari ini")
		}
		if !promo.Eligible(rule, req.BookedDurationMinutes) {
			return response.BadRequest(c, fmt.Sprintf(
				"Promo %s butuh minimal %d menit (bonus %d menit)",
				rule.Name, rule.MinPaidMinutes, rule.BonusMinutes))
		}
	}

	payNow := req.PayNow == nil || *req.PayNow
	method := normalizePaymentMethod(req.PaymentMethod)
	if !payNow {
		// Bayar nanti: tidak ada uang tunai yang diterima di awal.
		req.CashReceived = 0
		req.PaymentMethod = "cash"
	} else if isCashless(method) {
		// QRIS/transfer: uang diterima = total (tidak ada kembalian).
		req.CashReceived = paymentMethodSentinel
	}
	if uid, ok := c.Locals("userID").(uuid.UUID); ok {
		req.CreatedBy = &uid
	}

	result, err := h.sessionUC.StartSession(c.Context(), req)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}

	if result.Payment != nil && isCashless(method) &&
		result.Payment.PaymentStatus == entity.PaymentStatusPaid {
		// Metode sudah difinalisasi atomik di repository; koreksi nilai
		// response agar sesuai dengan baris payment yang tersimpan.
		result.Payment.PaymentMethod = entity.PaymentMethod(method)
		result.Payment.CashReceived = result.Payment.TotalPayment
		result.Payment.ChangeAmount = 0
	}

	// Sesi baru dimulai → live manual tanpa sesi (jika ada) berakhir.
	h.db.WithContext(c.Context()).Model(&entity.Console{}).
		Where("id = ?", req.ConsoleID).
		Update("manual_live", false)

	// Bersihkan notifikasi sistem dari sesi sebelumnya supaya tidak muncul
	// lagi di sesi yang baru. Riwayat tetap tersimpan (is_active=false).
	deactivateSessionTvNotifications(h.db.WithContext(c.Context()), req.ConsoleID)

	promoMessage := ""
	if req.UsePromoBonus {
		if updated, rule, applyErr := promo.Apply(h.db.WithContext(c.Context()), result.Session.ID.String()); applyErr == nil {
			result.Session = updated
			promoMessage = fmt.Sprintf(" + bonus %d menit (%s)", rule.BonusMinutes, rule.Name)
			audit.Log(h.db, c, "session.promo_bonus", "session", &result.Session.ID, map[string]any{
				"ruleName": rule.Name, "bonusMinutes": rule.BonusMinutes,
			})
		} else {
			promoMessage = " (bonus promo gagal diterapkan: " + applyErr.Error() + ")"
		}
	}

	audit.Log(h.db, c, "session.start", "session", &result.Session.ID, map[string]any{
		"consoleId":     result.Session.ConsoleID,
		"bookedMinutes": result.Session.BookedDurationMinutes,
		"totalPrice":    result.Session.TotalPrice,
		"payNow":        payNow,
	})

	// Broadcast realtime — sesi dimulai + auto-wake TV (lihat broadcaster.go)
	h.hub.BroadcastSessionStarted(result, req.ConsoleID)

	msg := "Sesi rental berhasil dimulai dan pembayaran lunas"
	if result.Payment != nil && result.Payment.PaymentStatus == entity.PaymentStatusPending {
		msg = "Sesi rental berhasil dimulai — pembayaran pending (piutang kasir)"
	}
	return response.Created(c, msg+promoMessage, result)
}

// StartOpen godoc
// @Summary      Mulai sesi tanpa jam (bebas main)
// @Description  Membuat sesi tanpa durasi. Tagihan dihitung saat sesi selesai dan dibuat pending.
// @Tags         Sesi Rental
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        body  body  usecase.StartOpenSessionRequest  true  "Console + customer (opsional)"
// @Success      201  {object}  response.Response{data=usecase.StartSessionResponse}
// @Router       /api/v1/sessions/start-open [post]
func (h *SessionHandler) StartOpen(c *fiber.Ctx) error {
	req := new(usecase.StartOpenSessionRequest)
	if err := c.BodyParser(req); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	if err := h.validator.ValidateStruct(req); err != nil {
		return response.BadRequest(c, validator.FormatError(err))
	}
	if h.license != nil {
		if err := h.license.EnsureCanStartBusiness(c.Context()); err != nil {
			return response.Forbidden(c, err.Error())
		}
	}
	if uid, ok := c.Locals("userID").(uuid.UUID); ok {
		req.CreatedBy = &uid
	}

	result, err := h.sessionUC.StartOpenSession(c.Context(), req)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}

	h.db.WithContext(c.Context()).Model(&entity.Console{}).
		Where("id = ?", req.ConsoleID).Update("manual_live", false)
	deactivateSessionTvNotifications(h.db.WithContext(c.Context()), req.ConsoleID)

	audit.Log(h.db, c, "session.start_open", "session", &result.Session.ID, map[string]any{
		"consoleId": req.ConsoleID,
		"openEnded": true,
	})
	h.hub.BroadcastSessionStarted(result, req.ConsoleID)
	return response.Created(c,
		"Sesi tanpa jam dimulai — tagihan dibuat pending saat sesi selesai", result)
}

// Pause godoc
// @Summary      Jeda sesi tanpa jam
// @Tags         Sesi Rental
// @Produce      json
// @Security     BearerAuth
// @Param        id  path  string  true  "Session ID"
// @Success      200  {object}  response.Response{data=entity.Session}
// @Router       /api/v1/sessions/{id}/pause [post]
func (h *SessionHandler) Pause(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "Format ID tidak valid")
	}
	session, err := h.sessionUC.PauseSession(c.Context(), id)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}
	audit.Log(h.db, c, "session.pause", "session", &id, nil)
	return response.OK(c, "Sesi dijeda", session)
}

// Resume godoc
// @Summary      Lanjutkan sesi tanpa jam
// @Tags         Sesi Rental
// @Produce      json
// @Security     BearerAuth
// @Param        id  path  string  true  "Session ID"
// @Success      200  {object}  response.Response{data=entity.Session}
// @Router       /api/v1/sessions/{id}/resume [post]
func (h *SessionHandler) Resume(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "Format ID tidak valid")
	}
	session, err := h.sessionUC.ResumeSession(c.Context(), id)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}
	audit.Log(h.db, c, "session.resume", "session", &id, nil)
	return response.OK(c, "Sesi dilanjutkan", session)
}

// EndOpenSessionRequest body untuk mengakhiri sekaligus membayar sesi tanpa jam.
type EndOpenSessionRequest struct {
	CashReceived  float64 `json:"cashReceived"`
	PaymentMethod string  `json:"paymentMethod" validate:"omitempty,oneof=cash qris transfer"`
}

// EndOpen godoc
// @Summary      Akhiri sesi tanpa jam dan bayar langsung
// @Tags         Sesi Rental
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id    path  string                 true  "Session ID"
// @Param        body  body  EndOpenSessionRequest  true  "Pembayaran"
// @Success      200  {object}  response.Response{data=usecase.StartSessionResponse}
// @Router       /api/v1/sessions/{id}/end-open [post]
func (h *SessionHandler) EndOpen(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "Format ID tidak valid")
	}
	req := new(EndOpenSessionRequest)
	if err := c.BodyParser(req); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	if err := h.validator.ValidateStruct(req); err != nil {
		return response.BadRequest(c, validator.FormatError(err))
	}
	method := normalizePaymentMethod(req.PaymentMethod)
	if isCashless(method) {
		req.CashReceived = paymentMethodSentinel
	} else if req.CashReceived <= 0 {
		return response.BadRequest(c, "cashReceived harus > 0 untuk pembayaran tunai")
	}
	var actor *uuid.UUID
	if uid, ok := c.Locals("userID").(uuid.UUID); ok {
		actor = &uid
	}
	result, err := h.sessionUC.EndOpenSession(c.Context(), id, req.CashReceived, method, actor)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}
	audit.Log(h.db, c, "session.end_open_paid", "session", &id, map[string]any{
		"totalPrice": result.Session.TotalPrice,
		"method":     method,
	})
	h.hub.BroadcastSessionEnded(result, result.Session.ConsoleID)
	return response.OK(c, "Sesi tanpa jam diakhiri dan pembayaran berhasil", result)
}

// End godoc
// @Summary      Akhiri sesi rental
// @Description  Mengakhiri sesi rental aktif, menghitung durasi dan total harga, membebaskan konsol. Event realtime dikirim.
// @Tags         Sesi Rental
// @Produce      json
// @Security     BearerAuth
// @Param        id   path      string  true  "Session ID (UUID)"
// @Success      200  {object}  response.Response{data=entity.Session}
// @Failure      400  {object}  response.ErrorResponse  "Sesi tidak aktif atau tidak ditemukan"
// @Failure      401  {object}  response.ErrorResponse
// @Router       /api/v1/sessions/{id}/end [patch]
func (h *SessionHandler) End(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "Format ID tidak valid")
	}

	// "Akhiri" selalu menyelesaikan sesi. Penyimpanan sisa waktu hanya
	// dilakukan lewat tombol/endpoint "Simpan Waktu" secara eksplisit.
	session, err := h.sessionUC.EndSession(c.Context(), id)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}

	// Atribusi: siapa yang mengakhiri sesi.
	if uid := audit.CurrentUserID(c); uid != nil {
		h.db.WithContext(c.Context()).Exec(
			"SELECT "+spname.Ident("SetSessionEndedBy")+"(?::uuid, ?::uuid)", id, *uid)
	}
	audit.Log(h.db, c, "session.end", "session", &id, map[string]any{
		"durationMinutes": session.DurationMinutes,
		"totalPrice":      session.TotalPrice,
	})

	// Cek unpaid pending payments (dari extend yg belum bayar)
	var unpaidRow struct {
		Count int64 `gorm:"column:count"`
	}
	h.db.WithContext(c.Context()).Raw(
		"SELECT * FROM "+spname.Ident("CountPendingPayments")+"(?::uuid)", id,
	).Scan(&unpaidRow)

	consoleIDStr := session.ConsoleID.String()

	// Bersihkan notifikasi transient dari sesi yang baru berakhir sebelum
	// memasang notifikasi baru. Ini mencegah "Pesanan Disiapkan"/"Sesi
	// Diperpanjang"/"Pembayaran Tertunda" lama tampil lagi di sesi berikutnya.
	deactivateSessionTvNotifications(h.db.WithContext(c.Context()), session.ConsoleID)

	if unpaidRow.Count > 0 {
		// Insert notifikasi: ada perpanjangan yg belum dibayar
		h.db.WithContext(c.Context()).Exec(
			"SELECT "+spname.Ident("InsertTvNotification")+"(?::text, ?::text, ?::text, ?::boolean, ?::varchar)",
			"Pembayaran Tertunda",
			fmt.Sprintf("Unit %s memiliki %d perpanjangan sesi yang belum dibayar. Segera konfirmasi pembayaran.", session.Console.Name, unpaidRow.Count),
			consoleIDStr, false, "high")
	}

	// Broadcast realtime — sesi berakhir + auto-sleep TV (lihat broadcaster.go)
	h.hub.BroadcastSessionEnded(session, session.ConsoleID)

	return response.OK(c, "Sesi rental berhasil diakhiri", session)
}

// SaveTime godoc
// @Summary      Simpan sisa waktu sesi non-member
// @Description  Mengakhiri sesi non-member dan menyimpan sisa waktu berbayar (24 jam reguler, 7 hari paket). Member tetap memakai Bank Waktu.
// @Tags         Sesi Rental
// @Produce      json
// @Security     BearerAuth
// @Param        id  path  string  true  "Session ID (UUID)"
// @Success      200 {object} response.Response{data=entity.Session}
// @Failure      400 {object} response.ErrorResponse
// @Router       /api/v1/sessions/{id}/save-time [post]
func (h *SessionHandler) SaveTime(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "Format ID tidak valid")
	}

	res, err := h.saveNonMemberTime(c, id, "saved_by_admin")
	if err != nil {
		return response.InternalServerError(c,
			"Gagal menyimpan waktu. Coba lagi atau hubungi admin.")
	}
	if res == nil || !res.Saved {
		reason := "unknown"
		if res != nil {
			reason = res.Reason
		}
		return response.BadRequest(c, saveTimeReasonMessage(reason))
	}

	var session entity.Session
	if err := h.db.WithContext(c.Context()).
		Preload("Console").First(&session, "id = ?", id).Error; err != nil {
		return response.InternalServerError(c, "Sesi tersimpan tetapi gagal dibaca ulang")
	}
	audit.Log(h.db, c, "session.save_time", "session", &id, map[string]any{
		"remainingMinutes": res.RemainingMinutes,
		"expiresAt":        res.ExpiresAt,
	})
	if uid := audit.CurrentUserID(c); uid != nil {
		h.db.WithContext(c.Context()).Exec(
			"SELECT "+spname.Ident("SetSessionEndedBy")+"(?::uuid, ?::uuid)", id, *uid)
	}
	deactivateSessionTvNotifications(h.db.WithContext(c.Context()), session.ConsoleID)
	h.hub.BroadcastSessionEnded(&session, session.ConsoleID)
	return response.OK(c, fmt.Sprintf(
		"Sisa %d menit disimpan.", res.RemainingMinutes), session)
}

// NotifyRemaining godoc
// @Summary      Kirim notifikasi sisa waktu sesi ke TV client
// @Description  Menghitung sisa waktu sesi aktif dan membuat notifikasi TV
// @Description  "Sisa Waktu" yang ditargetkan ke konsol sesi tersebut. Semua
// @Description  perhitungan dan insert notifikasi berada di stored procedure.
// @Tags         Sesi Rental
// @Produce      json
// @Security     BearerAuth
// @Param        id  path  string  true  "Session ID (UUID)"
// @Success      200 {object} response.Response
// @Failure      400 {object} response.ErrorResponse
// @Failure      404 {object} response.ErrorResponse
// @Router       /api/v1/sessions/{id}/notify-remaining [post]
func (h *SessionHandler) NotifyRemaining(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "Format ID tidak valid")
	}

	type spResult struct {
		NotificationID   uuid.UUID `gorm:"column:notification_id"`
		SessionID        uuid.UUID `gorm:"column:session_id"`
		ConsoleID        uuid.UUID `gorm:"column:console_id"`
		RemainingMinutes int       `gorm:"column:remaining_minutes"`
		RemainingSeconds int       `gorm:"column:remaining_seconds"`
		Message          string    `gorm:"column:message"`
	}
	var res spResult
	err = h.db.WithContext(c.Context()).Raw(
		"SELECT * FROM "+spname.Ident("NotifySessionRemaining")+"(?::uuid)", id,
	).Scan(&res).Error
	if err != nil {
		msg := err.Error()
		switch {
		case strings.Contains(msg, "SESSION_NOT_FOUND"):
			return response.NotFound(c, "Sesi tidak ditemukan")
		case strings.Contains(msg, "SESSION_NOT_ACTIVE"):
			return response.BadRequest(c, "Sesi sudah tidak aktif")
		case strings.Contains(msg, "SESSION_NO_SCHEDULE"):
			return response.BadRequest(c,
				"Sesi tanpa batas waktu tidak memiliki sisa waktu")
		default:
			return response.InternalServerError(c,
				"Gagal mengirim notifikasi sisa waktu")
		}
	}

	now := time.Now()
	notification := &entity.TvNotification{
		ID:                 res.NotificationID,
		Title:              "Sisa Waktu",
		Message:            res.Message,
		Priority:           entity.NotificationPriorityHigh,
		TargetAll:          false,
		TargetConsoleIDs:   entity.JSONBArray{res.ConsoleID.String()},
		ActiveSessionsOnly: true,
		IsActive:           true,
		AutoShow:           true,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	h.hub.BroadcastTVNotification(notification)

	audit.Log(h.db, c, "session.notify_remaining", "session", &id, map[string]any{
		"notificationId":   res.NotificationID,
		"remainingMinutes": res.RemainingMinutes,
	})
	return response.OK(c, "Notifikasi sisa waktu dikirim ke TV", fiber.Map{
		"notificationId":   res.NotificationID,
		"sessionId":        res.SessionID,
		"consoleId":        res.ConsoleID,
		"remainingMinutes": res.RemainingMinutes,
		"remainingSeconds": res.RemainingSeconds,
		"message":          res.Message,
	})
}

// ChangeDuration godoc
// @Summary      Ubah durasi sesi aktif yang belum dibayar
// @Description  Mengurangi durasi booking sesi aktif dan menyesuaikan tagihan
// @Description  pending. Hanya untuk sesi non-paket yang belum dibayar, tanpa
// @Description  bank waktu/poin/promo/diskon. Semua perhitungan ada di SP.
// @Tags         Sesi Rental
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id   path  string  true  "Session ID (UUID)"
// @Param        body body  object  true  "durationMinutes (menit baru)"
// @Success      200 {object} response.Response
// @Failure      400 {object} response.ErrorResponse
// @Router       /api/v1/sessions/{id}/change-duration [post]
func (h *SessionHandler) ChangeDuration(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "Format ID tidak valid")
	}
	var req struct {
		DurationMinutes int `json:"durationMinutes" validate:"required,min=1"`
	}
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	if err := h.validator.ValidateStruct(&req); err != nil {
		return response.BadRequest(c, validator.FormatError(err))
	}

	type spResult struct {
		SessionID                uuid.UUID  `gorm:"column:session_id"`
		BookedDurationMinutes    int        `gorm:"column:booked_duration_minutes"`
		RequestedDurationMinutes int        `gorm:"column:requested_duration_minutes"`
		EndScheduledAt           *time.Time `gorm:"column:end_scheduled_at"`
		TotalPrice               float64    `gorm:"column:total_price"`
		PendingAmount            float64    `gorm:"column:pending_amount"`
		OldTotalPrice            float64    `gorm:"column:old_total_price"`
		OldDurationMinutes       int        `gorm:"column:old_duration_minutes"`
		Message                  string     `gorm:"column:message"`
	}
	var res spResult
	err = h.db.WithContext(c.Context()).Raw(
		"SELECT * FROM "+spname.Ident("ChangeSessionDuration")+"(?::uuid, ?::int)",
		id, req.DurationMinutes,
	).Scan(&res).Error
	if err != nil {
		msg := err.Error()
		switch {
		case strings.Contains(msg, "SESSION_NOT_FOUND"):
			return response.NotFound(c, "Sesi tidak ditemukan")
		case strings.Contains(msg, "SESSION_NOT_ACTIVE"):
			return response.BadRequest(c, "Sesi sudah tidak aktif")
		case strings.Contains(msg, "SESSION_PACKAGE"):
			return response.BadRequest(c, "Sesi paket tidak bisa diubah durasinya")
		case strings.Contains(msg, "DURATION_LESS_THAN_ELAPSED"):
			return response.BadRequest(c,
				"Durasi baru tidak boleh kurang dari waktu yang sudah berjalan")
		case strings.Contains(msg, "DURATION_NOT_REDUCED"):
			return response.BadRequest(c,
				"Gunakan tombol Tambah untuk menambah durasi")
		case strings.Contains(msg, "SESSION_ALREADY_PAID"):
			return response.BadRequest(c,
				"Sesi sudah dibayar. Perubahan durasi memerlukan refund; hubungi admin.")
		case strings.Contains(msg, "NO_PENDING_PAYMENT"):
			return response.BadRequest(c, "Sesi ini tidak memiliki tagihan pending")
		case strings.Contains(msg, "DURATION_CHANGE_NOT_SUPPORTED"):
			return response.BadRequest(c,
				"Sesi ini tidak mendukung ubah durasi (paket/bank waktu/poin/diskon)")
		case strings.Contains(msg, "DURATION_INVALID"):
			return response.BadRequest(c, "Durasi tidak valid")
		default:
			return response.InternalServerError(c, "Gagal mengubah durasi sesi")
		}
	}

	var session entity.Session
	if err := h.db.WithContext(c.Context()).
		Preload("Console").First(&session, "id = ?", id).Error; err != nil {
		return response.InternalServerError(c, "Durasi diubah tetapi gagal membaca sesi")
	}

	consoleIDStr := session.ConsoleID.String()
	h.db.WithContext(c.Context()).Exec(
		"SELECT "+spname.Ident("DeactivateTvNotification")+"(?::text, ?::text)",
		"Durasi Diubah", consoleIDStr)
	h.db.WithContext(c.Context()).Exec(
		"SELECT "+spname.Ident("InsertTvNotification")+"(?::text, ?::text, ?::text, ?::boolean, ?::varchar)",
		"Durasi Diubah", res.Message, consoleIDStr, true, "high")

	h.hub.BroadcastSessionExtended(map[string]interface{}{
		"type":               "session_extended",
		"sessionId":          session.ID,
		"consoleId":          session.ConsoleID,
		"message":            res.Message,
		"totalBookedMinutes": res.BookedDurationMinutes,
		"endScheduledAt":     res.EndScheduledAt,
		"durationChanged":    true,
	}, session.ConsoleID)

	audit.Log(h.db, c, "session.change_duration", "session", &id, map[string]any{
		"oldDurationMinutes": res.OldDurationMinutes,
		"requestedMinutes":   res.RequestedDurationMinutes,
		"effectiveMinutes":   res.BookedDurationMinutes,
		"oldTotalPrice":      res.OldTotalPrice,
		"newTotalPrice":      res.TotalPrice,
		"pendingAmount":      res.PendingAmount,
	})
	return response.OK(c, res.Message, fiber.Map{
		"session":               session,
		"oldDurationMinutes":    res.OldDurationMinutes,
		"newDurationMinutes":    res.RequestedDurationMinutes,
		"bookedDurationMinutes": res.BookedDurationMinutes,
		"oldTotalPrice":         res.OldTotalPrice,
		"totalPrice":            res.TotalPrice,
		"pendingAmount":         res.PendingAmount,
		"message":               res.Message,
	})
}

// Cancel godoc
// @Summary      Batalkan sesi rental
// @Description  Membatalkan sesi rental aktif tanpa tagihan. Konsol dikembalikan ke status available. Event realtime dikirim.
// @Tags         Sesi Rental
// @Produce      json
// @Security     BearerAuth
// @Param        id   path      string  true  "Session ID (UUID)"
// @Success      200  {object}  response.Response
// @Failure      400  {object}  response.ErrorResponse  "Sesi tidak aktif atau tidak ditemukan"
// @Failure      401  {object}  response.ErrorResponse
// @Router       /api/v1/sessions/{id}/cancel [patch]
func (h *SessionHandler) Cancel(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "Format ID tidak valid")
	}

	var body struct {
		WriteOff *bool `json:"writeOff"`
	}
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&body); err != nil {
			return response.BadRequest(c, "Format request tidak valid")
		}
	}
	writeOff := true
	if body.WriteOff != nil {
		writeOff = *body.WriteOff
	}

	if err := h.sessionUC.CancelSession(c.Context(), id, writeOff); err != nil {
		if strings.Contains(err.Error(), "SESSION_ALREADY_PAID") {
			return response.BadRequest(c,
				"Sesi sudah memiliki pembayaran lunas. Lakukan refund terlebih dahulu.")
		}
		return response.BadRequest(c, err.Error())
	}

	if uid := audit.CurrentUserID(c); uid != nil {
		h.db.WithContext(c.Context()).Exec(
			"SELECT "+spname.Ident("SetSessionCancelledBy")+"(?::uuid, ?::uuid)", id, *uid)
	}
	audit.Log(h.db, c, "session.cancel", "session", &id, map[string]any{
		"writeOff": writeOff,
		"note": func() string {
			if writeOff {
				return "dibatalkan tanpa tagihan"
			}
			return "dibatalkan, tagihan pending dipertahankan"
		}(),
	})

	var consoleRow struct {
		ConsoleID uuid.UUID `gorm:"column:console_id"`
	}
	h.db.WithContext(c.Context()).Raw(
		"SELECT * FROM "+spname.Ident("SessionConsoleID")+"(?::uuid)", id).Scan(&consoleRow)

	// Sesi dibatalkan → jangan bawa notifikasi sistem sesi ini ke sesi baru.
	deactivateSessionTvNotifications(h.db.WithContext(c.Context()), consoleRow.ConsoleID)

	h.hub.BroadcastSessionCancelled(id, consoleRow.ConsoleID)

	message := "Sesi rental berhasil dibatalkan; tagihan pending tetap tercatat"
	if writeOff {
		message = "Sesi rental berhasil dibatalkan tanpa tagihan"
	}
	return response.OK(c, message, nil)
}

// RecoveryTargets godoc
// @Summary      Konsol tujuan pemulihan sesi tersimpan
// @Description  Mengembalikan konsol kosong yang boleh menjadi tujuan pemulihan sesi interrupted. Sesi non-paket hanya ke konsol dengan harga/tier sama; sesi paket boleh ke konsol kosong mana pun.
// @Tags         Sesi Rental
// @Produce      json
// @Security     BearerAuth
// @Param        id  path  string  true  "Session ID (sesi interrupted)"
// @Success      200 {object} response.Response{data=[]entity.Console}
// @Router       /api/v1/sessions/{id}/recover-targets [get]
func (h *SessionHandler) RecoveryTargets(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "Format ID tidak valid")
	}

	consoles := make([]entity.Console, 0)
	if err := h.db.WithContext(c.Context()).Raw(
		"SELECT * FROM "+spname.Ident("RecoveryTargets")+"(?::uuid)", id,
	).Scan(&consoles).Error; err != nil {
		msg := err.Error()
		switch {
		case strings.Contains(msg, "SESSION_NOT_FOUND"):
			return response.NotFound(c, "Sesi tidak ditemukan")
		case strings.Contains(msg, "SESSION_NOT_INTERRUPTED"):
			return response.BadRequest(c, "Sesi ini bukan sesi terputus")
		case strings.Contains(msg, "ALREADY_RECOVERED"):
			return response.BadRequest(c, "Sesi ini sudah dipulihkan")
		case strings.Contains(msg, "NO_REMAINING_TIME"):
			return response.BadRequest(c, "Tidak ada sisa waktu yang bisa dipulihkan")
		case strings.Contains(msg, "SAVED_TIME_EXPIRED"):
			return response.BadRequest(c, "Waktu simpan sudah kedaluwarsa")
		case strings.Contains(msg, "CONSOLE_NOT_FOUND"):
			return response.InternalServerError(c, "Konsol sesi tidak ditemukan")
		default:
			return response.InternalServerError(c, "Gagal mengambil konsol tujuan pemulihan")
		}
	}
	return response.OK(c, "Konsol tujuan pemulihan berhasil diambil", consoles)
}

// Recover godoc
// @Summary      Pulihkan sesi yang terputus (listrik mati / TV offline)
// @Description  Memulai sesi baru dengan sisa waktu dari sesi interrupted dan
// voucher GRATIS (100%). Ditautkan ke sesi asal dan dicatat di audit log.
// @Tags         Sesi Rental
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id  path  string  true  "Session ID (sesi interrupted)"
// @Success      201 {object} response.Response
// @Router       /api/v1/sessions/{id}/recover [post]
func (h *SessionHandler) Recover(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "Format ID tidak valid")
	}

	if h.license != nil {
		if err := h.license.EnsureCanStartBusiness(c.Context()); err != nil {
			return response.Forbidden(c, err.Error())
		}
	}

	// Opsional: pilih konsol lain yang harganya sama bila konsol asal dipakai.
	var body struct {
		TargetConsoleID string `json:"targetConsoleId"`
	}
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&body); err != nil {
			return response.BadRequest(c, "Format request tidak valid")
		}
	}
	var requestedTarget *uuid.UUID
	if strings.TrimSpace(body.TargetConsoleID) != "" {
		parsed, parseErr := uuid.Parse(body.TargetConsoleID)
		if parseErr != nil {
			return response.BadRequest(c, "Format konsol tujuan tidak valid")
		}
		requestedTarget = &parsed
	}

	var original entity.Session
	var result *usecase.StartSessionResponse
	var targetConsoleID uuid.UUID
	var targetConsoleName string

	// Row lock pada sesi asal mencegah dua request recover paralel membuat
	// dua sesi pemulihan. Semua update relasi dilakukan dalam transaksi ini.
	err = h.db.WithContext(c.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&original, "id = ?", id).Error; err != nil {
			return err
		}
		if original.Status != entity.SessionStatusInterrupted {
			return errors.New("Sesi ini bukan sesi terputus")
		}
		if original.RecoveredBySessionID != nil {
			return errors.New("Sesi ini sudah dipulihkan")
		}
		if original.RemainingRecoveryMinutes <= 0 {
			return errors.New("Tidak ada sisa waktu yang bisa dipulihkan")
		}
		if original.SavedTimeExpiresAt != nil &&
			!original.SavedTimeExpiresAt.After(time.Now()) {
			return errors.New("Waktu simpan sudah kedaluwarsa")
		}
		if original.IsPackage && !isPackageRecoveryWindowWIB() {
			return errors.New("Sesi paket hanya bisa dipulihkan pada Sabtu/Minggu pukul 21:00 WIB")
		}

		targetID := original.ConsoleID
		if requestedTarget != nil {
			targetID = *requestedTarget
		}

		// Validasi target memakai aturan yang sama dengan daftar target:
		// kosong, tanpa sesi aktif, tanpa waktu simpan lain, dan harga/tier
		// sama untuk sesi non-paket. Konsol asal ikut bila sedang kosong.
		var targets []entity.Console
		if err := tx.Raw(
			"SELECT * FROM "+spname.Ident("RecoveryTargets")+"(?::uuid)", id,
		).Scan(&targets).Error; err != nil {
			return err
		}
		var targetConsole *entity.Console
		for i := range targets {
			if targets[i].ID == targetID {
				targetConsole = &targets[i]
				break
			}
		}
		if targetConsole == nil {
			if requestedTarget == nil {
				return errors.New("Konsol asal sedang dipakai. Pilih unit lain dengan harga/tier yang sama.")
			}
			return errors.New("Konsol tujuan tidak tersedia atau harga/tier-nya berbeda")
		}
		targetConsoleID = targetConsole.ID
		targetConsoleName = targetConsole.Name

		req := &usecase.StartSessionRequest{
			ConsoleID:             targetID,
			CustomerID:            original.CustomerID,
			BookedDurationMinutes: original.RemainingRecoveryMinutes,
			CashReceived:          0,
			VoucherCode:           "GRATIS",
			PaymentMethod:         "cash",
			IsPackage:             original.IsPackage,
			Notes: fmt.Sprintf("Pemulihan sesi %s (terputus) — sisa %d menit",
				original.ID, original.RemainingRecoveryMinutes),
		}
		if uid, ok := c.Locals("userID").(uuid.UUID); ok {
			req.CreatedBy = &uid
		}
		started, startErr := h.sessionUC.StartSession(c.Context(), req)
		if startErr != nil {
			return startErr
		}
		result = started

		// Sesi paket yang dipulihkan harus mulai pada slot 21:00 WIB, lalu
		// berjalan selama sisa menit (tidak dipaksa sampai 06:00).
		if original.IsPackage {
			nowWIB := time.Now().In(wibLocation())
			slotStart := time.Date(nowWIB.Year(), nowWIB.Month(), nowWIB.Day(),
				21, 0, 0, 0, wibLocation())
			slotEnd := slotStart.Add(time.Duration(original.RemainingRecoveryMinutes) * time.Minute)
			if !slotEnd.After(time.Now()) {
				return errors.New("Sisa waktu paket sudah habis untuk slot 21:00 ini")
			}
			if err := tx.Model(&entity.Session{}).
				Where("id = ?", result.Session.ID).
				Updates(map[string]interface{}{
					"start_time":       slotStart,
					"end_scheduled_at": slotEnd,
				}).Error; err != nil {
				return err
			}
			result.Session.StartTime = slotStart
			result.Session.EndScheduledAt = &slotEnd
		}

		if err := tx.Model(&entity.Session{}).
			Where("id = ?", result.Session.ID).
			Update("recovered_from_session_id", original.ID).Error; err != nil {
			return err
		}
		if err := tx.Model(&entity.Session{}).
			Where("id = ?", original.ID).
			Updates(map[string]interface{}{
				"status":                  entity.SessionStatusRecovered,
				"recovered_by_session_id": result.Session.ID,
				"updated_at":              time.Now(),
			}).Error; err != nil {
			return err
		}
		return tx.Model(&entity.Console{}).
			Where("id = ?", targetConsoleID).
			Update("manual_live", false).Error
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return response.NotFound(c, "Sesi tidak ditemukan")
		}
		return response.BadRequest(c, err.Error())
	}
	if result == nil {
		return response.InternalServerError(c, "Sesi pemulihan tidak terbentuk")
	}

	audit.Log(h.db, c, "session.recovery", "session", &original.ID, map[string]any{
		"recoveredSessionId": result.Session.ID,
		"sourceConsoleId":    original.ConsoleID,
		"targetConsoleId":    targetConsoleID,
		"remainingMinutes":   original.RemainingRecoveryMinutes,
		"voucher":            "GRATIS",
	})

	// Bersihkan notifikasi sistem dari sesi lama; sesi pemulihan adalah sesi
	// baru sehingga pesan lama tidak boleh ikut muncul.
	deactivateSessionTvNotifications(h.db.WithContext(c.Context()), original.ConsoleID)
	if targetConsoleID != original.ConsoleID {
		deactivateSessionTvNotifications(h.db.WithContext(c.Context()), targetConsoleID)
	}

	// TV langsung masuk sesi baru (HDMI + overlay).
	h.hub.BroadcastSessionStarted(result, targetConsoleID)

	message := "Sesi berhasil dipulihkan dengan voucher GRATIS"
	if targetConsoleID != original.ConsoleID {
		message = fmt.Sprintf("Sesi berhasil dipulihkan di %s dengan voucher GRATIS", targetConsoleName)
	}
	return response.Created(c, message, result)
}

// AddStick godoc
// @Summary      Tambah stik/controller pada sesi aktif
// @Description  Menambah stik ekstra (di atas stik bawaan konsol) dan langsung mencatat pembayaran tunai. Biaya bersifat flat sekali tambah; perpanjangan waktu tidak menagih stik lagi.
// @Tags         Sesi Rental
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id   path      string  true  "Session ID"
// @Param        body body      object  true  "{quantity, cashReceived, notes}"
// @Success      200  {object}  response.Response
// @Failure      400  {object}  response.ErrorResponse
// @Router       /api/v1/sessions/{id}/sticks [post]
func (h *SessionHandler) AddStick(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "Format ID tidak valid")
	}

	var req struct {
		Quantity     int     `json:"quantity"     validate:"omitempty,min=1,max=10"`
		CashReceived float64 `json:"cashReceived" validate:"required,gt=0"`
		Notes        string  `json:"notes"`
	}
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	if err := h.validator.ValidateStruct(&req); err != nil {
		return response.BadRequest(c, validator.FormatError(err))
	}
	if req.Quantity == 0 {
		req.Quantity = 1
	}

	type spResult struct {
		SessionID           uuid.UUID `gorm:"column:session_id"`
		ConsoleID           uuid.UUID `gorm:"column:console_id"`
		IncludedSticks      int       `gorm:"column:included_sticks"`
		ExtraStickCount     int       `gorm:"column:extra_stick_count"`
		TotalStickCount     int       `gorm:"column:total_stick_count"`
		ExtraStickPrice     float64   `gorm:"column:extra_stick_price"`
		ExtraStickAmount    float64   `gorm:"column:extra_stick_amount"`
		PaymentID           uuid.UUID `gorm:"column:payment_id"`
		PaymentAmount       float64   `gorm:"column:payment_amount"`
		PaymentCashReceived float64   `gorm:"column:payment_cash_received"`
		PaymentChange       float64   `gorm:"column:payment_change"`
		PaymentPaidAt       time.Time `gorm:"column:payment_paid_at"`
		Message             string    `gorm:"column:message"`
	}
	var result spResult

	err = h.db.WithContext(c.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Raw(
			fmt.Sprintf("SELECT * FROM %s(?::uuid, ?::int, ?::numeric, ?::text)",
				spname.Ident("AddSessionStick")),
			id, req.Quantity, req.CashReceived, req.Notes,
		).Scan(&result).Error; err != nil {
			return err
		}
		// Atribusi kas: uang stik diterima langsung oleh petugas yang mencatat.
		if uid, ok := c.Locals("userID").(uuid.UUID); ok {
			now := time.Now()
			return tx.Model(&entity.Payment{}).
				Where("id = ?", result.PaymentID).
				Updates(map[string]any{
					"created_by":  uid,
					"received_by": uid,
					"received_at": now,
				}).Error
		}
		return nil
	})
	if err != nil {
		msg := err.Error()
		switch {
		case strings.Contains(msg, "SESSION_NOT_FOUND"):
			return response.NotFound(c, "Sesi tidak ditemukan")
		case strings.Contains(msg, "SESSION_NOT_ACTIVE"):
			return response.BadRequest(c, "Sesi sudah tidak aktif")
		case strings.Contains(msg, "STICK_DISABLED"):
			return response.BadRequest(c,
				"Fitur tambah stik sedang dinonaktifkan")
		case strings.Contains(msg, "STICK_PRICE_NOT_SET"):
			return response.BadRequest(c,
				"Harga tambah stik belum diatur. Atur di menu Konsol.")
		case strings.Contains(msg, "INSUFFICIENT_CASH"):
			return response.BadRequest(c,
				"Uang diterima kurang dari biaya tambah stik")
		case strings.Contains(msg, "INVALID_QUANTITY"):
			return response.BadRequest(c, "Jumlah stik tidak valid")
		case strings.Contains(msg, "QUANTITY_TOO_LARGE"):
			return response.BadRequest(c, "Maksimal 10 stik per transaksi")
		default:
			return response.InternalServerError(c, "Gagal menambah stik")
		}
	}

	var session entity.Session
	if err := h.db.WithContext(c.Context()).
		Preload("Console").Preload("Customer").
		First(&session, "id = ?", id).Error; err != nil {
		return response.InternalServerError(c,
			"Stik ditambahkan tetapi gagal membaca sesi")
	}

	audit.Log(h.db, c, "session.add_stick", "session", &id, map[string]any{
		"quantity":        req.Quantity,
		"paymentId":       result.PaymentID,
		"paymentAmount":   result.PaymentAmount,
		"extraStickCount": result.ExtraStickCount,
		"totalStickCount": result.TotalStickCount,
	})

	return response.OK(c, result.Message, fiber.Map{
		"session":          session,
		"includedSticks":   result.IncludedSticks,
		"extraStickCount":  result.ExtraStickCount,
		"totalStickCount":  result.TotalStickCount,
		"extraStickPrice":  result.ExtraStickPrice,
		"extraStickAmount": result.ExtraStickAmount,
		"payment": fiber.Map{
			"id":           result.PaymentID,
			"amount":       result.PaymentAmount,
			"totalPayment": result.PaymentAmount,
			"cashReceived": result.PaymentCashReceived,
			"changeAmount": result.PaymentChange,
			"status":       "paid",
			"paidAt":       result.PaymentPaidAt,
		},
	})
}

// MoveTargets godoc
// @Summary      Daftar konsol tujuan untuk memindahkan sesi aktif
// @Description  Mengembalikan konsol kosong yang boleh menjadi tujuan. Sesi non-paket hanya mendapat konsol dengan tarif & tier sama; sesi paket boleh ke konsol kosong mana pun.
// @Tags         Sesi Rental
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Session ID"
// @Success      200 {object} response.Response
// @Router       /api/v1/sessions/{id}/move-targets [get]
func (h *SessionHandler) MoveTargets(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "Format ID tidak valid")
	}

	consoles := make([]entity.Console, 0)
	if err := h.db.WithContext(c.Context()).Raw(
		"SELECT * FROM "+spname.Ident("SessionMoveTargets")+"(?::uuid)", id,
	).Scan(&consoles).Error; err != nil {
		msg := err.Error()
		switch {
		case strings.Contains(msg, "SESSION_NOT_FOUND"):
			return response.NotFound(c, "Sesi tidak ditemukan")
		case strings.Contains(msg, "SESSION_NOT_ACTIVE"):
			return response.BadRequest(c, "Sesi sudah tidak aktif")
		case strings.Contains(msg, "CONSOLE_NOT_FOUND"):
			return response.InternalServerError(c, "Konsol sesi tidak ditemukan")
		default:
			return response.InternalServerError(c, "Gagal mengambil konsol tujuan")
		}
	}
	return response.OK(c, "Konsol tujuan berhasil diambil", consoles)
}

// Move godoc
// @Summary      Pindahkan sesi aktif ke konsol kosong
// @Description  Memindahkan sesi yang sedang aktif ke konsol lain tanpa mengubah waktu, pelanggan, poin, atau pembayaran. Sesi non-paket hanya boleh ke konsol dengan tarif sama; sesi paket boleh ke konsol kosong mana pun.
// @Tags         Sesi Rental
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id   path string true "Session ID"
// @Param        body body object true "{targetConsoleId}"
// @Success      200 {object} response.Response
// @Router       /api/v1/sessions/{id}/move [post]
func (h *SessionHandler) Move(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "Format ID tidak valid")
	}
	var req struct {
		TargetConsoleID string `json:"targetConsoleId" validate:"required"`
	}
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	if err := h.validator.ValidateStruct(&req); err != nil {
		return response.BadRequest(c, validator.FormatError(err))
	}
	targetID, err := uuid.Parse(req.TargetConsoleID)
	if err != nil {
		return response.BadRequest(c, "Format konsol tujuan tidak valid")
	}

	type spResult struct {
		SessionID       uuid.UUID `gorm:"column:session_id"`
		SourceConsoleID uuid.UUID `gorm:"column:source_console_id"`
		TargetConsoleID uuid.UUID `gorm:"column:target_console_id"`
		Message         string    `gorm:"column:message"`
	}
	var result spResult
	if err := h.db.WithContext(c.Context()).Raw(
		fmt.Sprintf("SELECT * FROM %s(?::uuid, ?::uuid)",
			spname.Ident("MoveSession")),
		id, targetID,
	).Scan(&result).Error; err != nil {
		msg := err.Error()
		switch {
		case strings.Contains(msg, "SESSION_NOT_FOUND"):
			return response.NotFound(c, "Sesi tidak ditemukan")
		case strings.Contains(msg, "SESSION_NOT_ACTIVE"):
			return response.BadRequest(c, "Sesi sudah tidak aktif")
		case strings.Contains(msg, "TARGET_NOT_FOUND"):
			return response.NotFound(c, "Konsol tujuan tidak ditemukan")
		case strings.Contains(msg, "TARGET_SAME"):
			return response.BadRequest(c, "Konsol tujuan sama dengan konsol sesi")
		case strings.Contains(msg, "TARGET_NOT_AVAILABLE"):
			return response.BadRequest(c, "Konsol tujuan tidak tersedia")
		case strings.Contains(msg, "TARGET_HAS_ACTIVE_SESSION"):
			return response.BadRequest(c, "Konsol tujuan sedang dipakai sesi lain")
		case strings.Contains(msg, "TARGET_HAS_SAVED_TIME"):
			return response.BadRequest(c,
				"Konsol tujuan masih menyimpan waktu. Pilih konsol lain.")
		case strings.Contains(msg, "PRICE_MISMATCH"):
			return response.BadRequest(c,
				"Konsol tujuan harus memiliki harga/tier yang sama")
		default:
			return response.InternalServerError(c, "Gagal memindahkan sesi")
		}
	}

	var session entity.Session
	if err := h.db.WithContext(c.Context()).
		Preload("Console").Preload("Customer").
		First(&session, "id = ?", id).Error; err != nil {
		return response.InternalServerError(c,
			"Sesi dipindahkan tetapi gagal membaca sesi")
	}

	// TV asal kembali idle; TV tujuan menyala dan menampilkan sesi.
	h.hub.BroadcastSessionEnded(map[string]interface{}{
		"type":      "session_moved",
		"sessionId": id,
		"consoleId": result.SourceConsoleID,
		"movedTo":   result.TargetConsoleID,
		"message":   result.Message,
	}, result.SourceConsoleID)
	h.hub.BroadcastSessionStarted(map[string]interface{}{
		"type":      "session_moved",
		"sessionId": id,
		"consoleId": result.TargetConsoleID,
		"movedFrom": result.SourceConsoleID,
		"message":   result.Message,
	}, result.TargetConsoleID)

	targetConsoleIDStr := result.TargetConsoleID.String()
	h.db.WithContext(c.Context()).Exec(
		"SELECT "+spname.Ident("DeactivateTvNotification")+"(?::text, ?::text)",
		"Sesi Dipindahkan", targetConsoleIDStr)
	h.db.WithContext(c.Context()).Exec(
		"SELECT "+spname.Ident("InsertTvNotification")+"(?::text, ?::text, ?::text, ?::boolean, ?::varchar)",
		"Sesi Dipindahkan", "Sesi dipindahkan ke konsol ini", targetConsoleIDStr, true, "high")

	audit.Log(h.db, c, "session.move", "session", &id, map[string]any{
		"sourceConsoleId": result.SourceConsoleID,
		"targetConsoleId": result.TargetConsoleID,
	})

	return response.OK(c, result.Message, fiber.Map{
		"session":         session,
		"sourceConsoleId": result.SourceConsoleID,
		"targetConsoleId": result.TargetConsoleID,
		"message":         result.Message,
	})
}

// Extend godoc
// @Summary      Tambah waktu sewa (extend session)
// @Description  Menambah durasi sewa untuk sesi yang sedang aktif.\n//\n**payNow:**\n- `true` — langsung bayar (cashReceived wajib > 0, status PAID)\n- `false` — tunda bayar (cashReceived opsional, status PENDING)\n//\nMinimal tambahan 1 menit. Voucher opsional.
// @Tags         Sesi Rental
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id    path      string               true  "Session ID"
// @Param        body  body      handler.ExtendSessionRequest  true  "Data tambah waktu"
// @Success      200   {object}  response.Response
// @Failure      400   {object}  response.ErrorResponse
// @Router       /api/v1/sessions/{id}/extend [post]
func (h *SessionHandler) Extend(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "Format ID tidak valid")
	}

	req := new(ExtendSessionRequest)
	if err := c.BodyParser(req); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	if err := h.validator.ValidateStruct(req); err != nil {
		return response.BadRequest(c, validator.FormatError(err))
	}

	var openSession struct {
		IsOpenEnded bool `gorm:"column:is_open_ended"`
	}
	if err := h.db.WithContext(c.Context()).Model(&entity.Session{}).
		Select("is_open_ended").Where("id = ?", id).Scan(&openSession).Error; err == nil &&
		openSession.IsOpenEnded {
		return response.BadRequest(c, "Sesi tanpa jam tidak bisa ditambah waktu")
	}

	method := normalizePaymentMethod(req.PaymentMethod)
	if req.PayNow && isCashless(method) {
		// QRIS/transfer: uang diterima dianggap pas (tidak ada kembalian).
		req.CashReceived = paymentMethodSentinel
	}

	// Validasi: jika payNow=true, cashReceived wajib > 0
	if req.PayNow && req.CashReceived <= 0 {
		return response.BadRequest(c, "cashReceived harus > 0 jika payNow=true (langsung bayar)")
	}

	type spResult struct {
		SessionID            uuid.UUID  `gorm:"column:session_id"`
		SessionBookedMinutes int        `gorm:"column:session_booked_minutes"`
		SessionEndScheduled  *time.Time `gorm:"column:session_end_scheduled"`
		PaymentID            uuid.UUID  `gorm:"column:payment_id"`
		PaymentAmount        float64    `gorm:"column:payment_amount"`
		PaymentDiscount      float64    `gorm:"column:payment_discount"`
		PaymentTotal         float64    `gorm:"column:payment_total"`
		PaymentCashReceived  float64    `gorm:"column:payment_cash_received"`
		PaymentChange        float64    `gorm:"column:payment_change"`
		PaymentVoucherID     *uuid.UUID `gorm:"column:payment_voucher_id"`
		PaymentStatus        string     `gorm:"column:payment_status"`
	}

	var result spResult
	var createdBy *uuid.UUID
	if uid, ok := c.Locals("userID").(uuid.UUID); ok {
		createdBy = &uid
	}
	err = h.db.WithContext(c.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Raw(
			fmt.Sprintf(`SELECT * FROM %s(?, ?, ?, ?, ?, ?)`, spname.Ident("ExtendSession")),
			id, req.AdditionalMinutes, req.CashReceived, req.PayNow, req.VoucherCode, req.Notes,
		).Scan(&result).Error; err != nil {
			return err
		}
		if createdBy != nil {
			updates := map[string]any{"created_by": *createdBy}
			if req.PayNow {
				// Uang langsung diterima oleh pencatat pembayaran.
				updates["received_by"] = *createdBy
				updates["received_at"] = time.Now()
			} else {
				// Belum dibayar: pencatat menjadi penanggung jawab penagihan.
				updates["responsible_user_id"] = *createdBy
				updates["responsible_since"] = time.Now()
			}
			if err := tx.Model(&entity.Payment{}).
				Where("id = ?", result.PaymentID).
				Updates(updates).Error; err != nil {
				return err
			}
		}
		if req.PayNow {
			return finalizePaymentMethod(tx, result.PaymentID, method)
		}
		return nil
	})
	if err != nil {
		if strings.Contains(err.Error(), "PACKAGE_NO_EXTEND") {
			return response.BadRequest(c,
				"Sesi paket tidak bisa diperpanjang. Waktu paket mengikuti jadwal.")
		}
		return response.BadRequest(c, err.Error())
	}

	if req.PayNow && isCashless(method) {
		result.PaymentCashReceived = result.PaymentTotal
		result.PaymentChange = 0
	}

	// Broadcast ke TV bahwa waktu ditambah
	// Ambil console_id dulu (pakai struct untuk GORM Scan)
	var consoleRow struct {
		ConsoleID uuid.UUID `gorm:"column:console_id"`
	}
	h.db.WithContext(c.Context()).Raw(
		"SELECT * FROM "+spname.Ident("SessionConsoleID")+"(?::uuid)", id).Scan(&consoleRow)
	consoleID := consoleRow.ConsoleID

	hours := req.AdditionalMinutes / 60
	mins := req.AdditionalMinutes % 60
	var msg string
	if hours > 0 && mins > 0 {
		msg = fmt.Sprintf("Waktu Anda ditambah %d jam %d menit", hours, mins)
	} else if hours > 0 {
		msg = fmt.Sprintf("Waktu Anda ditambah %d jam", hours)
	} else {
		msg = fmt.Sprintf("Waktu Anda ditambah %d menit", mins)
	}

	// Insert notifikasi untuk client polling LEBIH DULU, sebelum broadcast.
	// Poll yang dipicu event SESSION_EXTENDED harus sudah bisa menemukan
	// notifikasi ini (sebelumnya insert dilakukan setelah broadcast sehingga
	// ada race: poll bisa datang sebelum data notifikasi siap).
	consoleIDStr := consoleID.String()
	// Deactivate old "Sesi Diperpanjang" notif untuk console ini sebelum insert baru
	h.db.WithContext(c.Context()).Exec(
		"SELECT "+spname.Ident("DeactivateTvNotification")+"(?::text, ?::text)",
		"Sesi Diperpanjang", consoleIDStr)
	h.db.WithContext(c.Context()).Exec(
		"SELECT "+spname.Ident("InsertTvNotification")+"(?::text, ?::text, ?::text, ?::boolean, ?::varchar)",
		"Sesi Diperpanjang", msg, consoleIDStr, true, "high")

	h.hub.BroadcastSessionExtended(map[string]interface{}{
		"type":               "session_extended",
		"sessionId":          result.SessionID,
		"consoleId":          consoleID,
		"message":            msg,
		"additionalMinutes":  req.AdditionalMinutes,
		"totalBookedMinutes": result.SessionBookedMinutes,
		"endScheduledAt":     result.SessionEndScheduled,
	}, consoleID)

	return response.OK(c, "Waktu sewa berhasil ditambah", fiber.Map{
		"session": fiber.Map{
			"id":                    result.SessionID,
			"bookedDurationMinutes": result.SessionBookedMinutes,
			"endScheduledAt":        result.SessionEndScheduled,
		},
		"payment": fiber.Map{
			"id":             result.PaymentID,
			"amount":         result.PaymentAmount,
			"discountAmount": result.PaymentDiscount,
			"totalPayment":   result.PaymentTotal,
			"cashReceived":   result.PaymentCashReceived,
			"changeAmount":   result.PaymentChange,
			"voucherId":      result.PaymentVoucherID,
			"status":         result.PaymentStatus,
		},
	})
}

// ResolveInterrupted godoc
// @Summary      Selesaikan/Batalkan sesi yang waktunya disimpan
// @Description  Kasir/admin dapat menandai sesi interrupted sebagai selesai atau membatalkannya, untuk Umum maupun Member.
// @Tags         Sesi Rental
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id    path  string  true  "Session ID (UUID)"
// @Param        body  body  object  true  "{\"action\":\"complete|cancel\"}"
// @Success      200   {object}  response.Response
// @Router       /api/v1/sessions/{id}/resolve-interrupted [post]
func (h *SessionHandler) ResolveInterrupted(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "Format ID tidak valid")
	}
	var body struct {
		Action string `json:"action"`
	}
	if err := c.BodyParser(&body); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	action := strings.ToLower(strings.TrimSpace(body.Action))
	if action != "complete" && action != "cancel" {
		return response.BadRequest(c, "Aksi harus complete atau cancel")
	}
	var res struct {
		SessionID        uuid.UUID `gorm:"column:session_id"`
		SessionStatus    string    `gorm:"column:session_status"`
		RemainingMinutes int       `gorm:"column:remaining_minutes"`
		Message          string    `gorm:"column:message"`
	}
	if err := h.db.WithContext(c.Context()).Raw(
		"SELECT * FROM "+spname.Ident("ResolveInterruptedSession")+"(?::uuid, ?::text)",
		id, action,
	).Scan(&res).Error; err != nil {
		return response.BadRequest(c, err.Error())
	}
	audit.Log(h.db, c, "session.resolve_interrupted", "session", &id, map[string]any{
		"action": action,
		"status": res.SessionStatus,
	})
	return response.OK(c, res.Message, fiber.Map{
		"sessionId":        res.SessionID,
		"status":           res.SessionStatus,
		"remainingMinutes": res.RemainingMinutes,
		"message":          res.Message,
	})
}
