package entity

import (
	"time"

	"github.com/google/uuid"
)

// ConsoleType mendefinisikan jenis konsol (nilai referensi, tidak dibatasi di DB)
type ConsoleType string

const (
	ConsoleTypePS3       ConsoleType = "PS3"
	ConsoleTypePS4       ConsoleType = "PS4"
	ConsoleTypePS5       ConsoleType = "PS5"
	ConsoleTypeAndroidTV ConsoleType = "AndroidTV"
	ConsoleTypeSwitch    ConsoleType = "Switch"
)

// ConsoleStatus mendefinisikan status ketersediaan konsol
type ConsoleStatus string

const (
	ConsoleStatusAvailable   ConsoleStatus = "available"   // siap disewa / TV mati
	ConsoleStatusInUse       ConsoleStatus = "in_use"      // sedang aktif / TV menyala
	ConsoleStatusMaintenance ConsoleStatus = "maintenance" // sedang diperbaiki
)

// ScreenStatus mendefinisikan status layar TV
type ScreenStatus string

const (
	ScreenStatusOn  ScreenStatus = "on"
	ScreenStatusOff ScreenStatus = "off"
)

// Console merepresentasikan unit konsol / TV Android yang tersedia untuk disewa
type Console struct {
	ID          uuid.UUID   `json:"id"                     gorm:"type:uuid;primaryKey;default:uuid_generate_v4()"`
	Name        string      `json:"name"                   gorm:"not null;size:100"`
	ConsoleType ConsoleType `json:"consoleType"            gorm:"not null;size:15"`
	IPAddress   *string     `json:"ipAddress,omitempty"    gorm:"size:50"`
	// DeviceID = identitas TV yang terhubung ke konsol ini, diisi saat pairing.
	// NULL berarti belum ada TV yang dihubungkan.
	DeviceID *uuid.UUID `json:"deviceId,omitempty"     gorm:"type:uuid"`
	// DeviceSecretHash = SHA-256 secret perangkat. Disembunyikan dari JSON.
	DeviceSecretHash string        `json:"-" gorm:"size:64"`
	ADBPort          int           `json:"adbPort,omitempty"      gorm:"default:5555"`
	MACAddress       *string       `json:"macAddress,omitempty"   gorm:"size:20"`
	Status           ConsoleStatus `json:"status"                 gorm:"not null;default:'available';size:20"`
	ScreenStatus     ScreenStatus  `json:"screenStatus"           gorm:"not null;default:'off';size:20"`
	// ManualLive = TV sengaja dinyalakan admin TANPA sesi (live manual)
	// untuk mematikan konsol/PS. Client menampilkan HDMI tanpa UI.
	ManualLive   bool    `json:"manualLive" gorm:"not null;default:false"`
	PricePerHour float64 `json:"pricePerHour"           gorm:"not null;type:numeric(10,2)"`
	DailyPrice   float64 `json:"dailyPrice"             gorm:"not null;default:0;type:numeric(10,2)"`
	// IncludedSticks = jumlah stik/controller yang sudah termasuk dalam sewa.
	IncludedSticks int `json:"includedSticks" gorm:"not null;default:2"`
	// SetupGraceEnabled / SetupGraceMinutes = override toleransi awal sesi
	// khusus konsol ini. NULL = ikuti pengaturan global.
	SetupGraceEnabled *bool `json:"setupGraceEnabled,omitempty" gorm:"column:setup_grace_enabled"`
	SetupGraceMinutes *int  `json:"setupGraceMinutes,omitempty" gorm:"column:setup_grace_minutes"`
	// PricingTiers — tarif bertingkat (JSONB). Kosong/null = pakai pricePerHour flat.
	// Format: [{"startMinute":0,"endMinute":60,"price":9000},{"startMinute":60,"endMinute":null,"price":8000}]
	// startMinute: menit mulai tier (inklusif). endMinute: menit akhir (eksklusif), null=unlimited.
	// price: harga per JAM untuk tier tersebut.
	// Contoh di atas: jam pertama Rp 9000/jam, jam kedua dst Rp 8000/jam → 90 menit = Rp 9000 + Rp 4000 = Rp 13000
	PricingTiers PricingTierList `json:"pricingTiers,omitempty"  gorm:"type:jsonb;default:'[]';serializer:json"`
	Description  string          `json:"description,omitempty" gorm:"type:text"`
	LastSeenAt   *time.Time      `json:"lastSeenAt,omitempty"`
	CreatedAt    time.Time       `json:"createdAt"              gorm:"autoCreateTime"`
	UpdatedAt    time.Time       `json:"updatedAt"              gorm:"autoUpdateTime"`
}

func (Console) TableName() string { return "consoles" }

// IsAvailable mengecek apakah konsol dapat disewa
func (c *Console) IsAvailable() bool {
	return c.Status == ConsoleStatusAvailable
}
