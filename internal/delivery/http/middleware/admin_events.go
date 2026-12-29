package middleware

import (
	"strings"

	"byone-arena/internal/adminevents"

	"github.com/gofiber/fiber/v2"
)

// PublishAdminEvents mem-publish sinyal perubahan setelah request mutasi
// berhasil (2xx). Dengan middleware ini, handler baru otomatis ikut
// memberi tahu aplikasi admin tanpa harus menambah pemanggilan manual di
// setiap handler.
func PublishAdminEvents(bus *adminevents.Bus) fiber.Handler {
	return func(c *fiber.Ctx) error {
		err := c.Next()
		if bus == nil || err != nil {
			return err
		}
		switch c.Method() {
		case fiber.MethodGet, fiber.MethodHead, fiber.MethodOptions:
			return nil
		}
		status := c.Response().StatusCode()
		if status < 200 || status >= 300 {
			return nil
		}
		topics := adminEventTopics(c.Path())
		if len(topics) > 0 {
			bus.Publish(topics...)
		}
		return nil
	}
}

// adminEventTopics memetakan path API ke topik yang perlu di-refresh.
// Sengaja hanya sinyal topik, bukan data; client memilih layar yang aktif.
func adminEventTopics(path string) []string {
	p := strings.TrimPrefix(path, "/api/v1")
	switch {
	case strings.HasPrefix(p, "/deposits"), strings.HasPrefix(p, "/receivables"):
		return []string{adminevents.TopicDeposits, adminevents.TopicDashboard, adminevents.TopicReports}
	case strings.HasPrefix(p, "/payments"):
		return []string{adminevents.TopicDashboard, adminevents.TopicReports, adminevents.TopicDeposits}
	case strings.HasPrefix(p, "/sessions"):
		return []string{adminevents.TopicDashboard, adminevents.TopicReports, adminevents.TopicConsoles}
	case strings.HasPrefix(p, "/food-orders"):
		return []string{adminevents.TopicDashboard, adminevents.TopicReports}
	case strings.HasPrefix(p, "/daily-rentals"):
		return []string{adminevents.TopicDashboard, adminevents.TopicReports}
	case strings.HasPrefix(p, "/bookings"):
		return []string{adminevents.TopicDashboard, adminevents.TopicReports}
	case strings.HasPrefix(p, "/consoles"), strings.HasPrefix(p, "/devices"):
		return []string{adminevents.TopicConsoles, adminevents.TopicDashboard}
	case strings.HasPrefix(p, "/customers"):
		return []string{adminevents.TopicDashboard, adminevents.TopicReports}
	case strings.HasPrefix(p, "/promo-bonuses"):
		return []string{adminevents.TopicDashboard, adminevents.TopicReports}
	case strings.HasPrefix(p, "/vouchers"),
		strings.HasPrefix(p, "/discounts"),
		strings.HasPrefix(p, "/menus"),
		strings.HasPrefix(p, "/ingredients"),
		strings.HasPrefix(p, "/capital"),
		strings.HasPrefix(p, "/settings"),
		strings.HasPrefix(p, "/rental-packages"):
		return []string{adminevents.TopicReports}
	case strings.HasPrefix(p, "/users"):
		return []string{adminevents.TopicUsers}
	case strings.HasPrefix(p, "/cctv"):
		return []string{adminevents.TopicCCTV}
	case strings.HasPrefix(p, "/transaction-corrections"):
		return []string{adminevents.TopicDashboard, adminevents.TopicReports}
	case strings.HasPrefix(p, "/shifts"):
		return []string{adminevents.TopicDashboard, adminevents.TopicDeposits}
	default:
		return nil
	}
}
