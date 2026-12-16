package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/coder/websocket"

	"ogpve/internal/hypervisor"
)

// consoleHandler adalah WS /v1/vms/{vmid}/console: menjembatani browser <-> VNC QEMU.
func consoleHandler(w http.ResponseWriter, r *http.Request) {
	vmid, err := strconv.Atoi(r.PathValue("vmid"))
	if err != nil || vmid <= 0 {
		http.Error(w, "vmid tidak valid", http.StatusBadRequest)
		return
	}
	wsConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{})
	if err != nil {
		return
	}
	defer wsConn.CloseNow()

	vncAddr := "127.0.0.1:" + strconv.Itoa(hypervisor.VNCPortFor(vmid))
	tcpConn, err := net.DialTimeout("tcp", vncAddr, 5*time.Second)
	if err != nil {
		_ = wsConn.Close(websocket.StatusInternalError, "VNC tidak terhubung")
		return
	}
	defer tcpConn.Close()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	done := make(chan struct{}, 2)
	go func() {
		defer func() { done <- struct{}{} }()
		for {
			typ, data, err := wsConn.Read(ctx)
			if err != nil {
				return
			}
			_ = typ
			if _, err := tcpConn.Write(data); err != nil {
				return
			}
		}
	}()
	go func() {
		defer func() { done <- struct{}{} }()
		buf := make([]byte, 32*1024)
		for {
			n, err := tcpConn.Read(buf)
			if n > 0 {
				if werr := wsConn.Write(ctx, websocket.MessageBinary, buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				if err != io.EOF {
					// koneksi putus di tengah adalah akhir yang wajar untuk console
				}
				return
			}
		}
	}()
	<-done
}
