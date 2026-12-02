package deposit

import (
	"errors"
	"strings"
	"testing"
	"time"

	"byone-arena/internal/domain/entity"
)

func TestNormalizeTypeOnlyAcceptsRentalAndFood(t *testing.T) {
	tests := []struct {
		input   string
		want    string
		wantErr bool
	}{
		{input: "rental", want: TypeRental},
		{input: " FOOD ", want: TypeFood},
		{input: "makanan", wantErr: true},
		{input: "", wantErr: true},
	}

	for _, tc := range tests {
		got, err := normalizeType(tc.input)
		if tc.wantErr {
			if !errors.Is(err, ErrInvalidType) {
				t.Fatalf("normalizeType(%q) error = %v, ingin ErrInvalidType", tc.input, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("normalizeType(%q) error = %v", tc.input, err)
		}
		if got != tc.want {
			t.Fatalf("normalizeType(%q) = %q, ingin %q", tc.input, got, tc.want)
		}
	}
}

func TestDayStartAndEndUseJakartaBoundary(t *testing.T) {
	jakarta := jakarta()
	// 2026-12-02 00:30 WIB — masih tanggal 2, bukan tanggal 1 UTC.
	moment := time.Date(2026, 12, 2, 0, 30, 0, 0, jakarta)

	start := dayStart(moment)
	end := dayEnd(moment)

	if start.Format("2006-01-02 15:04") != "2026-12-02 00:00" {
		t.Fatalf("dayStart = %s, ingin 2026-12-02 00:00", start.Format("2006-01-02 15:04"))
	}
	if end.Sub(start) != 24*time.Hour {
		t.Fatalf("dayEnd - dayStart = %s, ingin 24h", end.Sub(start))
	}
	// Awal hari berikutnya harus tetap tanggal 3 di WIB.
	if end.In(jakarta).Format("2006-01-02 15:04") != "2026-12-03 00:00" {
		t.Fatalf("dayEnd = %s, ingin 2026-12-03 00:00 WIB", end.In(jakarta).Format("2006-01-02 15:04"))
	}
}

func TestSumSourcesAddsNumericAmounts(t *testing.T) {
	rows := []source{
		{Amount: 15000},
		{Amount: 27500.5},
		{Amount: 0},
	}
	if got := sumSources(rows); got != 42500.5 {
		t.Fatalf("sumSources = %v, ingin 42500.5", got)
	}
	if got := sumSources(nil); got != 0 {
		t.Fatalf("sumSources(nil) = %v, ingin 0", got)
	}
}

func TestOutstandingErrorMentionsBothLedgers(t *testing.T) {
	err := &OutstandingError{Rental: 120000, Food: 45000}
	msg := err.Error()
	if msg == "" {
		t.Fatal("pesan outstanding tidak boleh kosong")
	}
	for _, want := range []string{"rental", "makanan/minuman", "Rp"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("pesan %q tidak memuat %q", msg, want)
		}
	}
}

func TestDefaultPermissionsIncludeDepositForOperationalRoles(t *testing.T) {
	for _, role := range []entity.UserRole{
		entity.UserRoleKasir,
		entity.UserRoleAdmin,
		entity.UserRoleSuperAdmin,
	} {
		perms := entity.DefaultPermissionsForRole(role)
		if !hasPermission(perms, entity.PermDeposit) {
			t.Fatalf("role %s tidak mendapat izin %s", role, entity.PermDeposit)
		}
		if !hasPermission(perms, entity.WritePermission(entity.PermDeposit)) {
			t.Fatalf("role %s tidak mendapat izin %s.write", role, entity.PermDeposit)
		}
	}
}

func hasPermission(perms []string, key string) bool {
	for _, p := range perms {
		if p == key {
			return true
		}
	}
	return false
}
