package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/coder/websocket"
)

// handleConsoleProxy: WS /api/v1/vms/{vmid}/console (wajib auth).
// Menghubungkan browser (noVNC) ke console WebSocket agent node pemilik VM,
// yang pada gilirannya terhubung ke server VNC QEMU di localhost.
func (s *Server) handleConsoleProxy(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	detail, ok := s.vmOr404(w, r, vmid)
	if !ok {
		return
	}
	if detail.VM.Status != "running" && detail.VM.Status != "paused" {
		writeError(w, http.StatusConflict, "vm_not_running", "VM tidak sedang berjalan")
		return
	}

	s.proxyWS(w, r, "/v1/vms/"+strconv.Itoa(vmid)+"/console", vmid, s.vmNodeIDFor(r.Context(), vmid))
}

// proxyWS meneruskan WebSocket browser ke endpoint console agent (VM/container).
// nodeID (hostname node pemilik workload; kosong = agent lokal) menentukan
// agent URL tujuan.
func (s *Server) proxyWS(w http.ResponseWriter, r *http.Request, agentPath string, vmid int, nodeID string) {
	clientConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{})
	if err != nil {
		s.logger.Warn("console ws accept gagal", "vmid", vmid, "error", err)
		return
	}
	defer clientConn.CloseNow()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	agentBase := s.agentURL
	if nodeID != "" {
		agentBase = s.agentURLForNode(r.Context(), nodeID)
	}
	agentWS := strings.Replace(agentBase, "http://", "ws://", 1)
	agentWS = strings.Replace(agentWS, "https://", "wss://", 1)
	agentConn, _, err := websocket.Dial(ctx, agentWS+agentPath, nil)
	if err != nil {
		s.logger.Warn("console dial ke agent gagal", "vmid", vmid, "error", err)
		return
	}
	defer agentConn.CloseNow()

	done := make(chan struct{}, 2)
	go func() {
		defer func() { done <- struct{}{} }()
		for {
			typ, data, err := clientConn.Read(ctx)
			if err != nil {
				return
			}
			if err := agentConn.Write(ctx, typ, data); err != nil {
				return
			}
		}
	}()
	go func() {
		defer func() { done <- struct{}{} }()
		for {
			typ, data, err := agentConn.Read(ctx)
			if err != nil {
				return
			}
			if err := clientConn.Write(ctx, typ, data); err != nil {
				return
			}
		}
	}()
	<-done
}
