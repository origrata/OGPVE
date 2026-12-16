package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Penjaga MFA (opt-in per kebijakan produk):
//   - Default SEMUA user tidak punya MFA aktif; login cukup kata sandi.
//   - Hanya administrator (User.Modify) yang boleh enroll/confirm/disable MFA,
//     untuk dirinya sendiri maupun user lain (route API menegakkannya).
//   - Aktivasi wajib dibuktikan dengan kode TOTP dari authenticator user.

var ErrMFAKeyMissing = errors.New("kunci enkripsi MFA belum dikonfigurasi (env OGPVE_ENCRYPTION_KEY)")

const totpPeriodSeconds = 30

// LoadEncryptionKey memuat kunci AES-256 dari base64 (32 byte).
func LoadEncryptionKey(encoded string) ([]byte, error) {
	if strings.TrimSpace(encoded) == "" {
		return nil, ErrMFAKeyMissing
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		// terima juga base64 tanpa padding/url-safe dari `openssl rand -base64`
		key, err = base64.RawURLEncoding.DecodeString(strings.TrimSpace(encoded))
		if err != nil {
			return nil, fmt.Errorf("OGPVE_ENCRYPTION_KEY bukan base64 valid: %w", err)
		}
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("OGPVE_ENCRYPTION_KEY harus 32 byte (sekarang %d byte)", len(key))
	}
	return key, nil
}

// EncryptSecret mengenkripsi rahasia TOTP (AES-256-GCM, nonce acak di depan ciphertext).
func EncryptSecret(key []byte, plaintext string) (string, error) {
	if len(key) == 0 {
		return "", ErrMFAKeyMissing
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptSecret adalah kebalikan EncryptSecret.
func DecryptSecret(key []byte, encoded string) (string, error) {
	if len(key) == 0 {
		return "", ErrMFAKeyMissing
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(data) < gcm.NonceSize() {
		return "", errors.New("ciphertext MFA terlalu pendek")
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// GenerateTOTPSecret membuat secret baru 20 byte sebagai string base32.
func GenerateTOTPSecret() (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base32.StdEncoding.EncodeToString(b), nil
}

// OTPAuthURI membangun uri otpauth:// untuk QR/manual entry.
func OTPAuthURI(secret, issuer, account string) string {
	label := issuer + ":" + account
	return fmt.Sprintf("otpauth://totp/%s?secret=%s&issuer=%s&digits=6&period=30",
		escapeLabel(label), secret, escapeLabel(issuer))
}

func escapeLabel(s string) string {
	r := strings.NewReplacer(" ", "%20", ":", "%3A")
	return r.Replace(s)
}

// hotp menghitung HOTP RFC4226 6-digit dari counter.
func hotp(secret []byte, counter uint64) string {
	mac := hmac.New(sha1.New, secret)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)
	_, _ = mac.Write(buf[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	code := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) |
		uint32(sum[offset+3])
	return fmt.Sprintf("%06d", code%1000000)
}

func decodeSecret(secretBase32 string) ([]byte, error) {
	s := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secretBase32), " ", ""))
	return base32.StdEncoding.DecodeString(s)
}

// GenerateTOTP menghitung kode TOTP 6-digit untuk waktu t.
func GenerateTOTP(secretBase32 string, t time.Time) (string, error) {
	secret, err := decodeSecret(secretBase32)
	if err != nil {
		return "", err
	}
	counter := uint64(t.Unix()) / totpPeriodSeconds
	return hotp(secret, counter), nil
}

// ValidateTOTP memeriksa kode dengan toleransi ±1 jendela waktu (30 dtk).
func ValidateTOTP(secretBase32, code string, t time.Time) bool {
	secret, err := decodeSecret(secretBase32)
	if err != nil {
		return false
	}
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return false
	}
	counter := uint64(t.Unix()) / totpPeriodSeconds
	for _, delta := range []int64{-1, 0, 1} {
		c := int64(counter) + delta
		if c < 0 {
			continue
		}
		if hotpEqual(hotp(secret, uint64(c)), code) {
			return true
		}
	}
	return false
}

func hotpEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := 0; i < len(a); i++ {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

// HashRecoveryCode adalah hash SHA-256 hex untuk satu recovery code mentah.
func HashRecoveryCode(code string) string {
	sum := sha256.Sum256([]byte(normalizeRecoveryCode(code)))
	return fmt.Sprintf("%x", sum)
}

func normalizeRecoveryCode(code string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
}

// GenerateRecoveryCodes membuat n kode sekali pakai bentuk XXXX-XXXX (hex).
func GenerateRecoveryCodes(n int) ([]string, error) {
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		b := make([]byte, 4)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		hexCode := strings.ToUpper(fmt.Sprintf("%x", b))
		out = append(out, hexCode[:4]+"-"+hexCode[4:])
	}
	return out, nil
}
