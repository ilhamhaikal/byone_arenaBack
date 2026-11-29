// Package hardware menghasilkan fingerprint perangkat yang stabil untuk
// mengikat lisensi ke mesin, bukan hanya ke UUID database yang mudah di-clone.
package hardware

import (
	"crypto/sha256"
	"encoding/hex"
	"runtime"
	"strings"
	"sync"
)

var (
	once sync.Once
	id   string
)

// ID mengembalikan hash SHA-256 dari komponen hardware/OS. Nilai ini tidak
// dirahasiakan, tetapi cukup unik untuk membedakan instalasi di mesin lain.
func ID() string {
	once.Do(func() {
		parts := collect()
		if len(parts) == 0 {
			parts = []string{"os=" + runtime.GOOS, "fallback=unknown"}
		}
		sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
		id = "hw-" + hex.EncodeToString(sum[:])
	})
	return id
}

func normalize(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}
func useful(value string) bool {
	switch value {
	case "", "none", "unknown", "default string", "to be filled by o.e.m.",
		"not specified", "not available", "system serial number", "0":
		return false
	}
	return true
}
