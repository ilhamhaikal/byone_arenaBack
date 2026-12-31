package handler

import (
	"context"
	"sort"
	"time"

	"byone-arena/internal/domain/entity"
	"byone-arena/internal/domain/repository"
	"byone-arena/pkg/response"
	"byone-arena/pkg/spname"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ReportHandler menangani HTTP request untuk laporan
type ReportHandler struct {
	paymentRepo repository.PaymentRepository
	db          *gorm.DB
}

// NewReportHandler membuat instance baru ReportHandler
func NewReportHandler(paymentRepo repository.PaymentRepository, db *gorm.DB) *ReportHandler {
	return &ReportHandler{paymentRepo: paymentRepo, db: db}
}

// GetSummary godoc
// @Summary      Laporan komprehensif (rentang tanggal)
// @Description  Mengembalikan laporan lengkap: pendapatan, penggunaan voucher, total jam main, rincian per konsol, rincian per hari.\n\n**Memerlukan autentikasi.**\n\nQuery param:\n- `startDate` (YYYY-MM-DD, default 7 hari lalu)
// - `endDate` (YYYY-MM-DD, default hari ini)
// @Tags         Laporan
// @Produce      json
// @Security     BearerAuth
// @Param        startDate  query     string  false  "Tanggal mulai (YYYY-MM-DD)"
// @Param        endDate    query     string  false  "Tanggal akhir (YYYY-MM-DD)"
// @Success      200  {object}  response.Response{data=entity.ReportSummary}
// @Failure      400  {object}  response.ErrorResponse
// @Failure      401  {object}  response.ErrorResponse
// @Router       /api/v1/reports/summary [get]
func (h *ReportHandler) GetSummary(c *fiber.Ctx) error {
	startDate := c.Query("startDate", "")
	endDate := c.Query("endDate", "")

	report, err := h.paymentRepo.GetReportSummary(c.Context(), startDate, endDate)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}

	if methods, mErr := h.paymentRepo.GetPaymentMethodSummary(c.Context(), startDate, endDate); mErr == nil {
		report.PaymentMethods = methods
	}

	return response.OK(c, "Laporan berhasil diambil", report)
}

// GetStaffReport godoc
// @Summary      Laporan pendapatan & login per petugas
// @Description  Laporan per user: login–logout, pendapatan rental, makanan, rental harian, membership, dan game.
// @Tags         Laporan
// @Produce      json
// @Security     BearerAuth
// @Param        startDate  query  string  false  "Tanggal mulai (YYYY-MM-DD)"
// @Param        endDate    query  string  false  "Tanggal akhir (YYYY-MM-DD)"
// @Param        userId     query  string  false  "Filter user (UUID)"
// @Success      200  {object}  response.Response{data=entity.StaffReport}
// @Router       /api/v1/reports/staff [get]
func (h *ReportHandler) GetStaffReport(c *fiber.Ctx) error {
	startDate := c.Query("startDate", "")
	endDate := c.Query("endDate", "")
	if startDate == "" {
		startDate = time.Now().AddDate(0, 0, -7).Format("2006-01-02")
	}
	if endDate == "" {
		endDate = time.Now().Format("2006-01-02")
	}

	var userID *uuid.UUID
	if raw := c.Query("userId", ""); raw != "" {
		if parsed, err := uuid.Parse(raw); err == nil {
			userID = &parsed
		}
	}

	var userArg interface{}
	if userID != nil {
		userArg = *userID
	}

	var revenueRows []entity.StaffDailyRevenueRow
	if err := h.db.WithContext(c.Context()).Raw(
		"SELECT * FROM "+spname.Ident("StaffDailyRevenue")+"(?::DATE, ?::DATE, ?::UUID)",
		startDate, endDate, userArg,
	).Scan(&revenueRows).Error; err != nil {
		return response.BadRequest(c, err.Error())
	}

	// Status setoran tunai per petugas/hari. Sumber yang dihitung sama dengan
	// sumber setoran: pembayaran rental tunai + pesanan makanan tunai.
	var cashRows []staffCashDepositRow
	if err := h.db.WithContext(c.Context()).Raw(`
WITH cash_sources AS (
    SELECT p.created_by AS user_id, p.paid_at::date AS report_date,
           p.total_payment AS amount, p.id AS source_id,
           'rental_payment'::varchar AS source_type
      FROM payments p
     WHERE p.payment_status = 'paid'
       AND p.session_id IS NOT NULL
       AND p.payment_method = 'cash'
       AND p.paid_at::date BETWEEN ?::date AND ?::date
    UNION ALL
    SELECT fo.created_by, fo.updated_at::date,
           GREATEST(fo.total_amount - COALESCE(fo.discount_amount, 0), 0),
           fo.id, 'food_order'::varchar
      FROM food_orders fo
     WHERE fo.payment_method = 'cash'
       AND fo.status = 'served'
       AND fo.updated_at::date BETWEEN ?::date AND ?::date
)
SELECT cs.user_id, cs.report_date,
       COALESCE(SUM(cs.amount), 0) AS cash_revenue,
       COALESCE(SUM(CASE WHEN d.id IS NOT NULL AND d.status <> 'rejected'
                         THEN i.amount ELSE 0 END), 0) AS deposited_cash
  FROM cash_sources cs
  LEFT JOIN cash_deposit_items i
         ON i.source_type = cs.source_type AND i.source_id = cs.source_id
  LEFT JOIN cash_deposits d ON d.id = i.deposit_id
 GROUP BY cs.user_id, cs.report_date`, startDate, endDate, startDate, endDate).
		Scan(&cashRows).Error; err != nil {
		return response.BadRequest(c, err.Error())
	}
	cashMap := make(map[string]staffCashDepositRow, len(cashRows))
	for _, row := range cashRows {
		cashMap[staffDayKey(row.UserID, row.ReportDate)] = row
	}

	var loginRows []entity.StaffLoginRow
	if err := h.db.WithContext(c.Context()).Raw(
		"SELECT * FROM "+spname.Ident("StaffLoginSessions")+"(?::DATE, ?::DATE, ?::UUID)",
		startDate, endDate, userArg,
	).Scan(&loginRows).Error; err != nil {
		return response.BadRequest(c, err.Error())
	}

	// Kumpulkan ID user untuk lookup nama/role.
	idSet := make(map[uuid.UUID]struct{})
	for _, row := range revenueRows {
		if row.UserID != nil {
			idSet[*row.UserID] = struct{}{}
		}
	}
	for _, row := range loginRows {
		idSet[row.UserID] = struct{}{}
	}
	ids := make([]uuid.UUID, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}
	userMap := make(map[uuid.UUID]entity.User)
	if len(ids) > 0 {
		var users []entity.User
		_ = h.db.WithContext(c.Context()).Where("id IN ?", ids).Find(&users).Error
		for _, u := range users {
			userMap[u.ID] = u
		}
	}

	// Jadwal shift aktif per user untuk menilai ketepatan waktu.
	shiftMap := make(map[uuid.UUID][]entity.Shift)
	if len(ids) > 0 {
		var shifts []entity.Shift
		_ = h.db.WithContext(c.Context()).
			Where("user_id IN ? AND status = ?", ids, entity.ShiftStatusActive).
			Find(&shifts).Error
		for _, shift := range shifts {
			shiftMap[shift.UserID] = append(shiftMap[shift.UserID], shift)
		}
	}
	loc := reportLocation()

	staffMap := make(map[string]*entity.StaffReportUser)
	var unknown *entity.StaffReportUser

	ensureUser := func(id *uuid.UUID) *entity.StaffReportUser {
		if id == nil {
			if unknown == nil {
				unknown = &entity.StaffReportUser{
					Username: "Tidak diketahui",
					FullName: "Tidak diketahui",
					Role:     "-",
				}
			}
			return unknown
		}
		key := id.String()
		if u := staffMap[key]; u != nil {
			return u
		}
		u := &entity.StaffReportUser{UserID: id, Username: "-", FullName: "-", Role: "-"}
		if info, ok := userMap[*id]; ok {
			u.Username = info.Username
			u.FullName = info.FullName
			u.Role = string(info.Role)
		}
		staffMap[key] = u
		return u
	}

	ensureDay := func(u *entity.StaffReportUser, date string) *entity.StaffReportDay {
		for i := range u.Days {
			if u.Days[i].Date == date {
				return &u.Days[i]
			}
		}
		u.Days = append(u.Days, entity.StaffReportDay{
			Date:     date,
			Sessions: []entity.StaffLoginSession{},
		})
		return &u.Days[len(u.Days)-1]
	}

	for _, row := range revenueRows {
		u := ensureUser(row.UserID)
		day := ensureDay(u, row.ReportDate.Format("2006-01-02"))
		day.Revenue.Rental += row.RentalRevenue
		day.Revenue.Food += row.FoodRevenue
		day.Revenue.DailyRental += row.DailyRentalRevenue
		day.Revenue.Membership += row.MembershipRevenue
		day.Revenue.RentalTrx += row.RentalTrx
		day.Revenue.FoodTrx += row.FoodTrx
		day.Revenue.DailyRentalTrx += row.DailyRentalTrx
		day.Revenue.MembershipTrx += row.MembershipTrx
		if cr, ok := cashMap[staffDayKey(row.UserID, row.ReportDate)]; ok {
			day.Revenue.CashRevenue += cr.CashRevenue
			day.Revenue.DepositedCash += cr.DepositedCash
		}
	}

	for _, row := range loginRows {
		u := ensureUser(&row.UserID)
		day := ensureDay(u, row.LoginAt.In(loc).Format("2006-01-02"))
		session := entity.StaffLoginSession{
			LoginAt:         row.LoginAt,
			LogoutAt:        row.LogoutAt,
			DurationMinutes: row.DurationMinutes,
			StillLoggedIn:   row.StillLoggedIn,
		}
		applyShiftAttendance(&session, shiftMap[row.UserID], loc)
		day.Sessions = append(day.Sessions, session)
	}

	staff := make([]entity.StaffReportUser, 0, len(staffMap))
	for _, u := range staffMap {
		finalizeStaffUser(u)
		staff = append(staff, *u)
	}
	if unknown != nil {
		finalizeStaffUser(unknown)
	}
	sort.Slice(staff, func(i, j int) bool {
		if staff[i].FullName == staff[j].FullName {
			return staff[i].Username < staff[j].Username
		}
		return staff[i].FullName < staff[j].FullName
	})

	start, _ := time.Parse("2006-01-02", startDate)
	end, _ := time.Parse("2006-01-02", endDate)
	days := int(end.Sub(start).Hours()/24) + 1
	if days < 1 {
		days = 1
	}

	return response.OK(c, "Laporan per petugas berhasil diambil", entity.StaffReport{
		Period: entity.ReportPeriod{
			StartDate: startDate,
			EndDate:   endDate,
			TotalDays: days,
		},
		Staff:       staff,
		Unknown:     unknown,
		GeneratedAt: time.Now(),
	})
}

func reportLocation() *time.Location {
	loc, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		return time.FixedZone("WIB", 7*60*60)
	}
	return loc
}

// applyShiftAttendance membandingkan jam login/logout dengan jadwal shift
// aktif user. Pengguna tanpa shift tetap punya catatan login/logout, tetapi
// tidak dinilai ketepatan waktunya.
func applyShiftAttendance(s *entity.StaffLoginSession, shifts []entity.Shift, loc *time.Location) {
	if len(shifts) == 0 {
		s.AttendanceStatus = "tanpa_shift"
		return
	}
	login := s.LoginAt.In(loc)
	day := time.Date(login.Year(), login.Month(), login.Day(), 0, 0, 0, 0, loc)

	type candidate struct {
		shift    entity.Shift
		start    time.Time
		end      time.Time
		contains bool
		distance time.Duration
	}
	var best *candidate
	var fallback24 *candidate

	for _, shift := range shifts {
		if shift.Status != entity.ShiftStatusActive {
			continue
		}
		if shift.Is24Hour {
			start := day
			end := day.Add(24 * time.Hour)
			fallback24 = &candidate{shift: shift, start: start, end: end, contains: true}
			continue
		}
		// Shift normal hanya pada hari login; shift lewat tengah malam bisa
		// dimulai kemarin.
		bases := []time.Time{day}
		if shift.StartHour > shift.EndHour {
			bases = append(bases, day.AddDate(0, 0, -1))
		}
		for _, base := range bases {
			start := base.Add(time.Duration(shift.StartHour) * time.Hour)
			end := base.Add(time.Duration(shift.EndHour) * time.Hour)
			if !end.After(start) {
				end = end.Add(24 * time.Hour)
			}
			// Login setelah shift berakhir dianggap di luar jadwal, bukan
			// "terlambat berjam-jam".
			if !login.Before(end) {
				continue
			}
			dist := login.Sub(start)
			if dist < -12*time.Hour || dist > 12*time.Hour {
				continue
			}
			contains := !login.Before(start) && login.Before(end)
			abs := dist
			if abs < 0 {
				abs = -abs
			}
			if contains {
				abs = 0
			}
			if best == nil || abs < best.distance {
				best = &candidate{
					shift: shift, start: start, end: end,
					contains: contains, distance: abs,
				}
			}
		}
	}

	if best == nil {
		if fallback24 != nil {
			best = fallback24
		} else {
			s.AttendanceStatus = "di_luar_jadwal"
			return
		}
	}

	s.ScheduledStart = &best.start
	s.ScheduledEnd = &best.end
	s.ShiftName = best.shift.Name
	s.Is24Hour = best.shift.Is24Hour
	s.ShiftStart = best.start.Format("15:04")
	s.ShiftEnd = best.end.Format("15:04")

	if best.shift.Is24Hour {
		// Shift 24 jam: bebas datang/pulang, tidak ada penilaian terlambat.
		s.AttendanceStatus = "bebas_shift"
		return
	}

	if login.After(best.start) {
		s.LateMinutes = int(login.Sub(best.start).Minutes())
	}
	if s.LogoutAt != nil && s.LogoutAt.Before(best.end) {
		s.EarlyLeaveMinutes = int(best.end.Sub(*s.LogoutAt).Minutes())
	}

	switch {
	case s.StillLoggedIn && s.LateMinutes > 0:
		s.AttendanceStatus = "terlambat"
	case s.StillLoggedIn:
		s.AttendanceStatus = "masih_login"
	case s.LateMinutes > 0 && s.EarlyLeaveMinutes > 0:
		s.AttendanceStatus = "terlambat_pulang_cepat"
	case s.LateMinutes > 0:
		s.AttendanceStatus = "terlambat"
	case s.EarlyLeaveMinutes > 0:
		s.AttendanceStatus = "pulang_cepat"
	default:
		s.AttendanceStatus = "tepat_waktu"
	}
}

// staffCashDepositRow baris pendapatan tunai + bagian yang sudah disetor.
type staffCashDepositRow struct {
	UserID        *uuid.UUID `gorm:"column:user_id"`
	ReportDate    time.Time  `gorm:"column:report_date"`
	CashRevenue   float64    `gorm:"column:cash_revenue"`
	DepositedCash float64    `gorm:"column:deposited_cash"`
}

func staffDayKey(id *uuid.UUID, date time.Time) string {
	key := "unknown"
	if id != nil {
		key = id.String()
	}
	return key + "|" + date.In(reportLocation()).Format("2006-01-02")
}

// staffDepositStatus: sudah = seluruh tunai sudah masuk setoran (pending/
// confirmed), belum = masih ada tunai yang belum disetor, none = tidak ada
// tunai pada hari/periode itu.
func staffDepositStatus(cash, deposited float64) string {
	if cash <= 0.005 {
		return "none"
	}
	if deposited+0.5 >= cash {
		return "sudah"
	}
	return "belum"
}

func finalizeStaffUser(u *entity.StaffReportUser) {
	sort.Slice(u.Days, func(i, j int) bool { return u.Days[i].Date < u.Days[j].Date })
	for i := range u.Days {
		sort.Slice(u.Days[i].Sessions, func(a, b int) bool {
			return u.Days[i].Sessions[a].LoginAt.Before(u.Days[i].Sessions[b].LoginAt)
		})
		r := u.Days[i].Revenue
		r.Total = r.Rental + r.Food + r.DailyRental + r.Membership + r.Game
		r.TotalTrx = r.RentalTrx + r.FoodTrx + r.DailyRentalTrx + r.MembershipTrx + r.GameTrx
		r.DepositStatus = staffDepositStatus(r.CashRevenue, r.DepositedCash)
		u.Days[i].Revenue = r

		u.Totals.CashRevenue += r.CashRevenue
		u.Totals.DepositedCash += r.DepositedCash
		u.Totals.Rental += r.Rental
		u.Totals.Food += r.Food
		u.Totals.DailyRental += r.DailyRental
		u.Totals.Membership += r.Membership
		u.Totals.Game += r.Game
		u.Totals.RentalTrx += r.RentalTrx
		u.Totals.FoodTrx += r.FoodTrx
		u.Totals.DailyRentalTrx += r.DailyRentalTrx
		u.Totals.MembershipTrx += r.MembershipTrx
		u.Totals.GameTrx += r.GameTrx
	}
	u.Totals.Total = u.Totals.Rental + u.Totals.Food + u.Totals.DailyRental + u.Totals.Membership + u.Totals.Game
	u.Totals.TotalTrx = u.Totals.RentalTrx + u.Totals.FoodTrx + u.Totals.DailyRentalTrx + u.Totals.MembershipTrx + u.Totals.GameTrx
	u.Totals.DepositStatus = staffDepositStatus(u.Totals.CashRevenue, u.Totals.DepositedCash)
}

// GetDepositReport godoc
// @Summary      Laporan setoran rental & makanan
// @Description  Rekap kas tunai, setoran kasir, setoran admin, saldo belum disetor, dan rincian setiap setoran.
// @Tags         Laporan
// @Produce      json
// @Security     BearerAuth
// @Param        startDate  query  string  false  "Tanggal mulai (YYYY-MM-DD)"
// @Param        endDate    query  string  false  "Tanggal akhir (YYYY-MM-DD)"
// @Param        type       query  string  false  "rental|food (kosong = keduanya)"
// @Success      200  {object}  response.Response{data=entity.DepositReport}
// @Router       /api/v1/reports/deposits [get]
func (h *ReportHandler) GetDepositReport(c *fiber.Ctx) error {
	loc := reportLocation()
	now := time.Now().In(loc)
	startDate := c.Query("startDate", "")
	endDate := c.Query("endDate", "")
	if startDate == "" {
		startDate = now.AddDate(0, 0, -30).Format("2006-01-02")
	}
	if endDate == "" {
		endDate = now.Format("2006-01-02")
	}
	start, err := time.ParseInLocation("2006-01-02", startDate, loc)
	if err != nil {
		return response.BadRequest(c, "Tanggal mulai tidak valid")
	}
	end, err := time.ParseInLocation("2006-01-02", endDate, loc)
	if err != nil {
		return response.BadRequest(c, "Tanggal akhir tidak valid")
	}
	if end.Before(start) {
		return response.BadRequest(c, "Tanggal akhir harus setelah tanggal mulai")
	}
	endExclusive := end.AddDate(0, 0, 1)

	depositType := c.Query("type", "")
	if depositType != "" && depositType != "rental" && depositType != "food" {
		return response.BadRequest(c, "Jenis setoran harus rental atau food")
	}

	var deposits []entity.DepositReportRow
	if err := h.db.WithContext(c.Context()).Raw(
		"SELECT * FROM "+spname.Ident("DepositReportRows")+"(?, ?, ?)",
		start, endExclusive, depositType,
	).Scan(&deposits).Error; err != nil {
		return response.BadRequest(c, err.Error())
	}
	if deposits == nil {
		deposits = []entity.DepositReportRow{}
	}

	var handovers []entity.DepositHandoverRow
	if err := h.db.WithContext(c.Context()).Raw(
		"SELECT * FROM "+spname.Ident("DepositReportHandovers")+"(?, ?)",
		start, endExclusive,
	).Scan(&handovers).Error; err != nil {
		return response.BadRequest(c, err.Error())
	}
	if handovers == nil {
		handovers = []entity.DepositHandoverRow{}
	}

	report := entity.DepositReport{
		Period: entity.ReportPeriod{
			StartDate: startDate,
			EndDate:   endDate,
			TotalDays: int(end.Sub(start).Hours()/24) + 1,
		},
		Summary: entity.DepositReportSummary{
			Rental: h.depositTypeSummary(c.Context(), "rental", start, endExclusive),
			Food:   h.depositTypeSummary(c.Context(), "food", start, endExclusive),
		},
		Deposits:    deposits,
		Handovers:   handovers,
		GeneratedAt: time.Now(),
	}
	return response.OK(c, "Laporan setoran berhasil diambil", report)
}

func (h *ReportHandler) depositTypeSummary(ctx context.Context, depositType string, start, end time.Time) entity.DepositReportTypeSummary {
	var row struct {
		CashRevenue      float64 `gorm:"column:cash_revenue"`
		CashierDeposits  float64 `gorm:"column:cashier_deposits"`
		AdminDeposits    float64 `gorm:"column:admin_deposits"`
		PendingDeposits  float64 `gorm:"column:pending_deposits"`
		Outstanding      float64 `gorm:"column:outstanding"`
		CashierConfirmed int     `gorm:"column:cashier_confirmed"`
		AdminConfirmed   int     `gorm:"column:admin_confirmed"`
		PendingCount     int     `gorm:"column:pending_count"`
	}
	_ = h.db.WithContext(ctx).Raw(
		"SELECT * FROM "+spname.Ident("DepositReportSummary")+"(?, ?, ?)",
		depositType, start, end,
	).Scan(&row).Error
	return entity.DepositReportTypeSummary{
		CashRevenue:      row.CashRevenue,
		CashierDeposits:  row.CashierDeposits,
		AdminDeposits:    row.AdminDeposits,
		PendingDeposits:  row.PendingDeposits,
		Outstanding:      row.Outstanding,
		AdminOutstanding: h.adminOutstanding(ctx, depositType, end),
		CashierConfirmed: row.CashierConfirmed,
		AdminConfirmed:   row.AdminConfirmed,
		PendingCount:     row.PendingCount,
	}
}

// adminOutstanding menghitung kewajiban setoran admin: tunai milik admin
// yang belum masuk setoran + setoran kasir confirmed yang belum diteruskan
// admin ke superadmin. Ini angka yang sama dengan tombol "Setor Semua".
func (h *ReportHandler) adminOutstanding(ctx context.Context, depositType string, end time.Time) float64 {
	type amountRow struct {
		Amount float64 `gorm:"column:amount"`
	}
	var adminIDs []uuid.UUID
	_ = h.db.WithContext(ctx).Model(&entity.User{}).
		Where("role = ?", entity.UserRoleAdmin).
		Pluck("id", &adminIDs).Error

	var total float64
	for _, adminID := range adminIDs {
		var rows []amountRow
		if err := h.db.WithContext(ctx).Raw(
			"SELECT * FROM "+spname.Ident("DepositSources")+"(?, ?, ?, ?, ?)",
			depositType, adminID, time.Time{}, end, true,
		).Scan(&rows).Error; err == nil {
			for _, r := range rows {
				total += r.Amount
			}
		}
	}

	var cashierRows []amountRow
	if err := h.db.WithContext(ctx).Raw(
		"SELECT * FROM "+spname.Ident("DepositCashierSources")+"(?, ?, ?, ?)",
		depositType, time.Time{}, end, true,
	).Scan(&cashierRows).Error; err == nil {
		for _, r := range cashierRows {
			total += r.Amount
		}
	}
	return total
}
