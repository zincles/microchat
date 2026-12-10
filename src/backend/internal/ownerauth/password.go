package ownerauth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf8"
)

const MaxPasswordBytes = 1024

const (
	minPasswordRunes     = 12
	passwordIterations   = 600_000
	passwordSaltBytes    = 16
	passwordKeyBytes     = sha256.Size
	passwordRecordPrefix = "pbkdf2-sha256$v1$"
	passwordSaltEnd      = len(passwordRecordPrefix) + 2*passwordSaltBytes
	passwordKeyStart     = passwordSaltEnd + 1
	passwordRecordBytes  = passwordKeyStart + 2*passwordKeyBytes
)

// HashPassword creates a password record with a new random salt on every call.
func HashPassword(password string) (string, error) {
	if !validPassword(password) {
		return "", fmt.Errorf("口令至少需要 %d 个字符、最多 %d 字节，必须是有效的 UTF-8，且不能全为空白或含换行或 NUL", minPasswordRunes, MaxPasswordBytes)
	}
	var salt [passwordSaltBytes]byte
	rand.Read(salt[:])
	key, err := pbkdf2.Key(sha256.New, password, salt[:], passwordIterations, passwordKeyBytes)
	if err != nil {
		return "", err
	}

	var record [passwordRecordBytes]byte
	copy(record[:], passwordRecordPrefix)
	hex.Encode(record[len(passwordRecordPrefix):passwordSaltEnd], salt[:])
	record[passwordSaltEnd] = '$'
	hex.Encode(record[passwordKeyStart:], key)
	return string(record[:]), nil
}

// VerifyPassword compares the password with a record using the fixed v1 parameters.
func VerifyPassword(password, encoded string) bool {
	if !validPassword(password) || len(encoded) != passwordRecordBytes ||
		!strings.HasPrefix(encoded, passwordRecordPrefix) || encoded[passwordSaltEnd] != '$' {
		return false
	}
	var salt [passwordSaltBytes]byte
	if _, err := hex.Decode(salt[:], []byte(encoded[len(passwordRecordPrefix):passwordSaltEnd])); err != nil {
		return false
	}
	var expected [passwordKeyBytes]byte
	if _, err := hex.Decode(expected[:], []byte(encoded[passwordKeyStart:])); err != nil {
		return false
	}
	key, err := pbkdf2.Key(sha256.New, password, salt[:], passwordIterations, passwordKeyBytes)
	return err == nil && subtle.ConstantTimeCompare(key, expected[:]) == 1
}

func validPassword(password string) bool {
	return len(password) >= minPasswordRunes && len(password) <= MaxPasswordBytes &&
		utf8.ValidString(password) && utf8.RuneCountInString(password) >= minPasswordRunes &&
		!strings.ContainsAny(password, "\x00\n\v\f\r\u0085\u2028\u2029") && strings.TrimSpace(password) != ""
}
