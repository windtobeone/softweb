package middleware

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

const (
	pbkdf2Prefix     = "pbkdf2_sha256"
	pbkdf2Iterations = 120000
	pbkdf2SaltBytes  = 16
	pbkdf2KeyBytes   = 32
)

// pbkdf2SHA256 implements RFC 2898 PBKDF2 with HMAC-SHA256 using only the Go standard library.
func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	hashLen := sha256.Size
	numBlocks := (keyLen + hashLen - 1) / hashLen
	dk := make([]byte, 0, numBlocks*hashLen)
	var blockIdx [4]byte

	for block := 1; block <= numBlocks; block++ {
		binary.BigEndian.PutUint32(blockIdx[:], uint32(block))
		mac := hmac.New(sha256.New, password)
		mac.Write(salt)
		mac.Write(blockIdx[:])
		u := mac.Sum(nil)
		t := make([]byte, len(u))
		copy(t, u)

		for i := 1; i < iter; i++ {
			mac.Reset()
			mac.Write(u)
			u = mac.Sum(u[:0])
			for j := range t {
				t[j] ^= u[j]
			}
		}
		dk = append(dk, t...)
	}
	return dk[:keyLen]
}

// IsHashedPassword reports whether stored uses the pbkdf2_sha256 encoded format.
func IsHashedPassword(stored string) bool {
	return strings.HasPrefix(stored, pbkdf2Prefix+"$")
}

// HashPassword hashes a plaintext password with a random 128-bit salt using PBKDF2-HMAC-SHA256.
func HashPassword(plain string) (string, error) {
	salt := make([]byte, pbkdf2SaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("failed to generate password salt: %w", err)
	}
	dk := pbkdf2SHA256([]byte(plain), salt, pbkdf2Iterations, pbkdf2KeyBytes)
	return fmt.Sprintf("%s$%d$%s$%s",
		pbkdf2Prefix,
		pbkdf2Iterations,
		hex.EncodeToString(salt),
		hex.EncodeToString(dk),
	), nil
}

// VerifyPassword verifies plain against stored in constant time.
// If stored is a legacy plaintext password that matches, returns (true, true) so the caller
// can transparently upgrade the stored value to a PBKDF2 hash.
func VerifyPassword(plain, stored string) (matched bool, needsUpgrade bool) {
	if stored == "" || plain == "" {
		return false, false
	}
	if !IsHashedPassword(stored) {
		if subtle.ConstantTimeCompare([]byte(plain), []byte(stored)) == 1 {
			return true, true
		}
		return false, false
	}

	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != pbkdf2Prefix {
		return false, false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 10000 || iter > 2000000 {
		return false, false
	}
	salt, err := hex.DecodeString(parts[2])
	if err != nil || len(salt) < 8 {
		return false, false
	}
	expectedDK, err := hex.DecodeString(parts[3])
	if err != nil || len(expectedDK) < 16 {
		return false, false
	}

	actualDK := pbkdf2SHA256([]byte(plain), salt, iter, len(expectedDK))
	if subtle.ConstantTimeCompare(actualDK, expectedDK) == 1 {
		return true, iter < pbkdf2Iterations
	}
	return false, false
}

