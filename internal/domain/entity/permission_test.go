package entity

import (
	"strings"
	"testing"
)

func containsPermission(list []string, want string) bool {
	for _, p := range list {
		if p == want {
			return true
		}
	}
	return false
}

func TestTransactionCorrectionIsSuperadminOnlyByDefault(t *testing.T) {
	super := DefaultPermissionsForRole(UserRoleSuperAdmin)
	for _, key := range []string{
		PermTransactionCorrection,
		WritePermission(PermTransactionCorrection),
	} {
		if !containsPermission(super, key) {
			t.Fatalf("superadmin default tidak memuat %q", key)
		}
	}

	admin := DefaultPermissionsForRole(UserRoleAdmin)
	for _, p := range admin {
		if strings.HasPrefix(p, PermTransactionCorrection) {
			t.Fatalf("admin default tidak boleh memuat %q", p)
		}
	}
	// CCTV tetap default admin; ini mencegah regresi saat menambah menu baru.
	if !containsPermission(admin, PermCCTV) || !containsPermission(admin, WritePermission(PermCCTV)) {
		t.Fatal("admin default harus tetap memiliki akses CCTV")
	}
}
