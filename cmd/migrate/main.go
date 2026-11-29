package main

import (
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"byone-arena/pkg/appdir"
	"byone-arena/pkg/config"
	"byone-arena/pkg/database"
	"byone-arena/pkg/version"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// Migration menyimpan record migrasi yang sudah dijalankan.
type Migration struct {
	Version  string `gorm:"primaryKey;size:20"`
	Filename string `gorm:"not null;size:255"`
}

var databaseNamePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,62}$`)

func main() {
	createDB := flag.Bool("create-db", true, "buat database otomatis bila belum ada")
	useBaseline := flag.Bool("baseline", true, "pakai migrations_baseline untuk database baru")
	envFile := flag.String("env", "", "path file .env (default: .env di folder aplikasi)")
	showVersion := flag.Bool("version", false, "tampilkan versi")
	flag.Parse()

	if *showVersion {
		fmt.Printf("byone-migrate %s\n", version.Version)
		return
	}

	appdir.Prepare()

	envPath, err := loadEnv(*envFile)
	if err != nil {
		fail("%v", err)
	}

	cfg, err := config.Load()
	if err != nil {
		fail("gagal membaca konfigurasi: %v", err)
	}
	if err := validateDatabaseConfig(cfg); err != nil {
		fail("%v", err)
	}

	fmt.Println("Byone Arena - Setup Database")
	fmt.Printf("  Host   : %s:%s\n", cfg.DBHost, cfg.DBPort)
	fmt.Printf("  User   : %s\n", cfg.DBUser)
	fmt.Printf("  Database: %s\n", cfg.DBName)
	fmt.Println()

	if *createDB {
		if err := ensureDatabase(cfg); err != nil {
			fail("gagal menyiapkan database: %v", err)
		}
	}

	db, err := database.NewGormDB(cfg)
	if err != nil {
		fail("gagal terhubung ke database %q.\n"+
			"  Periksa DB_HOST, DB_PORT, DB_USER, DB_PASSWORD, dan DB_NAME di file .env.\n"+
			"  Pastikan PostgreSQL sudah berjalan.\n  Detail: %v", cfg.DBName, err)
	}
	// Migration tidak perlu menampilkan setiap query GORM.
	db.Logger = db.Logger.LogMode(gormlogger.Silent)

	sqlDB, err := db.DB()
	if err != nil {
		fail("gagal mengakses koneksi database: %v", err)
	}
	defer sqlDB.Close()

	fresh, err := isFreshDatabase(sqlDB)
	if err != nil {
		fail("gagal memeriksa isi database: %v", err)
	}

	if fresh && *useBaseline {
		if err := applyBaseline(db, sqlDB, cfg); err != nil {
			fail("baseline database gagal: %v", err)
		}
	}

	if err := runMigrations(db, cfg); err != nil {
		fail("%v", err)
	}
	syncEnvVersion(envPath)

	fmt.Println()
	fmt.Println("[OK] Database siap dipakai.")
	fmt.Printf("     Jalankan Byone Arena Server, atau buka http://localhost:%s\n", cfg.Port)
}

func loadEnv(explicitPath string) (string, error) {
	path := explicitPath
	if path == "" {
		path = ".env"
	}
	resolved := appdir.Resolve(path)

	if _, err := os.Stat(resolved); err != nil {
		example := appdir.Resolve(".env.example")
		if _, exampleErr := os.Stat(example); exampleErr == nil {
			data, readErr := os.ReadFile(example)
			if readErr == nil {
				target := filepath.Join(appdir.ExecutableDir(), ".env")
				if explicitPath != "" {
					target = explicitPath
				}
				_ = os.WriteFile(target, data, 0o600)
				resolved = target
			}
		}
		return resolved, fmt.Errorf("file .env belum ada.\n"+
			"  Buka file .env lalu isi DB_USER, DB_PASSWORD, dan DB_NAME.\n"+
			"  File contoh: %s", example)
	}

	if err := godotenv.Load(resolved); err != nil {
		return resolved, fmt.Errorf("gagal membaca %s: %w", resolved, err)
	}
	return resolved, nil
}

func validateDatabaseConfig(cfg *config.Config) error {
	password := strings.TrimSpace(cfg.DBPassword)
	switch {
	case password == "":
		return errors.New("DB_PASSWORD masih kosong di file .env")
	case strings.HasPrefix(strings.ToUpper(password), "GANTI"),
		strings.EqualFold(password, "CHANGE_ME"),
		strings.EqualFold(password, "PASSWORD"):
		return errors.New("DB_PASSWORD masih memakai nilai contoh. Ganti dengan password PostgreSQL yang sebenarnya")
	}
	if strings.TrimSpace(cfg.DBName) == "" {
		return errors.New("DB_NAME masih kosong di file .env")
	}
	return nil
}

// ensureDatabase membuat database target bila belum ada. Koneksi admin
// memakai database "postgres" dengan kredensial yang sama.
func ensureDatabase(cfg *config.Config) error {
	if cfg.DBName == "postgres" {
		return nil
	}
	if !databaseNamePattern.MatchString(cfg.DBName) {
		return fmt.Errorf("nama database %q tidak valid (gunakan huruf, angka, garis bawah, atau tanda hubung)", cfg.DBName)
	}

	adminDSN := postgresAdminDSN(cfg)
	db, err := sql.Open("pgx", adminDSN)
	if err != nil {
		return err
	}
	defer db.Close()

	db.SetConnMaxLifetime(time.Minute)
	if err := db.Ping(); err != nil {
		return fmt.Errorf("tidak dapat terhubung ke PostgreSQL: %w", err)
	}

	var exists bool
	if err := db.QueryRow("SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", cfg.DBName).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return nil
	}

	fmt.Printf("  Database %q belum ada, membuat...\n", cfg.DBName)
	quoted := `"` + strings.ReplaceAll(cfg.DBName, `"`, `""`) + `"`
	if _, err := db.Exec("CREATE DATABASE " + quoted); err != nil {
		return fmt.Errorf("gagal membuat database (butuh hak CREATEDB). "+
			"Buat manual di pgAdmin, atau gunakan user postgres. Detail: %w", err)
	}
	fmt.Printf("  [OK] Database %q dibuat.\n", cfg.DBName)
	return nil
}

func postgresAdminDSN(cfg *config.Config) string {
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(cfg.DBUser, cfg.DBPassword),
		Host:   net.JoinHostPort(cfg.DBHost, cfg.DBPort),
		Path:   "/postgres",
	}
	query := u.Query()
	query.Set("sslmode", cfg.DBSSLMode)
	u.RawQuery = query.Encode()
	return u.String()
}

func isFreshDatabase(sqlDB *sql.DB) (bool, error) {
	var table *string
	err := sqlDB.QueryRow("SELECT to_regclass('public.users')::text").Scan(&table)
	if err != nil {
		return false, err
	}
	return table == nil || *table == "", nil
}

// applyBaseline menjalankan dua file baseline untuk instalasi baru. Baseline
// berisi seluruh tabel + stored procedure + seed + record migrasi, sehingga
// client tidak perlu menjalankan 65 file migration satu per satu.
func applyBaseline(db *gorm.DB, sqlDB *sql.DB, cfg *config.Config) error {
	dir := appdir.Resolve("migrations_baseline")
	files := []string{"01_tables.sql", "02_procedures.sql"}

	for _, name := range files {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			return fmt.Errorf("file baseline %s tidak ditemukan di %s.\n"+
				"  Jalankan installer ulang atau gunakan -baseline=false", name, dir)
		}
	}

	fmt.Println("[1/2] Membuat skema database dari baseline...")
	for index, name := range files {
		path := filepath.Join(dir, name)
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		query := strings.ReplaceAll(string(content), "__SP__", cfg.SPPrefix)
		// Baseline lama menyimpan prefix "byone" secara literal.
		if cfg.SPPrefix != "byone" && index == 1 {
			query = strings.ReplaceAll(query, "byone", cfg.SPPrefix)
		}
		if _, err := sqlDB.Exec(query); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		fmt.Printf("      [OK] %s\n", name)
	}
	fmt.Println("      [OK] Baseline selesai.")
	return nil
}

func runMigrations(db *gorm.DB, cfg *config.Config) error {
	dir := appdir.Resolve("migrations")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("folder migrations tidak ditemukan di %s: %w", dir, err)
	}

	var upFiles []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".up.sql") {
			upFiles = append(upFiles, entry.Name())
		}
	}
	sort.Strings(upFiles)
	if len(upFiles) == 0 {
		return fmt.Errorf("tidak ada file migrasi di %s", dir)
	}

	// Tabel tracker juga dibuat oleh cmd/migrate; baseline sudah menyertakannya,
	// jadi AutoMigrate hanya memastikan struktur tabel benar.
	if err := db.AutoMigrate(&Migration{}); err != nil {
		return fmt.Errorf("gagal menyiapkan tabel migrations: %w", err)
	}

	var applied []Migration
	if err := db.Order("version ASC").Find(&applied).Error; err != nil {
		return err
	}
	appliedMap := make(map[string]bool, len(applied))
	for _, migration := range applied {
		appliedMap[migration.Version] = true
	}

	fmt.Println("[2/2] Memeriksa migration tambahan...")
	ran := 0
	for _, filename := range upFiles {
		versionPart := strings.SplitN(filename, "_", 2)[0]
		if appliedMap[versionPart] {
			continue
		}

		content, err := os.ReadFile(filepath.Join(dir, filename))
		if err != nil {
			return err
		}
		query := strings.ReplaceAll(string(content), "__SP__", cfg.SPPrefix)

		// Jalankan SQL + pencatatan dalam satu transaksi. Jika salah satu
		// gagal, tidak ada perubahan setengah jadi yang tertinggal.
		err = db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec(query).Error; err != nil {
				return err
			}
			return tx.Create(&Migration{Version: versionPart, Filename: filename}).Error
		})
		if err != nil {
			return fmt.Errorf("migration %s gagal: %w", filename, err)
		}
		fmt.Printf("      [OK] %s\n", filename)
		ran++
	}

	if ran == 0 {
		fmt.Println("      [OK] Semua migration sudah diterapkan.")
	}
	return nil
}

// syncEnvVersion menyamakan APP_VERSION di .env dengan versi binary. Berguna
// saat upgrade: installer mempertahankan .env lama, tetapi versi harus ikut naik.
func syncEnvVersion(path string) {
	if path == "" {
		path = appdir.Resolve(".env")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := strings.Split(string(content), "\n")
	changed := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "APP_VERSION=") {
			continue
		}
		suffix := ""
		if strings.HasSuffix(line, "\r") {
			suffix = "\r"
		}
		updated := "APP_VERSION=" + version.Version + suffix
		if line != updated {
			lines[i] = updated
			changed = true
		}
	}
	if !changed {
		return
	}
	_ = os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600)
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "\n[ERROR] "+format+"\n\n", args...)
	os.Exit(1)
}
