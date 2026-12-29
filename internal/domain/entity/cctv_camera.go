package entity

import (
	"time"

	"github.com/google/uuid"
)

// CCTVCamera adalah konfigurasi satu kamera IP yang dipantau dari menu CCTV.
//
// Password disimpan di PasswordEnc (terenkripsi AES-GCM) dan tidak pernah
// diekspos lewat JSON. Client hanya menerima HasPassword pada DTO handler.
type CCTVCamera struct {
	ID          uuid.UUID `gorm:"type:uuid;primaryKey;default:uuid_generate_v4()" json:"id"`
	Name        string    `gorm:"size:100;not null" json:"name"`
	Location    string    `gorm:"size:150;not null;default:''" json:"location"`
	Host        string    `gorm:"size:255;not null" json:"host"`
	Port        int       `gorm:"not null;default:554" json:"port"`
	Username    string    `gorm:"size:100;not null;default:''" json:"username"`
	PasswordEnc string    `gorm:"column:password_enc;type:text;not null;default:''" json:"-"`
	StreamPath  string    `gorm:"column:stream_path;size:255;not null;default:'/onvif1'" json:"streamPath"`
	Enabled     bool      `gorm:"not null;default:true" json:"enabled"`
	SortOrder   int       `gorm:"column:sort_order;not null;default:0" json:"sortOrder"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

func (CCTVCamera) TableName() string { return "cctv_cameras" }
