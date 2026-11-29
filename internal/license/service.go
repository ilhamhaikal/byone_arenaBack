// Package license mengelola status lisensi server: memuat lisensi aktif,
// memverifikasi tanda tangannya, menghitung unit terpakai, menangani aktivasi
// dan menyimpan riwayat. Semua akses database lewat stored procedure.
package license

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"byone-arena/pkg/hardware"
	"byone-arena/pkg/licensekey"
	"byone-arena/pkg/spname"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// State lisensi yang dikirim ke frontend.
const (
	StateActive    = "active"    // aktif, sisa > 30 hari
	StateExpiring  = "expiring"  // aktif, sisa <= 30 hari
	StateGrace     = "grace"     // sudah lewat expiry, masih masa tenggang
	StateExpired   = "expired"   // lewat masa tenggang → read-only
	StateTrial     = "trial"     // belum ada lisensi, masih masa uji coba
	StateNone      = "none"      // belum ada lisensi & uji coba habis
	StateInvalid   = "invalid"   // lisensi ada tapi gagal verifikasi
	StateSuspended = "suspended" // ditangguhkan vendor lewat heartbeat
	StateRevoked   = "revoked"   // dicabut vendor lewat heartbeat
	StateInactive  = "inactive"  // aktivasi perangkat tidak aktif lagi
)

// ErrNeedsConfirmation dikembalikan bila lisensi baru menurunkan masa berlaku
// atau jumlah unit dan admin belum menyetujuinya.
var ErrNeedsConfirmation = errors.New("perlu konfirmasi")

// Status adalah ringkasan lisensi untuk UI & penegakan.
type Status struct {
	State            string     `json:"state"`
	Plan             string     `json:"plan"`
	Customer         string     `json:"customer"`
	LicenseID        string     `json:"licenseId"`
	MaxUnits         int        `json:"maxUnits"` // 0 = unlimited
	UnitsUsed        int        `json:"unitsUsed"`
	ExpiresAt        *time.Time `json:"expiresAt,omitempty"`
	DaysLeft         int        `json:"daysLeft"`
	GraceDays        int        `json:"graceDays"`
	InstanceID       string     `json:"instanceId"`
	HardwareID       string     `json:"hardwareId"`
	TrialDaysLeft    int        `json:"trialDaysLeft"`
	CanStartBusiness bool       `json:"canStartBusiness"`
	CanBindUnit      bool       `json:"canBindUnit"`
	CanAddUnit       bool       `json:"canAddUnit"`
	ExpiringSoon     bool       `json:"expiringSoon"`
	Message          string     `json:"message"`
	Warnings         []string   `json:"warnings,omitempty"`
}

// HistoryRow satu baris riwayat lisensi.
type HistoryRow struct {
	ID          uuid.UUID  `json:"id"          gorm:"column:id"`
	LicenseID   string     `json:"licenseId"   gorm:"column:license_id"`
	Customer    string     `json:"customer"    gorm:"column:customer"`
	Plan        string     `json:"plan"        gorm:"column:plan"`
	MaxUnits    int        `json:"maxUnits"    gorm:"column:max_units"`
	IssuedAt    *time.Time `json:"issuedAt"    gorm:"column:issued_at"`
	ExpiresAt   time.Time  `json:"expiresAt"   gorm:"column:expires_at"`
	ActivatedAt time.Time  `json:"activatedAt" gorm:"column:activated_at"`
	IsActive    bool       `json:"isActive"    gorm:"column:is_active"`
}

type activeRow struct {
	ID          uuid.UUID  `gorm:"column:id"`
	LicenseKey  string     `gorm:"column:license_key"`
	LicenseID   string     `gorm:"column:license_id"`
	Customer    string     `gorm:"column:customer"`
	Plan        string     `gorm:"column:plan"`
	MaxUnits    int        `gorm:"column:max_units"`
	IssuedAt    *time.Time `gorm:"column:issued_at"`
	ExpiresAt   time.Time  `gorm:"column:expires_at"`
	InstanceID  uuid.UUID  `gorm:"column:instance_id"`
	ActivatedAt time.Time  `gorm:"column:activated_at"`
	IsActive    bool       `gorm:"column:is_active"`
	RawPayload  []byte     `gorm:"column:raw_payload"`
}

type identityRow struct {
	ID        uuid.UUID `gorm:"column:id"`
	CreatedAt time.Time `gorm:"column:created_at"`
}

type unitsRow struct {
	Units int `gorm:"column:units"`
}

// Service mengelola lisensi. Aman dipakai bersamaan (cache internal).
type Service struct {
	db         *gorm.DB
	publicKey  ed25519.PublicKey
	trialDays  int
	trialUnits int
	graceDays  int
	ttl        time.Duration

	mu       sync.RWMutex
	cached   *Status
	cachedAt time.Time

	vendor         VendorAPI
	appVersion     string
	heartbeatEvery time.Duration
	onlineMu       sync.Mutex
	pendingOnline  *pendingOnlineActivation

	// Status remote dari heartbeat disimpan di memori. Database billing hanya
	// menyimpan token lisensi, bukan state operasional lisensi.
	remoteMu        sync.RWMutex
	remoteState     string
	remoteMessage   string
	lastHeartbeatAt *time.Time
}

// NewService membuat service lisensi.
func NewService(db *gorm.DB, pub ed25519.PublicKey, trialDays, trialUnits, graceDays int) *Service {
	if trialDays <= 0 {
		trialDays = 14
	}
	if trialUnits <= 0 {
		trialUnits = 2
	}
	if graceDays < 0 {
		graceDays = 14
	}
	return &Service{
		db:         db,
		publicKey:  pub,
		trialDays:  trialDays,
		trialUnits: trialUnits,
		graceDays:  graceDays,
		ttl:        60 * time.Second,
	}
}

func (s *Service) invalidate() {
	s.mu.Lock()
	s.cached = nil
	s.mu.Unlock()
}

// Status mengembalikan status lisensi (di-cache 60 detik).
func (s *Service) Status(ctx context.Context) *Status {
	s.mu.RLock()
	if s.cached != nil && time.Since(s.cachedAt) < s.ttl {
		cp := *s.cached
		cp.Warnings = append([]string(nil), s.cached.Warnings...)
		s.mu.RUnlock()
		// Jumlah konsol bisa berubah karena input langsung ke database.
		// Selalu baca ulang angka unit agar over-quota tidak tertahan cache.
		cp.UnitsUsed = s.unitsUsed(ctx)
		applyUnitLimit(&cp)
		return &cp
	}
	s.mu.RUnlock()

	st := s.load(ctx)

	s.mu.Lock()
	s.cached = st
	s.cachedAt = time.Now()
	s.mu.Unlock()

	cp := *st
	return &cp
}

func (s *Service) identity(ctx context.Context) identityRow {
	var r identityRow
	if s.db == nil {
		return r
	}
	_ = s.db.WithContext(ctx).Raw(
		"SELECT * FROM " + spname.Ident("GetOrCreateServerIdentity") + "()").Scan(&r).Error
	return r
}

func (s *Service) unitsUsed(ctx context.Context) int {
	if s.db == nil {
		return 0
	}
	// Hitung langsung dari tabel, bukan dari stored procedure. Client yang
	// memiliki akses database bisa mengganti isi function, tetapi perubahan
	// jumlah baris tetap terlihat oleh aplikasi.
	var count int64
	if err := s.db.WithContext(ctx).Table("consoles").Count(&count).Error; err != nil {
		return 0
	}
	return int(count)
}

func (s *Service) load(ctx context.Context) *Status {
	st := &Status{State: StateNone, GraceDays: s.graceDays, HardwareID: hardware.ID()}

	if s.db == nil {
		st.State = StateInvalid
		st.Message = "Database tidak tersedia sehingga lisensi tidak dapat diperiksa."
		return st
	}

	ident := s.identity(ctx)
	st.InstanceID = ident.ID.String()
	st.UnitsUsed = s.unitsUsed(ctx)
	now := time.Now()

	var row activeRow
	if err := s.db.WithContext(ctx).Raw(
		"SELECT * FROM " + spname.Ident("GetActiveLicense") + "()").Scan(&row).Error; err != nil {
		st.State = StateInvalid
		st.Message = "Gagal membaca data lisensi."
		return st
	}

	// Belum ada lisensi → masa uji coba.
	if row.ID == uuid.Nil {
		if ident.CreatedAt.IsZero() {
			ident.CreatedAt = now
		}
		trialEnd := ident.CreatedAt.AddDate(0, 0, s.trialDays)
		st.Plan = "TRIAL"
		st.MaxUnits = s.trialUnits
		if now.Before(trialEnd) {
			left := int(math.Ceil(trialEnd.Sub(now).Hours() / 24))
			if left < 0 {
				left = 0
			}
			st.State = StateTrial
			st.TrialDaysLeft = left
			// Lisensi harus diaktifkan sebelum menu operasional dapat dipakai.
			st.CanStartBusiness = false
			st.CanAddUnit = false
			st.CanBindUnit = false
			st.Message = "Lisensi belum aktif. Aktifkan lisensi terlebih dahulu untuk menggunakan aplikasi."
			applyUnitLimit(st)
		} else {
			st.State = StateNone
			st.Message = "Belum ada lisensi. Impor file lisensi untuk melanjutkan."
		}
		return st
	}

	// Ada lisensi → wajib lolos verifikasi tanda tangan.
	if len(s.publicKey) != ed25519.PublicKeySize {
		st.State = StateInvalid
		st.Message = "Public key lisensi belum dikonfigurasi pada server."
		return st
	}
	p, err := licensekey.Verify(row.LicenseKey, s.publicKey)
	if err != nil {
		st.State = StateInvalid
		st.Message = "Lisensi tidak valid: " + err.Error()
		return st
	}
	if err := licensekey.ValidateStructure(p, ident.ID); err != nil {
		st.State = StateInvalid
		st.Message = "Lisensi tidak valid: " + err.Error()
		return st
	}
	if err := licensekey.ValidateHardware(p, st.HardwareID); err != nil {
		st.State = StateInvalid
		st.Message = "Lisensi tidak valid: " + err.Error()
		return st
	}

	// Gunakan nilai dari payload bertanda tangan, BUKAN kolom DB, agar
	// perubahan pada database tidak bisa menaikkan unit/masa berlaku.
	st.LicenseID = p.LicenseID
	st.Customer = p.Customer
	st.Plan = p.Plan
	st.MaxUnits = p.MaxUnits
	graceDays := s.graceDays
	if p.GraceDays > 0 {
		graceDays = p.GraceDays
	}
	st.GraceDays = graceDays
	exp := p.ExpiresAt
	st.ExpiresAt = &exp

	// State remote berasal dari heartbeat dan disimpan di memori proses.
	remoteState, remoteMessage, lastHeartbeat := s.remoteStatus()
	if lastHeartbeat != nil && now.Add(24*time.Hour).Before(*lastHeartbeat) {
		st.State = StateInvalid
		st.Message = "Waktu sistem terdeteksi mundur. Perbaiki jam server lalu coba lagi."
		return st
	}
	switch strings.ToLower(strings.TrimSpace(remoteState)) {
	case StateSuspended:
		st.State = StateSuspended
		st.Message = "Lisensi ditangguhkan oleh vendor. Hubungi admin ByoneBilling."
		return st
	case StateRevoked:
		st.State = StateRevoked
		st.Message = "Lisensi telah dicabut oleh vendor. Hubungi admin ByoneBilling."
		return st
	case StateInactive:
		st.State = StateInactive
		st.Message = "Aktivasi perangkat ini tidak aktif lagi. Lakukan aktivasi ulang."
		return st
	case StateInvalid:
		st.State = StateInvalid
		if remoteMessage != "" {
			st.Message = remoteMessage
		} else {
			st.Message = "Lisensi tidak valid menurut license server vendor."
		}
		return st
	case StateExpired:
		st.State = StateExpired
		if remoteMessage != "" {
			st.Message = remoteMessage
		} else {
			st.Message = "Lisensi sudah berakhir menurut license server vendor."
		}
		return st
	}

	switch {
	case now.After(p.ExpiresAt.AddDate(0, 0, graceDays)):
		st.State = StateExpired
		st.Message = fmt.Sprintf(
			"Lisensi berakhir pada %s. Perpanjang lisensi untuk melanjutkan.",
			p.ExpiresAt.Format("02-01-2006"))

	case now.After(p.ExpiresAt):
		graceLeft := int(math.Ceil(
			p.ExpiresAt.AddDate(0, 0, graceDays).Sub(now).Hours() / 24))
		if graceLeft < 0 {
			graceLeft = 0
		}
		st.State = StateGrace
		st.CanStartBusiness = true
		st.CanAddUnit = unitsAvailable(st.MaxUnits, st.UnitsUsed)
		st.CanBindUnit = unitsBindable(st.MaxUnits, st.UnitsUsed)
		st.Message = fmt.Sprintf(
			"Lisensi sudah berakhir. Masa tenggang %d hari lagi.", graceLeft)

	default:
		left := int(math.Ceil(p.ExpiresAt.Sub(now).Hours() / 24))
		if left < 0 {
			left = 0
		}
		st.DaysLeft = left
		st.CanStartBusiness = true
		st.CanAddUnit = unitsAvailable(st.MaxUnits, st.UnitsUsed)
		st.CanBindUnit = unitsBindable(st.MaxUnits, st.UnitsUsed)
		if left <= 30 {
			st.State = StateExpiring
			st.ExpiringSoon = true
			st.Message = fmt.Sprintf(
				"Lisensi berakhir dalam %d hari (%s). Segera perpanjang.",
				left, p.ExpiresAt.Format("02-01-2006"))
		} else {
			st.State = StateActive
			st.Message = fmt.Sprintf("Lisensi aktif sampai %s.",
				p.ExpiresAt.Format("02-01-2006"))
		}
	}

	applyUnitLimit(st)
	return st
}

func (s *Service) remoteStatus() (string, string, *time.Time) {
	s.remoteMu.RLock()
	defer s.remoteMu.RUnlock()
	var at *time.Time
	if s.lastHeartbeatAt != nil {
		cp := *s.lastHeartbeatAt
		at = &cp
	}
	return s.remoteState, s.remoteMessage, at
}

func (s *Service) setRemoteStatus(state, message string, at time.Time) {
	s.remoteMu.Lock()
	s.remoteState = state
	s.remoteMessage = message
	s.lastHeartbeatAt = &at
	s.remoteMu.Unlock()
}

func (s *Service) clearRemoteStatus() {
	s.remoteMu.Lock()
	s.remoteState = ""
	s.remoteMessage = ""
	s.lastHeartbeatAt = nil
	s.remoteMu.Unlock()
}

// applyUnitLimit menegakkan kuota konsol pada status yang akan dipakai UI dan
// middleware. Dipanggil juga untuk status dari cache agar perubahan langsung
// di database tidak bisa memakai kuota lama.
func applyUnitLimit(st *Status) {
	if st == nil {
		return
	}
	if st.MaxUnits <= 0 {
		st.CanAddUnit = st.CanStartBusiness
		st.CanBindUnit = st.CanStartBusiness
		return
	}
	st.CanAddUnit = st.CanStartBusiness && unitsAvailable(st.MaxUnits, st.UnitsUsed)
	st.CanBindUnit = st.CanStartBusiness && unitsBindable(st.MaxUnits, st.UnitsUsed)
	if st.UnitsUsed > st.MaxUnits {
		st.CanStartBusiness = false
		st.CanAddUnit = false
		st.CanBindUnit = false
		st.Message = fmt.Sprintf(
			"Jumlah konsol (%d) melebihi kuota lisensi (%d). Hapus konsol berlebih atau upgrade paket.",
			st.UnitsUsed, st.MaxUnits)
		st.Warnings = append(st.Warnings, st.Message)
		return
	}
	if st.UnitsUsed >= st.MaxUnits && st.CanStartBusiness {
		st.Warnings = append(st.Warnings, fmt.Sprintf(
			"Semua unit lisensi sudah terpakai (%d/%d).", st.UnitsUsed, st.MaxUnits))
	}
}

// unitsAvailable menentukan apakah satu unit baru (konsol) masih boleh dibuat.
func unitsAvailable(maxUnits, used int) bool {
	return maxUnits == 0 || used < maxUnits
}

// unitsBindable menentukan apakah unit yang SUDAH dibuat boleh dihubungkan ke TV.
// Menghubungkan TV tidak menambah jumlah unit, jadi batas atas memakai <=.
func unitsBindable(maxUnits, used int) bool {
	return maxUnits == 0 || used <= maxUnits
}

// EnsureCanAddUnit menolak pembuatan konsol baru bila kuota paket habis.
func (s *Service) EnsureCanAddUnit(ctx context.Context) error {
	st := s.Status(ctx)
	if !st.CanStartBusiness {
		return errors.New(st.Message)
	}
	used := s.unitsUsed(ctx)
	if !unitsAvailable(st.MaxUnits, used) {
		return fmt.Errorf(
			"Batas unit lisensi tercapai (%d/%d). Upgrade lisensi untuk menambah konsol.",
			used, st.MaxUnits)
	}
	return nil
}

// EnsureCanBindUnit menjaga kompatibilitas data lama yang jumlah konsolnya
// sudah melebihi kuota. Menghubungkan TV pada konsol yang sudah ada tidak
// menambah unit baru, sehingga batas tepat sama (==) tetap diizinkan.
func (s *Service) EnsureCanBindUnit(ctx context.Context) error {
	st := s.Status(ctx)
	if !st.CanStartBusiness {
		return errors.New(st.Message)
	}
	used := s.unitsUsed(ctx)
	if st.MaxUnits > 0 && used > st.MaxUnits {
		return fmt.Errorf(
			"Jumlah konsol melebihi kuota lisensi (%d/%d). Hapus konsol berlebih atau upgrade lisensi.",
			used, st.MaxUnits)
	}
	return nil
}

// EnsureCanStartBusiness menolak transaksi baru saat lisensi sudah berakhir.
func (s *Service) EnsureCanStartBusiness(ctx context.Context) error {
	st := s.Status(ctx)
	if !st.CanStartBusiness {
		return errors.New(st.Message)
	}
	return nil
}

// IsSignedToken mendeteksi format token .lic bertanda tangan (satu titik,
// tanpa spasi). Token seperti ini bisa diaktifkan offline tanpa internet.
func IsSignedToken(text string) bool {
	text = strings.TrimSpace(text)
	return strings.Count(text, ".") == 1 && !strings.ContainsAny(text, " \n\r\t")
}

// Activate memverifikasi dan menyimpan lisensi baru.
// Bila lisensi baru menurunkan masa berlaku/unit, perlu force=true.
func (s *Service) Activate(ctx context.Context, licenseText string, force bool) (*Status, []string, error) {
	if s.db == nil {
		return nil, nil, errors.New("database tidak tersedia")
	}
	if len(s.publicKey) != ed25519.PublicKeySize {
		return nil, nil, errors.New("public key lisensi belum dikonfigurasi pada server")
	}

	p, err := licensekey.Verify(licenseText, s.publicKey)
	if err != nil {
		return nil, nil, err
	}
	ident := s.identity(ctx)
	if ident.ID == uuid.Nil {
		return nil, nil, errors.New("gagal membaca identitas server")
	}
	if err := licensekey.ValidateStructure(p, ident.ID); err != nil {
		return nil, nil, err
	}
	if err := licensekey.ValidateHardware(p, hardware.ID()); err != nil {
		return nil, nil, err
	}

	now := time.Now()
	if !p.ExpiresAt.After(now) {
		return nil, nil, errors.New("lisensi sudah kedaluwarsa")
	}
	if p.IssuedAt.IsZero() {
		p.IssuedAt = now
	}

	// Bandingkan dengan lisensi aktif untuk mencegah penurunan tak sengaja.
	warnings := make([]string, 0, 3)
	var cur activeRow
	_ = s.db.WithContext(ctx).Raw(
		"SELECT * FROM " + spname.Ident("GetActiveLicense") + "()").Scan(&cur).Error

	if cur.ID != uuid.Nil && cur.ExpiresAt.After(now) {
		if p.ExpiresAt.Before(cur.ExpiresAt) {
			warnings = append(warnings, fmt.Sprintf(
				"Masa berlaku lisensi baru (%s) lebih pendek dari lisensi saat ini (%s); sisa waktu akan hilang.",
				p.ExpiresAt.Format("02-01-2006"), cur.ExpiresAt.Format("02-01-2006")))
		}
		if p.MaxUnits != 0 && cur.MaxUnits != 0 && p.MaxUnits < cur.MaxUnits {
			warnings = append(warnings, fmt.Sprintf(
				"Jumlah unit lisensi baru (%d) lebih sedikit dari lisensi saat ini (%d).",
				p.MaxUnits, cur.MaxUnits))
		}
	}

	used := s.unitsUsed(ctx)
	if p.MaxUnits > 0 && used > p.MaxUnits {
		warnings = append(warnings, fmt.Sprintf(
			"Saat ini %d TV terhubung, melebihi lisensi baru (%d unit). Lepaskan sebagian TV agar sesuai.",
			used, p.MaxUnits))
	}

	if len(warnings) > 0 && !force {
		return nil, warnings, ErrNeedsConfirmation
	}

	raw, _ := json.Marshal(p)
	var saved struct {
		ID uuid.UUID `gorm:"column:id"`
	}
	err = s.db.WithContext(ctx).Raw(
		"SELECT * FROM "+spname.Ident("SaveLicense")+
			"(?::text, ?::varchar, ?::varchar, ?::varchar, ?::int, ?::timestamptz, ?::timestamptz, ?::uuid, ?::jsonb)",
		licenseText, p.LicenseID, p.Customer, p.Plan, p.MaxUnits,
		p.IssuedAt, p.ExpiresAt, ident.ID, string(raw),
	).Scan(&saved).Error
	if err != nil {
		return nil, nil, fmt.Errorf("gagal menyimpan lisensi: %w", err)
	}

	detail, _ := json.Marshal(map[string]any{
		"plan":      p.Plan,
		"customer":  p.Customer,
		"maxUnits":  p.MaxUnits,
		"expiresAt": p.ExpiresAt,
		"parent":    p.ParentLicenseID,
	})
	_ = s.db.WithContext(ctx).Exec(
		"SELECT "+spname.Ident("LogLicenseEvent")+"(?::varchar, ?::varchar, ?::jsonb)",
		"activated", p.LicenseID, string(detail)).Error

	s.clearRemoteStatus()
	s.invalidate()
	return s.Status(ctx), warnings, nil
}

var licenseKeyPattern = regexp.MustCompile(`(?i)\bBYA(?:[\s-]?[A-Z0-9]{4}){5}\b`)

// ActivateOnline mewajibkan koneksi ke license server vendor saat impor
// file/kode lisensi atau perpanjangan. Dua format didukung:
//   - token .lic bertanda tangan (dipakai untuk menarik token terbaru via heartbeat)
//   - kunci lisensi BYA-... dari file teks vendor (ditukar menjadi token terbaru)
func (s *Service) ActivateOnline(ctx context.Context, licenseText string, force bool) (*Status, []string, error) {
	if !s.onlineEnabled() {
		return nil, nil, errors.New("impor/perpanjangan lisensi membutuhkan koneksi internet ke license server vendor")
	}
	ident := s.identity(ctx)
	if ident.ID == uuid.Nil {
		return nil, nil, errors.New("gagal membaca identitas server")
	}

	trimmed := strings.TrimSpace(licenseText)
	if trimmed == "" {
		return nil, nil, errors.New("lisensi kosong")
	}

	// Format 1: token bertanda tangan (.lic lama atau hasil aktivasi online).
	if strings.Count(trimmed, ".") == 1 && !strings.ContainsAny(trimmed, " \n\r\t") {
		p, err := licensekey.Verify(trimmed, s.publicKey)
		if err != nil {
			return nil, nil, err
		}
		if err := licensekey.ValidateStructure(p, ident.ID); err != nil {
			return nil, nil, err
		}
		result, err := s.vendor.Heartbeat(ctx, trimmed, ident.ID.String(), hardware.ID(), s.unitsUsed(ctx))
		if err != nil {
			return nil, nil, fmt.Errorf("perpanjangan membutuhkan koneksi internet ke license server: %w", err)
		}
		if !result.Valid {
			msg := result.Message
			if msg == "" {
				msg = "license server menolak lisensi ini"
			}
			return nil, nil, errors.New(msg)
		}
		if result.License == "" {
			return nil, nil, errors.New("license server tidak mengirim token terbaru")
		}
		return s.Activate(ctx, result.License, force)
	}

	// Format 2: file teks vendor / kode kunci lisensi.
	key := extractLicenseKey(trimmed)
	if key == "" {
		return nil, nil, errors.New("format lisensi tidak dikenali. Gunakan file .lic resmi dari vendor atau tempel kode lisensi BYA-...")
	}
	machineLabel, _ := os.Hostname()
	if strings.TrimSpace(machineLabel) == "" {
		machineLabel = "Server billing"
	}
	result, err := s.vendor.Activate(ctx, key, ident.ID.String(), hardware.ID(), machineLabel, runtime.GOOS+" "+runtime.GOARCH)
	if err != nil {
		var apiErr *VendorAPIError
		if errors.As(err, &apiErr) && apiErr.Message != "" {
			return nil, nil, fmt.Errorf("license server menolak lisensi: %s", apiErr.Message)
		}
		return nil, nil, fmt.Errorf("aktivasi/perpanjangan membutuhkan koneksi internet ke license server: %w", err)
	}
	if result.License == "" {
		return nil, nil, errors.New("license server tidak mengirim token lisensi")
	}
	return s.Activate(ctx, result.License, force)
}

// extractLicenseKey mengambil kunci BYA-... dari file teks vendor atau input
// yang ditempel pengguna. Kunci kanonik tanpa prefix juga diterima bila
// panjangnya tepat 20 karakter.
func extractLicenseKey(raw string) string {
	if match := licenseKeyPattern.FindString(raw); match != "" {
		return strings.ToUpper(strings.Join(strings.Fields(match), ""))
	}
	compact := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '-', '\t', '\n', '\r':
			return -1
		}
		return r
	}, strings.ToUpper(strings.TrimSpace(raw)))
	if len(compact) == 20 {
		for _, r := range compact {
			if !strings.ContainsRune("0123456789ABCDEFGHJKMNPQRSTVWXYZ", r) {
				return ""
			}
		}
		return compact
	}
	return ""
}

// History mengembalikan riwayat lisensi yang pernah diaktifkan.
func (s *Service) History(ctx context.Context, limit int) ([]HistoryRow, error) {
	if s.db == nil {
		return nil, errors.New("database tidak tersedia")
	}
	var rows []HistoryRow
	err := s.db.WithContext(ctx).Raw(
		"SELECT * FROM "+spname.Ident("LicenseHistory")+"(?)", limit).Scan(&rows).Error
	if rows == nil {
		rows = []HistoryRow{}
	}
	return rows, err
}
