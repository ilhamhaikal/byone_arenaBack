package cctv

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
)

const cipherPrefix = "v1:"

// Cipher mengenkripsi password kamera dengan AES-256-GCM.
//
// Key diturunkan dari JWT secret server dengan domain separation. Dengan
// begitu tidak ada secret baru yang wajib diisi di .env, tetapi password
// kamera tetap tidak tersimpan sebagai plaintext di database.
type Cipher struct {
	aead cipher.AEAD
}

// NewCipher membuat cipher dari secret server. Secret harus tidak kosong.
func NewCipher(secret string) (*Cipher, error) {
	if strings.TrimSpace(secret) == "" {
		return nil, errors.New("secret untuk enkripsi kamera kosong")
	}
	key := sha256.Sum256([]byte("byone-arena:cctv:v1:" + secret))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, fmt.Errorf("gagal membuat cipher kamera: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("gagal membuat GCM kamera: %w", err)
	}
	return &Cipher{aead: aead}, nil
}

// Encrypt mengembalikan string kosong bila plaintext kosong.
func (c *Cipher) Encrypt(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("gagal membuat nonce: %w", err)
	}
	sealed := c.aead.Seal(nonce, nonce, []byte(plain), nil)
	return cipherPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// Decrypt mengembalikan plaintext. String kosong dianggap "tanpa password".
func (c *Cipher) Decrypt(encoded string) (string, error) {
	if encoded == "" {
		return "", nil
	}
	if !strings.HasPrefix(encoded, cipherPrefix) {
		return "", errors.New("format kredensial kamera tidak dikenal")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, cipherPrefix))
	if err != nil {
		return "", fmt.Errorf("kredensial kamera rusak: %w", err)
	}
	nonceSize := c.aead.NonceSize()
	if len(raw) < nonceSize {
		return "", errors.New("kredensial kamera rusak: data terlalu pendek")
	}
	plain, err := c.aead.Open(nil, raw[:nonceSize], raw[nonceSize:], nil)
	if err != nil {
		return "", errors.New("gagal membuka kredensial kamera")
	}
	return string(plain), nil
}
