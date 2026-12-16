package db

import (
	"context"
	"database/sql"
	"errors"
)

// FirewallRule adalah satu aturan firewall VM.
type FirewallRule struct {
	ID        int64  `json:"id"`
	VMID      int    `json:"vmid"`
	Direction string `json:"direction"` // in|out
	Action    string `json:"action"`    // accept|drop
	Protocol  string `json:"protocol"`  // all|tcp|udp|icmp
	Source    string `json:"source"`
	DestPort  string `json:"dest_port"`
	Comment   string `json:"comment"`
	Position  int    `json:"position"`
	Enabled   bool   `json:"enabled"`
	CreatedAt string `json:"created_at"`
}

// NewFirewallRule adalah input aturan baru (tanpa ID/waktu).
type NewFirewallRule struct {
	Direction string `json:"direction"`
	Action    string `json:"action"`
	Protocol  string `json:"protocol,omitempty"`
	Source    string `json:"source,omitempty"`
	DestPort  string `json:"dest_port,omitempty"`
	Comment   string `json:"comment,omitempty"`
	Position  int    `json:"position,omitempty"`
	Enabled   *bool  `json:"enabled,omitempty"`
}

const fwRuleColumns = `id, vm_id, direction, action, protocol, source, dest_port, comment, position, enabled, created_at`

func scanFWRule(row interface{ Scan(dest ...any) error }) (FirewallRule, error) {
	var r FirewallRule
	var internalVMID int64
	var enabled int
	err := row.Scan(&r.ID, &internalVMID, &r.Direction, &r.Action, &r.Protocol, &r.Source, &r.DestPort, &r.Comment, &r.Position, &enabled, &r.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return FirewallRule{}, ErrNotFound
	}
	r.Enabled = enabled != 0
	r.VMID = int(internalVMID) // sementara internal; diganti VMID publik oleh pemanggil
	return r, err
}

func (s *Store) fillRuleVMID(ctx context.Context, rule *FirewallRule) error {
	vmid, err := s.resolveVMID(ctx, int64(rule.VMID))
	if err != nil {
		return err
	}
	rule.VMID = vmid
	return nil
}

// ListFirewallRules memuat aturan VM urut position,id (VMID publik -> internal).
func (s *Store) ListFirewallRules(ctx context.Context, vmid int) ([]FirewallRule, error) {
	detail, err := s.GetVM(ctx, vmid)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx,
		`SELECT `+fwRuleColumns+` FROM vm_firewall_rules WHERE vm_id = ? ORDER BY position, id`, detail.VM.ID)
	if err != nil {
		return nil, err
	}
	out := []FirewallRule{}
	for rows.Next() {
		r, err := scanFWRule(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		r.VMID = vmid
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	return out, nil
}

// CreateFirewallRule menambah aturan; position 0 = sambung di akhir urutan.
func (s *Store) CreateFirewallRule(ctx context.Context, vmid int, in NewFirewallRule) (FirewallRule, error) {
	detail, err := s.GetVM(ctx, vmid)
	if err != nil {
		return FirewallRule{}, err
	}
	proto := in.Protocol
	if proto == "" {
		proto = "all"
	}
	enabled := 1
	if in.Enabled != nil && !*in.Enabled {
		enabled = 0
	}
	pos := in.Position
	if pos <= 0 {
		var maxPos int
		_ = s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(position), 0) FROM vm_firewall_rules WHERE vm_id = ?`, detail.VM.ID).Scan(&maxPos)
		pos = maxPos + 1
	}
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO vm_firewall_rules(vm_id, direction, action, protocol, source, dest_port, comment, position, enabled)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		detail.VM.ID, in.Direction, in.Action, proto, in.Source, in.DestPort, in.Comment, pos, enabled)
	if err != nil {
		return FirewallRule{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return FirewallRule{}, err
	}
	rule, err := scanFWRule(s.DB.QueryRowContext(ctx, `SELECT `+fwRuleColumns+` FROM vm_firewall_rules WHERE id = ?`, id))
	if err != nil {
		return FirewallRule{}, err
	}
	rule.VMID = vmid
	return rule, nil
}

// GetFirewallRule mengambil satu aturan (memastikan milik VM yang dimaksud).
func (s *Store) GetFirewallRule(ctx context.Context, vmid int, ruleID int64) (FirewallRule, error) {
	detail, err := s.GetVM(ctx, vmid)
	if err != nil {
		return FirewallRule{}, err
	}
	rule, err := scanFWRule(s.DB.QueryRowContext(ctx,
		`SELECT `+fwRuleColumns+` FROM vm_firewall_rules WHERE id = ? AND vm_id = ?`, ruleID, detail.VM.ID))
	if err != nil {
		return FirewallRule{}, err
	}
	rule.VMID = vmid
	return rule, nil
}

// UpdateFirewallRule mengubah satu aturan secara penuh.
func (s *Store) UpdateFirewallRule(ctx context.Context, vmid int, ruleID int64, in NewFirewallRule) (FirewallRule, error) {
	if _, err := s.GetFirewallRule(ctx, vmid, ruleID); err != nil {
		return FirewallRule{}, err
	}
	proto := in.Protocol
	if proto == "" {
		proto = "all"
	}
	enabled := 1
	if in.Enabled != nil && !*in.Enabled {
		enabled = 0
	}
	pos := in.Position
	if pos <= 0 {
		pos = int(ruleID) // pertahankan urutan kasar; pemanggil UI mengirim position eksplisit
	}
	if _, err := s.DB.ExecContext(ctx, `
		UPDATE vm_firewall_rules SET direction = ?, action = ?, protocol = ?, source = ?,
			dest_port = ?, comment = ?, position = ?, enabled = ?
		WHERE id = ?`, in.Direction, in.Action, proto, in.Source, in.DestPort, in.Comment, pos, enabled, ruleID); err != nil {
		return FirewallRule{}, err
	}
	return s.GetFirewallRule(ctx, vmid, ruleID)
}

// DeleteFirewallRule menghapus satu aturan milik VM.
func (s *Store) DeleteFirewallRule(ctx context.Context, vmid int, ruleID int64) error {
	if _, err := s.GetFirewallRule(ctx, vmid, ruleID); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM vm_firewall_rules WHERE id = ?`, ruleID)
	return err
}

// SetVMFirewallEnabled menghidupkan/mematikan firewall VM (aturan tetap tersimpan).
func (s *Store) SetVMFirewallEnabled(ctx context.Context, vmid int, enabled bool) (VMDetail, error) {
	if _, err := s.GetVM(ctx, vmid); err != nil {
		return VMDetail{}, err
	}
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE vms SET firewall_enabled = ?, updated_at = datetime('now') WHERE vmid = ?`, boolToInt(enabled), vmid); err != nil {
		return VMDetail{}, err
	}
	return s.GetVM(ctx, vmid)
}
