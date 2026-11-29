package middleware

import (
	"strings"

	"byone-arena/internal/license"
	"byone-arena/pkg/response"

	"github.com/gofiber/fiber/v2"
)

// licenseAccessAllowed adalah endpoint yang tetap boleh dipanggil sebelum
// lisensi aktif: login/profil, pengelolaan lisensi, dan ganti password awal.
func licenseAccessAllowed(path string) bool {
	path = strings.TrimRight(path, "/")
	for _, prefix := range []string{
		"/api/v1/license/",
		"/api/v1/auth/",
		"/api/v1/users/change-password",
	} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// licenseClosingAllowed memungkinkan penutupan operasional saat lisensi sudah
// tidak aktif (expired/suspended/revoked), tanpa membuka menu baru.
func licenseClosingAllowed(path string) bool {
	path = strings.TrimRight(path, "/")
	for _, prefix := range []string{"/api/v1/payments", "/api/v1/shifts", "/api/v1/devices/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	for _, suffix := range []string{"/end", "/cancel", "/return"} {
		if strings.HasSuffix(path, suffix) {
			return true
		}
	}
	return false
}

// LicenseGate memblokir operasi tulis baru saat lisensi tidak mengizinkan
// operasional (expired/none/invalid/suspended/revoked), tetapi tetap
// mengizinkan pembacaan data dan operasi penutupan.
func LicenseGate(svc *license.Service) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if svc == nil {
			return c.Next()
		}
		if c.Method() == fiber.MethodOptions {
			return c.Next()
		}
		st := svc.Status(c.Context())
		if st.CanStartBusiness {
			return c.Next()
		}
		if licenseAccessAllowed(c.Path()) {
			return c.Next()
		}
		switch st.State {
		case license.StateExpired, license.StateSuspended, license.StateRevoked, license.StateInactive:
			if licenseClosingAllowed(c.Path()) {
				return c.Next()
			}
		}
		return response.ForbiddenCode(c, "LICENSE_REQUIRED", st.Message)
	}
}

// RequireValidLicense dipakai pada endpoint publik yang dipakai TV/perangkat
// (WebSocket, overview, pairing). Instalasi APK tetap boleh, tetapi pemakaian
// API ditolak saat lisensi server billing tidak valid.
func RequireValidLicense(svc *license.Service) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if svc == nil {
			return c.Next()
		}
		st := svc.Status(c.Context())
		if st.CanStartBusiness {
			return c.Next()
		}
		return response.ForbiddenCode(c, "LICENSE_REQUIRED", st.Message)
	}
}
