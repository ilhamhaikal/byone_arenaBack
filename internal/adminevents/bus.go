// Package adminevents menyediakan bus event ringan untuk aplikasi admin.
//
// Server mem-publish "ada data berubah" setelah request mutasi berhasil.
// Aplikasi admin yang terhubung lewat WebSocket menerima sinyal ini lalu
// memuat ulang data yang sedang tampil. Dengan begitu tidak perlu polling
// terus-menerus ketika tidak ada perubahan.
package adminevents

import (
	"sync"
	"time"
)

// Topik event. Frontend memakai topik untuk memilih layar yang perlu refresh.
const (
	TopicDashboard = "dashboard"
	TopicDeposits  = "deposits"
	TopicReports   = "reports"
	TopicConsoles  = "consoles"
	TopicUsers     = "users"
	TopicCCTV      = "cctv"
)

// Tipe event.
const (
	TypeDataChanged = "DATA_CHANGED"
	TypePing        = "PING"
	TypeConnected   = "CONNECTED"
)

// Event adalah sinyal ringan, bukan data bisnis. Payload sengaja tidak memuat
// data sensitif; client hanya perlu tahu topik apa yang berubah.
type Event struct {
	Type      string    `json:"type"`
	Topics    []string  `json:"topics,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}

// Bus adalah pub/sub in-memory. Aman dipakai bersamaan.
type Bus struct {
	mu          sync.RWMutex
	subscribers map[chan Event]struct{}
}

// New membuat bus kosong.
func New() *Bus {
	return &Bus{subscribers: make(map[chan Event]struct{})}
}

// Subscribe mendaftarkan satu subscriber. Panggil cancel saat koneksi tutup.
func (b *Bus) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 32)
	b.mu.Lock()
	b.subscribers[ch] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			b.mu.Lock()
			if _, ok := b.subscribers[ch]; ok {
				delete(b.subscribers, ch)
				close(ch)
			}
			b.mu.Unlock()
		})
	}
	return ch, cancel
}

// Publish mengirim satu event ke semua subscriber tanpa memblokir. Event yang
// tidak sempat masuk buffer dibuang; client akan menyusul pada event berikutnya
// atau saat reconnect.
func (b *Bus) Publish(topics ...string) {
	if b == nil || len(topics) == 0 {
		return
	}
	unique := make([]string, 0, len(topics))
	seen := make(map[string]struct{}, len(topics))
	for _, topic := range topics {
		if topic == "" {
			continue
		}
		if _, ok := seen[topic]; ok {
			continue
		}
		seen[topic] = struct{}{}
		unique = append(unique, topic)
	}
	if len(unique) == 0 {
		return
	}
	ev := Event{Type: TypeDataChanged, Topics: unique, Timestamp: time.Now()}

	b.mu.RLock()
	defer b.mu.RUnlock()
	for ch := range b.subscribers {
		select {
		case ch <- ev:
		default:
		}
	}
}
