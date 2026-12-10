package ownerauth

import (
	"strings"
	"testing"
)

func TestOwnerPasswordRoundTrip(t *testing.T) {
	password := strings.Repeat(" ", MaxPasswordBytes-12) + "abcdefghijkl"
	first, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	second, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("rehashing an identical password must produce a fresh record")
	}
	if !VerifyPassword(password, first) || !VerifyPassword(password, second) {
		t.Fatal("records do not verify the original password")
	}
	if VerifyPassword(strings.TrimSpace(password), first) {
		t.Fatal("verification trimmed the password")
	}
}

func TestOwnerPasswordRecordValidation(t *testing.T) {
	const password = "十二字以上的测试口令啊!"
	// Independent PBKDF2-SHA256 vector with 600,000 iterations and salt bytes 0 through 15.
	const record = "pbkdf2-sha256$v1$000102030405060708090a0b0c0d0e0f$cb06fe62ca02010d5faf03346e8a09f9911c78bf6a40c61c8a8a3470d7ab84da"
	if !VerifyPassword(password, record) {
		t.Fatal("fixed PBKDF2-SHA256 record did not verify")
	}
	for _, invalid := range []string{
		"",
		record[:len(record)-1],
		record + strings.Repeat("a", 2048),
		strings.Replace(record, "$v1$", "$v2$", 1),
		strings.Replace(record, "$v1$", "$v1$1$", 1),
		strings.Replace(record, "sha256", "sha512", 1),
		strings.Replace(record, "00010203", "z0010203", 1),
		strings.Replace(record, "$cb06", "$zb06", 1),
	} {
		if VerifyPassword(password, invalid) {
			t.Fatal("accepted an unsupported or malformed password record")
		}
	}
}

func TestOwnerPasswordRejectsInvalidInputs(t *testing.T) {
	for _, password := range []string{
		strings.Repeat("字", 11),
		strings.Repeat("a", MaxPasswordBytes+1),
		strings.Repeat("\u3000", 12),
		"abcdefghijkl\xff",
		"abcdefghijkl\x00",
		"abcdefghijkl\r",
		"abcdefghijkl\n",
		"abcdefghijkl\u2028",
	} {
		if _, err := HashPassword(password); err == nil {
			t.Fatalf("accepted invalid password with %d bytes", len(password))
		}
	}
}
