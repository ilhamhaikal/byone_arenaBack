package main

// @title           Byone Arena API
// @version         1.1
// @description     API untuk sistem manajemen rental PlayStation Byone Arena. Mendukung realtime via WebSocket untuk aplikasi mobile dan TV Android.
// @termsOfService  http://swagger.io/terms/

// @contact.name   Byone Arena Support
// @contact.email  support@byone-arena.com

// @license.name  MIT
// @license.url   https://opensource.org/licenses/MIT

// @host      localhost:8081   (dev; saat runtime di-override sesuai PORT di .env)
// @BasePath  /

// @securityDefinitions.apikey  BearerAuth
// @in                          header
// @name                        Authorization
// @description                 Masukkan token JWT dengan format: Bearer {token}

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // zona waktu tetap tersedia saat build Windows tanpa tzdata sistem

	"byone-arena/internal/adminevents"
	"byone-arena/internal/cctv"
	"byone-arena/internal/correction"
	"byone-arena/internal/delivery/http/handler"
	"byone-arena/internal/delivery/http/router"
	wsHub "byone-arena/internal/delivery/websocket"
	"byone-arena/internal/deposit"
	"byone-arena/internal/discovery"
	"byone-arena/internal/domain/entity"
	"byone-arena/internal/janitor"
	"byone-arena/internal/license"
	"byone-arena/internal/receivable"
	pgRepo "byone-arena/internal/repository/postgres"
	"byone-arena/internal/usecase"
	"byone-arena/pkg/appdir"
	"byone-arena/pkg/config"
	"byone-arena/pkg/database"
	"byone-arena/pkg/licensekey"
	"byone-arena/pkg/logger"
	"byone-arena/pkg/spname"
	appValidator "byone-arena/pkg/validator"
	"byone-arena/pkg/version"

	docs "byone-arena/docs" // swagger docs

	"github.com/gofiber/fiber/v2"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// serviceName harus sama dengan nama service yang dibuat installer.
const serviceName = "ByoneArenaServer"

// cleanupStaleNotifications membersihkan notifikasi yang sudah tidak relevan saat server start
func cleanupStaleNotifications(db *gorm.DB, log *zap.Logger) {
	// 1. "Sesi Diperpanjang" — notifikasi transient, cleanup semua yang masih aktif
	var r1 struct {
		Updated int64 `gorm:"column:updated"`
	}
	tx1 := db.Raw("SELECT * FROM "+spname.Ident("DeactivateTvNotificationByTitle")+"(?::text)",
		"Sesi Diperpanjang").Scan(&r1)
	if tx1.Error != nil {
		log.Warn("Gagal cleanup notifikasi Sesi Diperpanjang", zap.Error(tx1.Error))
	} else if r1.Updated > 0 {
		log.Info("Cleanup notifikasi stale", zap.Int64("sesi_diperpanjang", r1.Updated))
	}

	// 2. "Pembayaran Tertunda" untuk sesi yang sudah tidak aktif
	var r2 struct {
		Updated int64 `gorm:"column:updated"`
	}
	tx2 := db.Raw("SELECT * FROM " + spname.Ident("DeactivateStalePendingPaymentNotifications") + "()").Scan(&r2)
	if tx2.Error != nil {
		log.Warn("Gagal cleanup notifikasi Pembayaran Tertunda", zap.Error(tx2.Error))
	} else if r2.Updated > 0 {
		log.Info("Cleanup notifikasi pembayaran tertunda stale", zap.Int64("count", r2.Updated))
	}
}

func main() {
	appdir.Prepare()

	if isWindowsService() {
		if err := runWindowsService(); err != nil {
			fmt.Fprintf(os.Stderr, "Gagal menjalankan Windows Service: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if err := runConsole(); err != nil {
		fmt.Fprintf(os.Stderr, "\n  %v\n\n", err)
		os.Exit(1)
	}
}

func runConsole() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runServer(ctx)
}

// logOptions memilih output log: console untuk mode biasa, file untuk service.
func logOptions() logger.Options {
	if !isWindowsService() {
		return logger.Options{Console: true}
	}
	base := strings.TrimSpace(os.Getenv("PROGRAMDATA"))
	if base == "" {
		base = `C:\ProgramData`
	}
	return logger.Options{
		FilePath: filepath.Join(base, "ByoneArena", "logs", "server.log"),
	}
}

func runServer(ctx context.Context) error {
	// Load konfigurasi
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("gagal load konfigurasi: %w", err)
	}

	// Inisialisasi logger
	log, err := logger.NewWithOptions(cfg.AppEnv, cfg.LogLevel, logOptions())
	if err != nil {
		return fmt.Errorf("gagal inisialisasi logger: %w", err)
	}
	defer log.Sync()

	log.Info("JWT secret siap", zap.String("source", cfg.JWTSecretSource))
	if cfg.JWTSecretSource == "ephemeral" {
		log.Warn("JWT secret tidak dapat disimpan ke disk; sesi login akan hilang saat server restart")
	}

	// Tolak kombinasi environment yang berbahaya (dev memakai DB produksi,
	// atau production dijalankan dari workspace development).
	if err := cfg.ValidateRuntime(); err != nil {
		return fmt.Errorf("konfigurasi environment ditolak: %w", err)
	}

	log.Info("Memulai Byone Arena API",
		zap.String("app", cfg.AppName),
		zap.String("version", cfg.AppVersion),
		zap.String("env", cfg.AppEnv),
		zap.String("port", cfg.Port),
		zap.String("db", cfg.DBName),
	)

	// Swagger: host mengikuti port aktif (dev 8081, production 8080)
	docs.SwaggerInfo.Host = "localhost:" + cfg.Port

	// Set prefix nama stored procedure (white-label per client, default "byone")
	spname.Init(cfg.SPPrefix)

	// Koneksi database
	db, err := database.NewGormDB(cfg)
	if err != nil {
		return fmt.Errorf("gagal terhubung ke database %q: %w", cfg.DBName, err)
	}
	sqlDB, _ := db.DB()
	defer sqlDB.Close()
	log.Info("Koneksi database berhasil")

	// ── Lisensi offline ───────────────────────────────────────────────────
	// Public key DITANAM di binary (pkg/licensekey). ENV hanya untuk override
	// (white-label/rotasi). Private key TIDAK ada di server.
	encodedPub := strings.TrimSpace(cfg.LicensePublicKey)
	pubFromEnv := encodedPub != ""
	if !pubFromEnv {
		encodedPub = licensekey.DefaultPublicKeyB64
	}
	var licensePub ed25519.PublicKey
	if pub, pubErr := licensekey.ParsePublicKey(encodedPub); pubErr != nil {
		log.Error("Public key lisensi tidak valid — aktivasi lisensi tidak akan berfungsi", zap.Error(pubErr))
	} else {
		licensePub = pub
		if pubFromEnv {
			log.Info("Lisensi: public key dari ENV (override)")
		} else {
			log.Info("Lisensi: public key bawaan (embedded)")
		}
	}
	licenseSvc := license.NewService(db, licensePub,
		cfg.LicenseTrialDays, cfg.LicenseTrialUnits, cfg.LicenseGraceDays)

	// Integrasi license server vendor: aktivasi QR + heartbeat/revocation.
	if cfg.LicenseServerURL != "" {
		vendorClient := license.NewVendorClient(
			cfg.LicenseServerURL, cfg.AppVersion,
			time.Duration(cfg.LicenseHTTPTimeoutSeconds)*time.Second)
		licenseSvc.ConfigureOnline(vendorClient, cfg.AppVersion,
			time.Duration(cfg.LicenseHeartbeatMinutes)*time.Minute)
		log.Info("Integrasi license server aktif",
			zap.String("url", cfg.LicenseServerURL),
			zap.Int("heartbeatMinutes", cfg.LicenseHeartbeatMinutes))
	} else {
		log.Info("Integrasi license server nonaktif: LICENSE_SERVER_URL kosong (mode lisensi manual)")
	}

	// Cleanup stale notifikasi saat startup
	cleanupStaleNotifications(db, log)

	// Inisialisasi validator
	validate := appValidator.New()

	// CCTV: enkripsi password kamera + manager proses ffmpeg untuk live view.
	cctvCipher, err := cctv.NewCipher(cfg.JWTSecret)
	if err != nil {
		return fmt.Errorf("gagal menyiapkan enkripsi kamera CCTV: %w", err)
	}
	cctvManager := cctv.NewManager(cfg.FFmpegPath, log)
	cctvManager.Start()
	defer cctvManager.Stop()
	for _, bin := range []string{cfg.FFmpegPath, cfg.FFprobePath} {
		if _, lookErr := exec.LookPath(bin); lookErr != nil {
			log.Warn("Binary CCTV tidak ditemukan; live view/test kamera tidak akan berfungsi",
				zap.String("binary", bin), zap.Error(lookErr))
		}
	}

	// Inisialisasi WebSocket Hub
	hub := wsHub.NewHub(log)
	hub.SetDB(db)
	go hub.Run()
	go hub.StartAutoStop() // auto-stop sesi expired

	// Bus event admin: pengganti polling dashboard/setoran di aplikasi admin.
	adminEventBus := adminevents.New()
	adminEventHandler := wsHub.NewAdminEventHandler(adminEventBus, log)

	// Auto-start notification loop jika ada notifikasi loop yang aktif
	go func() {
		time.Sleep(2 * time.Second) // tunggu DB ready
		var count int64
		db.Model(&entity.TvNotification{}).Where("loop_enabled = ? AND is_active = ? AND auto_show = ?", true, true, true).Count(&count)
		if count > 0 {
			hub.StartNotificationLoop()
			log.Info("Notification loop auto-started", zap.Int64("active_notifications", count))
		}
	}()

	log.Info("WebSocket Hub berjalan")

	// Inisialisasi repository (infrastructure layer)
	consoleRepo := pgRepo.NewConsoleRepository(db)
	sessionRepo := pgRepo.NewSessionRepository(db)
	customerRepo := pgRepo.NewCustomerRepository(db)
	paymentRepo := pgRepo.NewPaymentRepository(db)
	userRepo := pgRepo.NewUserRepository(db)
	shiftRepo := pgRepo.NewShiftRepository(db)
	voucherRepo := pgRepo.NewVoucherRepository(db)
	discountRuleRepo := pgRepo.NewDiscountRuleRepository(db)
	menuRepo := pgRepo.NewMenuItemRepository(db)
	foodOrderRepo := pgRepo.NewFoodOrderRepository(db)
	ingredientRepo := pgRepo.NewIngredientRepository(db)
	capitalRepo := pgRepo.NewCapitalRepository(db)
	rentalPackageRepo := pgRepo.NewRentalPackageRepository(db)

	// Inisialisasi use case (business logic layer)
	consoleUC := usecase.NewConsoleUseCase(consoleRepo, sessionRepo)
	sessionUC := usecase.NewSessionUseCase(sessionRepo, consoleRepo)
	customerUC := usecase.NewCustomerUseCase(customerRepo)
	paymentUC := usecase.NewPaymentUseCase(paymentRepo, sessionRepo)
	authUC := usecase.NewAuthUseCase(userRepo, shiftRepo, cfg)
	shiftUC := usecase.NewShiftUseCase(shiftRepo, userRepo)
	voucherUC := usecase.NewVoucherUseCase(voucherRepo)
	discountRuleUC := usecase.NewDiscountRuleUseCase(discountRuleRepo)
	menuUC := usecase.NewMenuItemUseCase(menuRepo)
	foodOrderUC := usecase.NewFoodOrderUseCase(foodOrderRepo)
	ingredientUC := usecase.NewIngredientUseCase(ingredientRepo)
	capitalUC := usecase.NewCapitalUseCase(capitalRepo)
	rentalPackageUC := usecase.NewRentalPackageUseCase(rentalPackageRepo, sessionRepo)
	userUC := usecase.NewUserUseCase(userRepo)

	// Setoran tunai (rental & food terpisah) dan piutang/serah terima.
	depositSvc := deposit.NewService(db)
	receivableSvc := receivable.NewService(db)
	correctionSvc := correction.NewService(db)

	// Inisialisasi handler (delivery layer)
	handlers := &router.Handlers{
		Auth:                  handler.NewAuthHandler(authUC, validate, db, depositSvc, receivableSvc),
		Console:               handler.NewConsoleHandler(consoleUC, validate, db, licenseSvc),
		Session:               handler.NewSessionHandler(sessionUC, validate, hub, db, licenseSvc),
		Customer:              handler.NewCustomerHandler(customerUC, validate, db),
		Payment:               handler.NewPaymentHandler(paymentUC, validate, hub, db),
		Shift:                 handler.NewShiftHandler(shiftUC, db),
		Voucher:               handler.NewVoucherHandler(voucherUC, validate),
		Discount:              handler.NewDiscountHandler(discountRuleUC, validate),
		Menu:                  handler.NewMenuItemHandler(menuUC, validate),
		Ingredient:            handler.NewIngredientHandler(ingredientUC, validate),
		FoodOrder:             handler.NewFoodOrderHandler(foodOrderUC, validate, db, hub, licenseSvc),
		Capital:               handler.NewCapitalHandler(capitalUC, validate),
		RentalPackage:         handler.NewRentalPackageHandler(rentalPackageUC, validate, licenseSvc, db),
		Dashboard:             handler.NewDashboardHandler(paymentRepo, db),
		Report:                handler.NewReportHandler(paymentRepo, db),
		Notify:                handler.NewNotificationHandler(db, hub, consoleUC, validate),
		Rental:                handler.NewRentalHandler(db, validate, licenseSvc),
		Settings:              handler.NewSettingsHandler(db, validate),
		Activity:              handler.NewActivityHandler(db),
		User:                  handler.NewUserHandler(userUC, validate, db),
		Device:                handler.NewDeviceHandler(db, licenseSvc),
		Audit:                 handler.NewAuditHandler(db),
		Promo:                 handler.NewPromoHandler(db, validate),
		License:               handler.NewLicenseHandler(licenseSvc, validate),
		Deposit:               handler.NewDepositHandler(depositSvc, db),
		Receivable:            handler.NewReceivableHandler(receivableSvc, db),
		CCTV:                  handler.NewCCTVHandler(db, validate, cctvCipher, cctvManager, cfg.FFprobePath),
		TransactionCorrection: handler.NewTransactionCorrectionHandler(db, correctionSvc, validate, hub),
		AdminEvents:           adminEventBus,
		AdminWS:               adminEventHandler,
		LicenseSvc:            licenseSvc,
		Hub:                   hub,
	}

	// Inisialisasi Fiber app
	app := fiber.New(fiber.Config{
		AppName:               cfg.AppName,
		ReadTimeout:           30 * time.Second,
		WriteTimeout:          30 * time.Second,
		IdleTimeout:           120 * time.Second,
		DisableStartupMessage: false,
		ErrorHandler: func(c *fiber.Ctx, err error) error {
			code := fiber.StatusInternalServerError
			if e, ok := err.(*fiber.Error); ok {
				code = e.Code
			}
			log.Error("Unhandled error", zap.Error(err), zap.Int("status", code))
			return c.Status(code).JSON(fiber.Map{
				"success": false,
				"message": err.Error(),
			})
		},
	})

	// Setup routes
	router.Setup(app, handlers, cfg, db)

	// Discovery TV di LAN: TV broadcast probe, server membalas alamat API.
	if cfg.DiscoveryEnabled {
		discoveryCtx, discoveryCancel := context.WithCancel(context.Background())
		defer discoveryCancel()
		if err := discovery.Start(discoveryCtx, cfg.DiscoveryPort, cfg.Port, cfg.AppName, cfg.AppVersion); err != nil {
			log.Warn("Discovery UDP gagal berjalan (pairing TV tetap bisa manual)", zap.Error(err))
		} else {
			log.Info("Discovery UDP aktif", zap.Int("port", cfg.DiscoveryPort))
		}
	}

	// Janitor: tutup sesi yang terlantar (TV mati / aplikasi tidak aktif).
	janitorCtx, janitorCancel := context.WithCancel(context.Background())
	defer janitorCancel()
	janitor.StartStaleSessionWatcher(janitorCtx, db, log)

	// Heartbeat lisensi berjalan selama server hidup.
	licenseCtx, licenseCancel := context.WithCancel(context.Background())
	defer licenseCancel()
	licenseSvc.StartHeartbeat(licenseCtx, log)

	// Jalankan HTTP server. Error Listen dikirim lewat channel agar bisa
	// dilaporkan ke Windows Service dan tidak memanggil os.Exit langsung.
	addr := ":" + cfg.Port
	listenErr := make(chan error, 1)
	go func() {
		if cfg.TLSCertFile != "" && cfg.TLSKeyFile != "" {
			log.Info("Server berjalan (HTTPS)", zap.String("address", addr))
			listenErr <- app.ListenTLS(addr, cfg.TLSCertFile, cfg.TLSKeyFile)
			return
		}
		if cfg.AppEnv == "production" {
			log.Warn("TLS langsung tidak aktif; pastikan reverse proxy melayani HTTPS")
		}
		log.Info("Server berjalan", zap.String("address", addr))
		listenErr <- app.Listen(addr)
	}()

	select {
	case <-ctx.Done():
		log.Info("Menerima sinyal shutdown, menghentikan server...")
	case err := <-listenErr:
		if err != nil {
			return fmt.Errorf("server gagal berjalan di port %s: %w", cfg.Port, err)
		}
		return nil
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := app.ShutdownWithContext(shutdownCtx); err != nil {
		log.Error("Gagal shutdown server dengan baik", zap.Error(err))
	}

	log.Info("Server berhasil dihentikan", zap.String("version", version.Version))
	return nil
}
