package auth

import (
	"context"
	"path/filepath"
	"testing"

	"ogpve/internal/db"
)

func TestHashAndVerifyPassword(t *testing.T) {
	hash, err := HashPassword("kata-sandi-benar")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword("kata-sandi-benar", hash) {
		t.Fatal("password benar harus lolos")
	}
	if VerifyPassword("kata-sandi-salah", hash) {
		t.Fatal("password salah harus ditolak")
	}
	if VerifyPassword("apa-saja", "bukan-hash") {
		t.Fatal("hash rusak harus ditolak")
	}
}

func TestTokenHashIsNotRaw(t *testing.T) {
	raw, err := GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	if HashToken(raw) == raw || HashToken(raw) != HashToken(raw) {
		t.Fatal("hash token harus deterministik dan berbeda dari raw")
	}
}

func TestSeedAdminOnlyOnce(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "seed.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	created, generated, err := SeedAdmin(ctx, store, "admin", "")
	if err != nil || !created || generated == "" {
		t.Fatalf("seed pertama: created=%v generated=%q err=%v", created, generated, err)
	}
	user, err := store.UserByUsername(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(generated, user.PasswordHash) {
		t.Fatal("password generated harus cocok dengan hash tersimpan")
	}

	// Kedua kali: tidak membuat user baru, tidak mengubah password.
	created2, generated2, err := SeedAdmin(ctx, store, "admin", "password-baru")
	if err != nil || created2 || generated2 != "" {
		t.Fatalf("seed kedua harus no-op: created=%v generated=%q err=%v", created2, generated2, err)
	}
}
