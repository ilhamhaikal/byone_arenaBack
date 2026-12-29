package websocket

import (
	"encoding/json"
	"sync"
	"time"

	"byone-arena/internal/adminevents"

	"github.com/gofiber/contrib/websocket"
	"go.uber.org/zap"
)

// AdminEventHandler menyiarkan sinyal perubahan data ke aplikasi admin.
//
// Berbeda dari hub TV, handler ini tidak mengirim data bisnis — hanya tipe
// event dan topik. Frontend memakai sinyal ini untuk memuat ulang layar yang
// sedang aktif, sehingga tidak perlu polling terus-menerus.
type AdminEventHandler struct {
	bus *adminevents.Bus
	log *zap.Logger
}

// NewAdminEventHandler membuat handler event admin.
func NewAdminEventHandler(bus *adminevents.Bus, log *zap.Logger) *AdminEventHandler {
	return &AdminEventHandler{bus: bus, log: log}
}

// Handle menjalankan satu koneksi WebSocket admin sampai client disconnect.
func (h *AdminEventHandler) Handle(conn *websocket.Conn) {
	if h == nil || h.bus == nil {
		_ = conn.Close()
		return
	}
	events, cancel := h.bus.Subscribe()
	defer cancel()

	done := make(chan struct{})
	var doneOnce sync.Once
	closeDone := func() { doneOnce.Do(func() { close(done) }) }

	var connOnce sync.Once
	closeConn := func() { connOnce.Do(func() { _ = conn.Close() }) }

	// Satu-satunya goroutine yang menulis ke koneksi. Ini mencegah panic
	// "concurrent write" yang bisa terjadi bila pembaca ikut membalas PING.
	go func() {
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case ev, ok := <-events:
				if !ok {
					closeDone()
					closeConn()
					return
				}
				data, err := json.Marshal(ev)
				if err != nil {
					continue
				}
				if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
					closeDone()
					closeConn()
					return
				}
			case <-ticker.C:
				ping, _ := json.Marshal(adminevents.Event{
					Type:      adminevents.TypePing,
					Timestamp: time.Now(),
				})
				if err := conn.WriteMessage(websocket.TextMessage, ping); err != nil {
					closeDone()
					closeConn()
					return
				}
			case <-done:
				return
			}
		}
	}()

	// Pembaca hanya bertugas mendeteksi disconnect. Pesan dari client
	// (mis. PING) diabaikan; heartbeat server sudah menjaga koneksi tetap hidup.
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			break
		}
	}

	closeDone()
	closeConn()
	if h.log != nil {
		h.log.Debug("Koneksi event admin ditutup")
	}
}
