package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"

	"ogpve/internal/db"
)

// SeedAdmin membuat user administrator pertama bila tabel users masih kosong.
// Bila password kosong, password acak digenerate dan dikembalikan pada generated
// untuk ditampilkan SEKALI oleh pemanggil (log startup). Bila user sudah ada,
// tidak mengubah apa pun (created=false).
func SeedAdmin(ctx context.Context, store *db.Store, username, password string) (created bool, generated string, err error) {
	count, err := store.CountUsers(ctx)
	if err != nil {
		return false, "", err
	}
	if count > 0 {
		return false, "", nil
	}
	username = strings.TrimSpace(username)
	if username == "" {
		username = "admin"
	}
	if password == "" {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			return false, "", err
		}
		generated = hex.EncodeToString(b)
		password = generated
	}
	hash, err := HashPassword(password)
	if err != nil {
		return false, "", err
	}
	if _, err := store.CreateUser(ctx, username, hash, "administrator"); err != nil {
		return false, "", err
	}
	return true, generated, nil
}
