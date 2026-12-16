package api

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strconv"

	"ogpve/internal/db"
)

var destPortRangeRe = regexp.MustCompile(`^(\d{1,5})(-(\d{1,5}))?$`)

func validateFirewallRule(in db.NewFirewallRule) string {
	if in.Direction != "in" && in.Direction != "out" {
		return "direction harus in|out"
	}
	if in.Action != "accept" && in.Action != "drop" {
		return "action harus accept|drop"
	}
	switch in.Protocol {
	case "", "all", "tcp", "udp", "icmp":
	default:
		return "protocol harus all|tcp|udp|icmp"
	}
	if in.Source != "" {
		if _, _, err := net.ParseCIDR(in.Source); err != nil && net.ParseIP(in.Source) == nil {
			return "source harus alamat IP atau CIDR yang valid"
		}
	}
	if in.DestPort != "" {
		if in.Protocol == "all" || in.Protocol == "icmp" || in.Protocol == "" {
			return "dest_port hanya untuk tcp/udp"
		}
		m := destPortRangeRe.FindStringSubmatch(in.DestPort)
		if m == nil {
			return "dest_port harus port atau rentang (cth. 443 atau 8000-8010)"
		}
		lo, _ := strconv.Atoi(m[1])
		if lo < 1 || lo > 65535 {
			return "port di luar rentang 1..65535"
		}
		if m[2] != "" {
			hi, _ := strconv.Atoi(m[3])
			if hi < lo || hi > 65535 {
				return "rentang port tidak valid"
			}
		}
	}
	if len(in.Comment) > 128 {
		return "comment maks 128 karakter"
	}
	return ""
}

func decodeRuleBody(w http.ResponseWriter, r *http.Request) (db.NewFirewallRule, bool) {
	var body db.NewFirewallRule
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return body, false
	}
	if msg := validateFirewallRule(body); msg != "" {
		writeError(w, http.StatusBadRequest, "bad_request", msg)
		return body, false
	}
	return body, true
}

// handleListFirewallRules: GET /api/v1/vms/{vmid}/firewall/rules
func (s *Server) handleListFirewallRules(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	rules, err := s.db.ListFirewallRules(r.Context(), vmid)
	if err != nil {
		s.logger.Error("list aturan firewall gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca aturan firewall")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": rules, "firewall_enabled": s.vmFirewallEnabled(w, r, vmid)})
}

func (s *Server) vmFirewallEnabled(w http.ResponseWriter, r *http.Request, vmid int) bool {
	detail, err := s.db.GetVM(r.Context(), vmid)
	if err != nil {
		return false
	}
	return detail.VM.FirewallEnabled
}

// handleCreateFirewallRule: POST /api/v1/vms/{vmid}/firewall/rules
func (s *Server) handleCreateFirewallRule(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	body, ok := decodeRuleBody(w, r)
	if !ok {
		return
	}
	rule, err := s.db.CreateFirewallRule(r.Context(), vmid, body)
	if err != nil {
		s.logger.Error("buat aturan firewall gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membuat aturan firewall")
		return
	}
	writeJSON(w, http.StatusCreated, rule)
}

func parseRuleID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("ruleId"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "ruleId harus bilangan positif")
		return 0, false
	}
	return id, true
}

// handleUpdateFirewallRule: PUT /api/v1/vms/{vmid}/firewall/rules/{ruleId}
func (s *Server) handleUpdateFirewallRule(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	ruleID, ok := parseRuleID(w, r)
	if !ok {
		return
	}
	body, ok := decodeRuleBody(w, r)
	if !ok {
		return
	}
	rule, err := s.db.UpdateFirewallRule(r.Context(), vmid, ruleID, body)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "aturan tidak ada pada VM ini")
		return
	}
	if err != nil {
		s.logger.Error("update aturan firewall gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal mengubah aturan firewall")
		return
	}
	writeJSON(w, http.StatusOK, rule)
}

// handleDeleteFirewallRule: DELETE /api/v1/vms/{vmid}/firewall/rules/{ruleId}
func (s *Server) handleDeleteFirewallRule(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	ruleID, ok := parseRuleID(w, r)
	if !ok {
		return
	}
	if err := s.db.DeleteFirewallRule(r.Context(), vmid, ruleID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "aturan tidak ada pada VM ini")
			return
		}
		s.logger.Error("hapus aturan firewall gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal menghapus aturan firewall")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}

// handleSetFirewall: POST /api/v1/vms/{vmid}/firewall {enabled}
// Mengubah desired state di DB lalu mengantrekan penerapan oleh agent.
func (s *Server) handleSetFirewall(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil || body.Enabled == nil {
		writeError(w, http.StatusBadRequest, "bad_request", "enabled (boolean) wajib diisi")
		return
	}
	detail, err := s.db.SetVMFirewallEnabled(r.Context(), vmid, *body.Enabled)
	if err != nil {
		s.logger.Error("set firewall VM gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal mengubah firewall")
		return
	}
	params, _ := json.Marshal(map[string]any{"vmid": vmid})
	t, aerr := s.enqueueTask(r.Context(), userIDFrom(r), "vm.firewall", params, "vm:"+strconv.Itoa(vmid))
	if aerr != nil {
		// Resource sedang dipakai task lain (mis. start sedang berjalan yang
		// akan membaca desired state terbaru) — perubahan DB tetap berlaku.
		writeJSON(w, http.StatusOK, map[string]any{
			"vmid": vmid, "firewall_enabled": *body.Enabled, "task": nil,
			"warning": aerr.message,
		})
		_ = detail
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"vmid": vmid, "firewall_enabled": *body.Enabled, "task": t,
	})
}
