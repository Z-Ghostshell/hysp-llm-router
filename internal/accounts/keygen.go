package accounts

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"strings"
)

const (
	prefixService         = "sk-hysp-"
	prefixAdmin           = "ak-hysp-"
	prefixPortalBootstrap = "pb-hysp-"
	randomLen             = 32
	crcLen                = 8
	base62                = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

// KeyKind distinguishes service vs admin keys.
type KeyKind int

const (
	KeyKindService KeyKind = iota
	KeyKindAdmin
	KeyKindPortalBootstrap
)

// GenerateKey creates a new API key with CRC checksum suffix.
func GenerateKey(kind KeyKind) (plaintext string, hash string, prefix string, suffix string, err error) {
	pfx := prefixService
	switch kind {
	case KeyKindAdmin:
		pfx = prefixAdmin
	case KeyKindPortalBootstrap:
		pfx = prefixPortalBootstrap
	}
	body, err := randomBase62(randomLen)
	if err != nil {
		return "", "", "", "", err
	}
	crc := fmt.Sprintf("%0*x", crcLen, crc32.ChecksumIEEE([]byte(body))&((1<<(4*crcLen))-1))
	plaintext = pfx + body + crc
	hash = HashKey(plaintext)
	prefix = plaintext[:min(len(plaintext), len(pfx)+8)] + "…"
	suffix = plaintext[len(plaintext)-4:]
	return plaintext, hash, prefix, suffix, nil
}

// ValidateKeyFormat checks prefix and CRC without DB lookup.
func ValidateKeyFormat(plaintext string) (KeyKind, bool) {
	plaintext = strings.TrimSpace(plaintext)
	var kind KeyKind
	var pfx string
	switch {
	case strings.HasPrefix(plaintext, prefixService):
		kind = KeyKindService
		pfx = prefixService
	case strings.HasPrefix(plaintext, prefixAdmin):
		kind = KeyKindAdmin
		pfx = prefixAdmin
	case strings.HasPrefix(plaintext, prefixPortalBootstrap):
		kind = KeyKindPortalBootstrap
		pfx = prefixPortalBootstrap
	default:
		return 0, false
	}
	if len(plaintext) != len(pfx)+randomLen+crcLen {
		return 0, false
	}
	body := plaintext[len(pfx) : len(pfx)+randomLen]
	crcPart := plaintext[len(pfx)+randomLen:]
	expected := fmt.Sprintf("%0*x", crcLen, crc32.ChecksumIEEE([]byte(body))&((1<<(4*crcLen))-1))
	if crcPart != expected {
		return 0, false
	}
	return kind, true
}

// HashKey returns SHA-256 hex of the plaintext key.
func HashKey(plaintext string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(plaintext)))
	return hex.EncodeToString(sum[:])
}

func randomBase62(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	out := make([]byte, n)
	for i := range b {
		out[i] = base62[int(b[i])%len(base62)]
	}
	return string(out), nil
}
