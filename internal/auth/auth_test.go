package auth

import (
	"strings"
	"testing"
	"time"
)

func TestPassword(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil || !strings.HasPrefix(h, "$argon2id$") {
		t.Fatal(h, err)
	}
	if !VerifyPassword(h, "correct horse battery") || VerifyPassword(h, "wrong password!") || VerifyPassword("junk", "x") {
		t.Fatal("verify")
	}
	if CheckPasswordRules("short") == nil || CheckPasswordRules("long enough pass") != nil {
		t.Fatal("rules")
	}
}

// RFC 6238 appendix B test vector (SHA-1, 8 digits, here the last 6).
func TestTOTPVector(t *testing.T) {
	secret := b32.EncodeToString([]byte("12345678901234567890"))
	code, _ := TOTPCode(secret, 59/30)
	if code != "287082" { // 94287082 truncated to 6 digits
		t.Fatalf("got %s", code)
	}
	now := time.Unix(1111111109, 0)
	c, _ := TOTPCode(secret, now.Unix()/30)
	step, ok := VerifyTOTP(secret, c, now.Add(25*time.Second), 0)
	if !ok {
		t.Fatal("adjacent step not accepted")
	}
	if _, ok := VerifyTOTP(secret, c, now, step); ok {
		t.Fatal("replayed code accepted")
	}
	if !strings.HasPrefix(TOTPURL("SignalsMesh", "a@b.c", secret), "otpauth://totp/SignalsMesh:a@b.c?") {
		t.Fatal(TOTPURL("SignalsMesh", "a@b.c", secret))
	}
	if rc := NewRecoveryCodes(3); len(rc) != 3 || len(rc[0]) != 14 {
		t.Fatal(rc)
	}
}

func TestSealer(t *testing.T) {
	s, err := NewSealer("MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE=")
	if err != nil {
		t.Fatal(err)
	}
	ct, _ := s.Seal("hunter2", "secret:1")
	if pt, err := s.Open(ct, "secret:1"); err != nil || pt != "hunter2" {
		t.Fatal(pt, err)
	}
	if _, err := s.Open(ct, "secret:2"); err == nil {
		t.Fatal("aad not checked")
	}
	none, _ := NewSealer("")
	if _, err := none.Seal("x", ""); err != ErrNoKey {
		t.Fatal(err)
	}
	if _, err := NewSealer("short"); err == nil {
		t.Fatal("bad key accepted")
	}
}
