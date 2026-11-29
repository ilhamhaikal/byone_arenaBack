package logger

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotatingWriterRotates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.log")

	writer, err := newRotatingWriter(path, 40, 2)
	if err != nil {
		t.Fatalf("newRotatingWriter: %v", err)
	}

	if _, err := writer.Write([]byte(strings.Repeat("a", 30))); err != nil {
		t.Fatalf("write pertama: %v", err)
	}
	if _, err := writer.Write([]byte(strings.Repeat("b", 30))); err != nil {
		t.Fatalf("write kedua: %v", err)
	}

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("file log utama tidak ada: %v", err)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("file rotasi .1 tidak ada: %v", err)
	}
}

func TestNewWithOptionsFileOnly(t *testing.T) {
	dir := t.TempDir()
	log, err := NewWithOptions("production", "info", Options{FilePath: filepath.Join(dir, "app.log")})
	if err != nil {
		t.Fatalf("NewWithOptions: %v", err)
	}
	log.Info("tes")
	_ = log.Sync()
	if _, err := os.Stat(filepath.Join(dir, "app.log")); err != nil {
		t.Fatalf("log file tidak dibuat: %v", err)
	}
}
