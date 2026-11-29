package main

import (
	"strings"
	"testing"

	"byone-arena/pkg/config"
)

func TestDatabaseNamePattern(t *testing.T) {
	valid := []string{"byone_arena", "byone-arena", "db1", "A_1"}
	for _, name := range valid {
		if !databaseNamePattern.MatchString(name) {
			t.Errorf("nama %q seharusnya valid", name)
		}
	}

	invalid := []string{"", "-db", "db;drop", "db name", strings.Repeat("a", 64)}
	for _, name := range invalid {
		if databaseNamePattern.MatchString(name) {
			t.Errorf("nama %q seharusnya ditolak", name)
		}
	}
}

func TestValidateDatabaseConfig(t *testing.T) {
	tests := []struct {
		name     string
		password string
		dbName   string
		wantErr  bool
	}{
		{name: "valid", password: "Rahasia#2026", dbName: "byone_arena"},
		{name: "password kosong", password: "", dbName: "byone_arena", wantErr: true},
		{name: "password contoh", password: "GANTI_DENGAN_PASSWORD_DATABASE", dbName: "byone_arena", wantErr: true},
		{name: "database kosong", password: "Rahasia#2026", dbName: "", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := &config.Config{DBPassword: test.password, DBName: test.dbName}
			err := validateDatabaseConfig(cfg)
			if (err != nil) != test.wantErr {
				t.Fatalf("error = %v, wantErr = %v", err, test.wantErr)
			}
		})
	}
}
