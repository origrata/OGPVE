package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// GuestInterface adalah satu antarmuka guest dari qemu-guest-agent.
type GuestInterface struct {
	Name string   `json:"name"`
	MAC  string   `json:"mac,omitempty"`
	IPs  []string `json:"ips"`
}

// GuestInfo adalah cache terakhir info guest-agent satu VM.
type GuestInfo struct {
	VMID       int              `json:"vmid"`
	Hostname   string           `json:"hostname"`
	OSName     string           `json:"os_name"`
	Interfaces []GuestInterface `json:"interfaces"`
	UpdatedAt  string           `json:"updated_at"`
}

// UpsertGuestInfo menyimpan snapshot info guest terbaru untuk VM.
func (s *Store) UpsertGuestInfo(ctx context.Context, info GuestInfo) error {
	ipsJSON, err := json.Marshal(info.Interfaces)
	if err != nil {
		return err
	}
	if info.Interfaces == nil {
		ipsJSON = []byte("[]")
	}
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO vm_guest_info(vmid, hostname, os_name, ips_json, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(vmid) DO UPDATE SET hostname = excluded.hostname,
			os_name = excluded.os_name, ips_json = excluded.ips_json, updated_at = excluded.updated_at`,
		info.VMID, info.Hostname, info.OSName, string(ipsJSON), time.Now().UTC().Format("2006-01-02 15:04:05"))
	return err
}

// GetGuestInfo mengambil cache info guest; ErrNotFound bila belum pernah terisi.
func (s *Store) GetGuestInfo(ctx context.Context, vmid int) (GuestInfo, error) {
	var info GuestInfo
	var ipsJSON string
	err := s.DB.QueryRowContext(ctx,
		`SELECT vmid, hostname, os_name, ips_json, updated_at FROM vm_guest_info WHERE vmid = ?`, vmid).
		Scan(&info.VMID, &info.Hostname, &info.OSName, &ipsJSON, &info.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return GuestInfo{}, ErrNotFound
	}
	if err != nil {
		return GuestInfo{}, err
	}
	if err := json.Unmarshal([]byte(ipsJSON), &info.Interfaces); err != nil {
		return GuestInfo{}, err
	}
	if info.Interfaces == nil {
		info.Interfaces = []GuestInterface{}
	}
	return info, nil
}
