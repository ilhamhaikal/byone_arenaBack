package handler

import (
	"fmt"
	"strconv"

	"byone-arena/pkg/audit"
	"byone-arena/pkg/response"
	"byone-arena/pkg/spname"
	"byone-arena/pkg/validator"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// SettingsHandler menangani pengaturan global aplikasi
type SettingsHandler struct {
	db        *gorm.DB
	validator *validator.Validator
}

func NewSettingsHandler(db *gorm.DB, v *validator.Validator) *SettingsHandler {
	return &SettingsHandler{db: db, validator: v}
}

// GetMembershipPrice godoc
// @Summary      Ambil harga membership (PUBLIK)
// @Description  Mengembalikan harga membership yang dikonfigurasi. Frontend konsume ini, tidak perlu hardcode harga.
// @Tags         Pengaturan
// @Produce      json
// @Success      200  {object}  response.Response
// @Router       /api/v1/settings/membership [get]
func (h *SettingsHandler) GetMembershipPrice(c *fiber.Ctx) error {
	value, err := h.appSettingValue(c, "membership_price")
	if err != nil {
		return response.InternalServerError(c, "Gagal membaca harga membership")
	}
	if value == "" {
		value = "0"
	}
	// Sertakan aturan poin supaya layar member bisa menampilkan konversi yang
	// berlaku tanpa request tambahan. Nilai ini bukan rahasia.
	per10k, minShortfall := h.loyaltyPointSettings(c)
	return response.OK(c, "Harga membership", fiber.Map{
		"membershipPrice":  value,
		"pointsPer10k":     per10k,
		"minimumShortfall": minShortfall,
	})
}

// loyaltyPointSettings membaca konversi poin dan batas kekurangan minimal
// dengan fallback default bila setting belum ada / tidak valid.
func (h *SettingsHandler) loyaltyPointSettings(c *fiber.Ctx) (int, int) {
	per10k := 30
	minShortfall := 3000
	if raw, err := h.appSettingValue(c, "loyalty_points_per_10k"); err == nil && raw != "" {
		if parsed, convErr := strconv.Atoi(raw); convErr == nil && parsed > 0 {
			per10k = parsed
		}
	}
	if raw, err := h.appSettingValue(c, "loyalty_point_min_shortfall"); err == nil && raw != "" {
		if parsed, convErr := strconv.Atoi(raw); convErr == nil && parsed >= 0 {
			minShortfall = parsed
		}
	}
	return per10k, minShortfall
}

// GetLoyaltyPointSettings godoc
// @Summary      Ambil aturan poin untuk pembayaran paket
// @Tags         Pengaturan
// @Produce      json
// @Security     BearerAuth
// @Success      200  {object}  response.Response
// @Router       /api/v1/settings/loyalty-points [get]
func (h *SettingsHandler) GetLoyaltyPointSettings(c *fiber.Ctx) error {
	per10k, minShortfall := h.loyaltyPointSettings(c)
	return response.OK(c, "Aturan poin", fiber.Map{
		"pointsPer10k":     per10k,
		"minimumShortfall": minShortfall,
	})
}

// UpdateLoyaltyPointSettings godoc
// @Summary      Update aturan poin untuk pembayaran paket
// @Description  Mengatur berapa poin per Rp10.000 dan batas kekurangan minimal yang boleh ditutup poin.
// @Tags         Pengaturan
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        body  body  object  true  "{\"pointsPer10k\":30,\"minimumShortfall\":3000}"
// @Success      200  {object}  response.Response
// @Router       /api/v1/settings/loyalty-points [put]
func (h *SettingsHandler) UpdateLoyaltyPointSettings(c *fiber.Ctx) error {
	var req struct {
		PointsPer10k     int `json:"pointsPer10k" validate:"gte=1,lte=10000"`
		MinimumShortfall int `json:"minimumShortfall" validate:"gte=0,lte=1000000"`
	}
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	if err := h.validator.ValidateStruct(&req); err != nil {
		return response.BadRequest(c, validator.FormatError(err))
	}

	per10k := strconv.Itoa(req.PointsPer10k)
	minShortfall := strconv.Itoa(req.MinimumShortfall)
	if err := h.setAppSetting(c, "loyalty_points_per_10k", per10k); err != nil {
		return response.InternalServerError(c, "Gagal menyimpan aturan poin")
	}
	if err := h.setAppSetting(c, "loyalty_point_min_shortfall", minShortfall); err != nil {
		return response.InternalServerError(c, "Gagal menyimpan batas minimal poin")
	}

	storedPer10k, storedMin := h.loyaltyPointSettings(c)
	audit.Log(h.db, c, "settings.loyalty_points", "setting", nil, map[string]any{
		"pointsPer10k":     storedPer10k,
		"minimumShortfall": storedMin,
	})

	return response.OK(c, "Aturan poin diupdate", fiber.Map{
		"pointsPer10k":     storedPer10k,
		"minimumShortfall": storedMin,
	})
}

// UpdateMembershipPrice godoc
// @Summary      Update harga membership (admin)
// @Description  Admin mengatur harga membership. Harga ini akan digunakan saat menjual membership ke customer.
// @Tags         Pengaturan
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        body  body  object  true  "{\"membershipPrice\": 50000}"
// @Success      200  {object}  response.Response
// @Router       /api/v1/settings/membership [put]
func (h *SettingsHandler) UpdateMembershipPrice(c *fiber.Ctx) error {
	var req struct {
		MembershipPrice float64 `json:"membershipPrice" validate:"gte=0"`
	}
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	if err := h.validator.ValidateStruct(&req); err != nil {
		return response.BadRequest(c, validator.FormatError(err))
	}

	// Nilai di-cast ke float lalu diformat numerik murni sebelum masuk SQL;
	// tidak ada string dari klien yang disisipkan apa adanya.
	price := fmt.Sprintf("%.0f", req.MembershipPrice)
	if err := h.setAppSetting(c, "membership_price", price); err != nil {
		return response.InternalServerError(c, "Gagal menyimpan harga membership")
	}

	// Baca ulang dari database supaya response mencerminkan nilai yang benar-
	// benar tersimpan (bukan sekadar echo input).
	stored, err := h.appSettingValue(c, "membership_price")
	if err != nil {
		return response.InternalServerError(c, "Harga tersimpan tetapi gagal dibaca ulang")
	}
	if stored == "" {
		stored = price
	}

	audit.Log(h.db, c, "settings.membership_price", "setting", nil, map[string]any{
		"membershipPrice": stored,
	})

	per10k, minShortfall := h.loyaltyPointSettings(c)
	return response.OK(c, "Harga membership diupdate", fiber.Map{
		"membershipPrice":  stored,
		"pointsPer10k":     per10k,
		"minimumShortfall": minShortfall,
	})
}

// GetDailyPrice godoc
// @Summary      Ambil harga sewa harian (PUBLIK)
// @Description  Mengembalikan harga sewa harian default yang dikonfigurasi.
// @Tags         Pengaturan
// @Produce      json
// @Success      200  {object}  response.Response
// @Router       /api/v1/settings/daily-price [get]
func (h *SettingsHandler) GetDailyPrice(c *fiber.Ctx) error {
	value, err := h.appSettingValue(c, "daily_price")
	if err != nil {
		return response.InternalServerError(c, "Gagal membaca harga sewa harian")
	}
	if value == "" {
		value = "0"
	}
	return response.OK(c, "Harga sewa harian", fiber.Map{"dailyPrice": value})
}

// UpdateDailyPrice godoc
// @Summary      Update harga sewa harian (admin)
// @Description  Admin mengatur harga sewa harian default.
// @Tags         Pengaturan
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        body  body  object  true  "{\"dailyPrice\": 50000}"
// @Success      200  {object}  response.Response
// @Router       /api/v1/settings/daily-price [put]
func (h *SettingsHandler) UpdateDailyPrice(c *fiber.Ctx) error {
	var req struct {
		DailyPrice float64 `json:"dailyPrice" validate:"gte=0"`
	}
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	if err := h.validator.ValidateStruct(&req); err != nil {
		return response.BadRequest(c, validator.FormatError(err))
	}
	price := fmt.Sprintf("%.0f", req.DailyPrice)
	if err := h.setAppSetting(c, "daily_price", price); err != nil {
		return response.InternalServerError(c, "Gagal menyimpan harga sewa harian")
	}
	stored, err := h.appSettingValue(c, "daily_price")
	if err != nil {
		return response.InternalServerError(c, "Harga tersimpan tetapi gagal dibaca ulang")
	}
	if stored == "" {
		stored = price
	}
	return response.OK(c, "Harga sewa harian diupdate", fiber.Map{"dailyPrice": stored})
}

// GetStickPrice godoc
// @Summary      Ambil harga tambah stik (global)
// @Description  Mengembalikan harga flat per stik tambahan yang berlaku untuk semua konsol.
// @Tags         Pengaturan
// @Produce      json
// @Security     BearerAuth
// @Success      200  {object}  response.Response
// @Router       /api/v1/settings/stick-price [get]
func (h *SettingsHandler) GetStickPrice(c *fiber.Ctx) error {
	value, err := h.appSettingValue(c, "extra_stick_price")
	if err != nil {
		return response.InternalServerError(c, "Gagal membaca harga stik")
	}
	if value == "" {
		value = "1000"
	}
	enabled := true
	if v, err := h.appSettingValue(c, "extra_stick_enabled"); err == nil && v != "" {
		enabled = v == "true" || v == "1"
	}
	return response.OK(c, "Harga tambah stik", fiber.Map{
		"stickPrice":   value,
		"stickEnabled": enabled,
	})
}

// UpdateStickPrice godoc
// @Summary      Update harga tambah stik (global)
// @Description  Admin mengatur harga flat per stik tambahan. Berlaku untuk semua konsol.
// @Tags         Pengaturan
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        body  body  object  true  "{\"stickPrice\": 1000}"
// @Success      200  {object}  response.Response
// @Router       /api/v1/settings/stick-price [put]
func (h *SettingsHandler) UpdateStickPrice(c *fiber.Ctx) error {
	var req struct {
		StickPrice   float64 `json:"stickPrice" validate:"required,gt=0"`
		StickEnabled *bool   `json:"stickEnabled"`
	}
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	if err := h.validator.ValidateStruct(&req); err != nil {
		return response.BadRequest(c, validator.FormatError(err))
	}
	price := fmt.Sprintf("%.0f", req.StickPrice)
	if err := h.setAppSetting(c, "extra_stick_price", price); err != nil {
		return response.InternalServerError(c, "Gagal menyimpan harga stik")
	}
	if req.StickEnabled != nil {
		if err := h.setAppSetting(c, "extra_stick_enabled", fmt.Sprintf("%t", *req.StickEnabled)); err != nil {
			return response.InternalServerError(c, "Gagal menyimpan status tambah stik")
		}
	}
	stored, err := h.appSettingValue(c, "extra_stick_price")
	if err != nil {
		return response.InternalServerError(c, "Harga tersimpan tetapi gagal dibaca ulang")
	}
	if stored == "" {
		stored = price
	}
	enabled := true
	if v, err := h.appSettingValue(c, "extra_stick_enabled"); err == nil && v != "" {
		enabled = v == "true" || v == "1"
	}
	audit.Log(h.db, c, "settings.stick_price", "setting", nil, map[string]any{
		"stickPrice":   stored,
		"stickEnabled": enabled,
	})
	return response.OK(c, "Harga tambah stik diupdate", fiber.Map{
		"stickPrice":   stored,
		"stickEnabled": enabled,
	})
}

// GetSetupGrace godoc
// @Summary      Ambil pengaturan toleransi waktu awal sesi
// @Description  Toleransi waktu persiapan konsol di awal sesi (0-5 menit) dan status aktifnya.
// @Tags         Pengaturan
// @Produce      json
// @Security     BearerAuth
// @Success      200  {object}  response.Response
// @Router       /api/v1/settings/setup-grace [get]
func (h *SettingsHandler) GetSetupGrace(c *fiber.Ctx) error {
	enabled := true
	minutes := 2
	if v, err := h.appSettingValue(c, "setup_grace_enabled"); err == nil && v != "" {
		enabled = v == "true" || v == "1"
	}
	if v, err := h.appSettingValue(c, "setup_grace_minutes"); err == nil && v != "" {
		if n, convErr := strconv.Atoi(v); convErr == nil {
			minutes = n
		}
	}
	if minutes < 0 {
		minutes = 0
	}
	if minutes > 5 {
		minutes = 5
	}
	return response.OK(c, "Pengaturan toleransi awal sesi", fiber.Map{
		"enabled": enabled,
		"minutes": minutes,
	})
}

// UpdateSetupGrace godoc
// @Summary      Ubah toleransi waktu awal sesi
// @Description  Aktif/nonaktifkan dan atur durasi toleransi awal sesi (maksimal 5 menit).
// @Tags         Pengaturan
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        body  body  object  true  "{\"enabled\": true, \"minutes\": 2}"
// @Success      200   {object}  response.Response
// @Router       /api/v1/settings/setup-grace [put]
func (h *SettingsHandler) UpdateSetupGrace(c *fiber.Ctx) error {
	var req struct {
		Enabled bool `json:"enabled"`
		Minutes int  `json:"minutes" validate:"gte=0,lte=5"`
	}
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	if err := h.validator.ValidateStruct(&req); err != nil {
		return response.BadRequest(c, validator.FormatError(err))
	}
	if err := h.setAppSetting(c, "setup_grace_enabled", fmt.Sprintf("%t", req.Enabled)); err != nil {
		return response.InternalServerError(c, "Gagal menyimpan pengaturan toleransi")
	}
	if err := h.setAppSetting(c, "setup_grace_minutes", strconv.Itoa(req.Minutes)); err != nil {
		return response.InternalServerError(c, "Gagal menyimpan durasi toleransi")
	}
	audit.Log(h.db, c, "settings.setup_grace", "setting", nil, map[string]any{
		"enabled": req.Enabled,
		"minutes": req.Minutes,
	})
	return response.OK(c, "Pengaturan toleransi awal sesi disimpan", fiber.Map{
		"enabled": req.Enabled,
		"minutes": req.Minutes,
	})
}

// appSettingValue membaca satu nilai dari tabel app_settings lewat SP.
func (h *SettingsHandler) appSettingValue(c *fiber.Ctx, key string) (string, error) {
	var row struct {
		Value string `gorm:"column:value"`
	}
	err := h.db.WithContext(c.Context()).Raw(
		"SELECT * FROM "+spname.Ident("AppSettingValue")+"(?::text)", key,
	).Scan(&row).Error
	if err != nil {
		return "", err
	}
	return row.Value, nil
}

// setAppSetting menyimpan satu nilai app_settings lewat SP (upsert).
func (h *SettingsHandler) setAppSetting(c *fiber.Ctx, key, value string) error {
	return h.db.WithContext(c.Context()).Exec(
		"SELECT "+spname.Ident("SetAppSetting")+"(?::text, ?::text)", key, value,
	).Error
}
