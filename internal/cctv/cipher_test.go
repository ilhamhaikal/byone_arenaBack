package cctv

import (
	"strings"
	"testing"
)

func TestCipherRoundTrip(t *testing.T) {
	c, err := NewCipher(strings.Repeat("s", 40))
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	plain := "byonearena2026!"
	enc, err := c.Encrypt(plain)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if enc == "" || enc == plain {
		t.Fatalf("hasil enkripsi tidak valid: %q", enc)
	}
	got, err := c.Decrypt(enc)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if got != plain {
		t.Fatalf("Decrypt = %q, want %q", got, plain)
	}

	empty, err := c.Encrypt("")
	if err != nil || empty != "" {
		t.Fatalf("Encrypt(kosong) = %q, %v", empty, err)
	}
	got, err = c.Decrypt("")
	if err != nil || got != "" {
		t.Fatalf("Decrypt(kosong) = %q, %v", got, err)
	}
}

func TestCipherWrongSecret(t *testing.T) {
	c1, _ := NewCipher(strings.Repeat("a", 40))
	c2, _ := NewCipher(strings.Repeat("b", 40))
	enc, err := c1.Encrypt("rahasia")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if _, err := c2.Decrypt(enc); err == nil {
		t.Fatal("decrypt dengan secret berbeda seharusnya gagal")
	}
	if _, err := c2.Decrypt("bukan-format-v1"); err == nil {
		t.Fatal("format tanpa prefix seharusnya ditolak")
	}
}
