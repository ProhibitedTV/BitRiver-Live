package auth

import (
	"crypto/sha256"
	"fmt"
	"testing"
	"time"
)

func TestVerifyTOTP(t *testing.T) {
	secret := "JBSWY3DPEHPK3PXP"
	now := time.Date(2024, time.March, 20, 12, 0, 0, 0, time.UTC)
	code, err := totpCode(secret, now)
	if err != nil {
		t.Fatalf("totpCode error: %v", err)
	}
	ok, err := VerifyTOTP(secret, code, now)
	if err != nil {
		t.Fatalf("VerifyTOTP error: %v", err)
	}
	if !ok {
		t.Fatal("expected code to verify")
	}
}

func TestFreshTOTP(t *testing.T) {
	now := time.Date(2026, time.March, 20, 12, 0, 0, 0, time.UTC)
	secret, err := GenerateMFASecret()
	if err != nil {
		t.Fatal(err)
	}
	code, err := totpCode(secret, now)
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyFreshTOTP(secret, code, now, nil) || VerifyFreshTOTP(secret, code, now.Add(time.Second), &now) || VerifyFreshTOTP(secret, "", now, nil) {
		t.Fatal("fresh authenticator step required")
	}
}

func TestRecoveryCodeMatch(t *testing.T) {
	code := "ABCD3-456EF"
	hash, err := HashRecoveryCode(code)
	if err != nil {
		t.Fatalf("HashRecoveryCode error: %v", err)
	}
	second, err := HashRecoveryCode(code)
	if err != nil || hash == second {
		t.Fatal("missing per-code salt")
	}
	legacy := fmt.Sprintf("%x", sha256.Sum256([]byte(NormalizeMFACode(code))))
	if !MatchRecoveryCode(legacy, code) {
		t.Fatal("legacy hash failed")
	}
	if !MatchRecoveryCode(hash, "abcd3 456ef") {
		t.Fatal("expected recovery code to match normalized input")
	}
	if MatchRecoveryCode(hash, "invalid") {
		t.Fatal("expected recovery code mismatch")
	}
}
