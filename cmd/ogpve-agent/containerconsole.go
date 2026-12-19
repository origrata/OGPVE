package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"

	"ogpve/internal/db"
	"ogpve/internal/dockdrv"
	"ogpve/internal/lxcdrv"
)

type resizeMsg struct {
	Type string `json:"type"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

// containerConsoleHandler adalah WS /v1/containers/{ctid}/console:
// menjalankan lxc-attach di sebuah PTY dan menjembatani WebSocket <-> PTY.
// Frame teks JSON {"type":"resize","cols":N,"rows":M} dari klien mengatur
// ukuran terminal; frame biner/teks lain diteruskan sebagai input ketik.
func containerConsoleHandler(store *db.Store, w http.ResponseWriter, r *http.Request) {
	ctid, err := strconv.Atoi(r.PathValue("ctid"))
	if err != nil || ctid <= 0 {
		http.Error(w, "ctid tidak valid", http.StatusBadRequest)
		return
	}
	wsConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{})
	if err != nil {
		return
	}
	defer wsConn.CloseNow()

	ct, derr := store.GetContainer(r.Context(), ctid)
	if derr == nil && ct.Runtime == "docker" {
		dockerConsoleBridge(store, wsConn, r, ct, ctid)
		return
	}

	cmd := exec.Command("lxc-attach", "-n", lxcdrv.NameFor(ctid))
	cmd.Env = append(cmd.Environ(), "TERM=xterm-256color")
	ptmx, err := pty.Start(cmd)
	if err != nil {
		_ = wsConn.Close(websocket.StatusInternalError, "gagal menjalankan lxc-attach")
		return
	}
	defer ptmx.Close()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	done := make(chan struct{}, 2)
	go func() {
		defer func() { done <- struct{}{} }()
		defer cancel()
		for {
			typ, data, err := wsConn.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageText {
				var rz resizeMsg
				if err := json.Unmarshal(data, &rz); err == nil && rz.Type == "resize" && rz.Cols > 0 && rz.Rows > 0 {
					_ = pty.Setsize(ptmx, &pty.Winsize{Cols: uint16(rz.Cols), Rows: uint16(rz.Rows)})
					continue
				}
			}
			if _, err := ptmx.Write(data); err != nil {
				return
			}
		}
	}()
	go func() {
		defer func() { done <- struct{}{} }()
		defer cancel()
		buf := make([]byte, 32*1024)
		for {
			n, err := ptmx.Read(buf)
			if n > 0 {
				if werr := wsConn.Write(ctx, websocket.MessageBinary, buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				if err != io.EOF {
					_ = err
				}
				return
			}
		}
	}()
	<-done
	_ = cmd.Wait()
}

// dockerConsoleBridge menjembatani WebSocket <-> docker exec TTY (/bin/sh).
func dockerConsoleBridge(_ *db.Store, wsConn *websocket.Conn, r *http.Request, ct db.Container, ctid int) {
	target := ct.RuntimeID
	if target == "" {
		target = fmt.Sprintf("ogpve-%d", ctid)
	}
	client := dockdrv.NewClient("")
	sess, err := client.ExecAttach(r.Context(), target, []string{"/bin/sh"})
	if err != nil {
		wctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = wsConn.Write(wctx, websocket.MessageText,
			[]byte(fmt.Sprintf("Gagal membuka shell di container: %v\r\n", err)))
		return
	}
	defer sess.Conn.Close()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	done := make(chan struct{}, 2)
	go func() {
		defer func() { done <- struct{}{} }()
		defer cancel()
		for {
			typ, data, err := wsConn.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageText {
				var rz resizeMsg
				if err := json.Unmarshal(data, &rz); err == nil && rz.Type == "resize" && rz.Cols > 0 && rz.Rows > 0 {
					_ = sess.Resize(ctx, rz.Rows, rz.Cols)
					continue
				}
			}
			if _, err := sess.Conn.Write(data); err != nil {
				return
			}
		}
	}()
	go func() {
		defer func() { done <- struct{}{} }()
		defer cancel()
		buf := make([]byte, 32*1024)
		for {
			n, err := sess.Conn.Read(buf)
			if n > 0 {
				if werr := wsConn.Write(ctx, websocket.MessageBinary, buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	<-done
}
