package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	passwordTime      = 3
	passwordMemoryKiB = 64 * 1024
	passwordThreads   = 2
	passwordKeyBytes  = 32
	passwordSaltBytes = 16
	minPasswordRunes  = 12
	maxPasswordRunes  = 1024
)

var ErrInvalidCredentials = errors.New("invalid username or password")

// ValidNewPassword applies the same character-count policy as the public API
// contract, rather than counting UTF-8 bytes.
func ValidNewPassword(password string) bool {
	length := utf8.RuneCountInString(password)
	return length >= minPasswordRunes && length <= maxPasswordRunes
}

func HashPassword(password string) (string, error) {
	if !ValidNewPassword(password) {
		return "", errors.New("password length is outside the supported range")
	}
	salt := make([]byte, passwordSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate password salt: %w", err)
	}
	digest := argon2.IDKey([]byte(password), salt, passwordTime, passwordMemoryKiB, passwordThreads, passwordKeyBytes)
	encode := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", passwordMemoryKiB, passwordTime, passwordThreads, encode(salt), encode(digest)), nil
}

func VerifyPassword(encoded, password string) (bool, error) {
	length := utf8.RuneCountInString(password)
	if length == 0 || length > maxPasswordRunes {
		return false, ErrInvalidCredentials
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[0] != "argon2id" || parts[1] != "v=19" {
		return false, errors.New("invalid password hash format")
	}
	memory, iterations, parallelism, err := parseHashParameters(parts[2])
	if err != nil || memory < 8*uint32(parallelism) || iterations == 0 || parallelism == 0 {
		return false, errors.New("invalid password hash parameters")
	}
	if memory > 256*1024 || iterations > 10 || parallelism > 16 {
		return false, errors.New("password hash parameters exceed safe limits")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return false, errors.New("invalid password hash salt")
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(want) < 16 || len(want) > 64 {
		return false, errors.New("invalid password hash digest")
	}
	got := argon2.IDKey([]byte(password), salt, iterations, memory, parallelism, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

func parseHashParameters(value string) (uint32, uint32, uint8, error) {
	fields := strings.Split(value, ",")
	if len(fields) != 3 {
		return 0, 0, 0, errors.New("invalid password hash parameters")
	}
	values := make(map[string]string, 3)
	for _, field := range fields {
		key, raw, ok := strings.Cut(field, "=")
		if !ok || key == "" {
			return 0, 0, 0, errors.New("invalid password hash parameters")
		}
		values[key] = raw
	}
	memory, err := strconv.ParseUint(values["m"], 10, 32)
	if err != nil {
		return 0, 0, 0, err
	}
	iterations, err := strconv.ParseUint(values["t"], 10, 32)
	if err != nil {
		return 0, 0, 0, err
	}
	parallelism, err := strconv.ParseUint(values["p"], 10, 8)
	if err != nil {
		return 0, 0, 0, err
	}
	return uint32(memory), uint32(iterations), uint8(parallelism), nil
}
