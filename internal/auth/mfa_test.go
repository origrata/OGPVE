package auth

import (
	"encoding/base32"
	"strings"
	"testing"
	"time"
)

func TestTOTPRFCVectorAndWindow(t *testing.T) {
	// Secret RFC 4226/6238: ASCII "12345678901234567890"
	secret := base32.StdEncoding.EncodeToString([]byte("12345678901234567890"))
	// Pada T=59 detik counter=1: kode 8-digit RFC adalah 94287082 -> 6 digit 287082
	code, err := GenerateTOTP(secret, time.Unix(59, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if code != "287082" {
		t.Fatalf("TOTP vektor RFC = %s, harap 287082", code)
	}
	if !ValidateTOTP(secret, "287082", time.Unix(59, 0).UTC()) {
		t.Fatal("kode pada jendelanya harus valid")
	}
	// toleransi ±1 jendela
	if !ValidateTOTP(secret, "287082", time.Unix(59+29, 0).UTC()) {
		t.Fatal("kode jendela sebelumnya masih dalam toleransi di awal jendela berikut")
	}
	if ValidateTOTP(secret, "000000", time.Unix(59, 0).UTC()) {
		t.Fatal("kode salah tidak boleh valid")
	}
	if ValidateTOTP(secret, "28708", time.Unix(59, 0).UTC()) {
		t.Fatal("kode 5 digit tidak boleh valid")
	}
}

func TestSecretEncryptionRoundTrip(t *testing.T) {
	key, err := LoadEncryptionKey("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	if err != nil {
		t.Fatal(err)
	}
	enc, err := EncryptSecret(key, "GEZDGNBVGY3TQOJQ")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(enc, "GEZDGNBV") {
		t.Fatal("ciphertext tidak boleh memuat plaintext")
	}
	dec, err := DecryptSecret(key, enc)
	if err != nil || dec != "GEZDGNBVGY3TQOJQ" {
		t.Fatalf("dekripsi: %q err=%v", dec, err)
	}
	otherKey := make([]byte, 32)
	for i := range otherKey {
		otherKey[i] = 0xff
	}
	if _, err := DecryptSecret(otherKey, enc); err == nil {
		t.Fatal("kunci salah harus gagal dekripsi")
	}
	if _, err := LoadEncryptionKey(""); err == nil {
		t.Fatal("kunci kosong harus ErrMFAKeyMissing")
	}
	if _, err := LoadEncryptionKey("a2V5LXBlbmRlawo"); err == nil {
		t.Fatal("kunci bukan 32 byte harus ditolak")
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes, err := GenerateRecoveryCodes(8)
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != 8 || codes[0] == codes[1] {
		t.Fatalf("codes: %v", codes)
	}
	if HashRecoveryCode(codes[0]) != HashRecoveryCode(strings.ToLower(codes[0])) {
		t.Fatal("normalisasi recovery code harus case-insensitive")
	}
}
