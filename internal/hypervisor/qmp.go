package hypervisor

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"time"
)

// QMPClient adalah client minimal protokol QMP (JSON lines di atas unix socket).
// Cukup untuk perintah lifecycle yang dipakai manager: query-status,
// system_powerdown, quit, system_reset, stop, cont.
type QMPClient struct {
	conn net.Conn
	r    *bufio.Reader
	mu   sync.Mutex
}

// DialQMP terhubung ke socket QMP dan menyelesaikan negosiasi kemampuan.
func DialQMP(socketPath string) (*QMPClient, error) {
	conn, err := net.DialTimeout("unix", socketPath, 5*time.Second)
	if err != nil {
		return nil, err
	}
	c := &QMPClient{conn: conn, r: bufio.NewReader(conn)}
	// Baris pertama adalah sapaan (greeting) QMP.
	if _, err := c.readLine(context.Background()); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("baca greeting QMP: %w", err)
	}
	if _, err := c.Execute(context.Background(), "qmp_capabilities", nil); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("negosiasi QMP: %w", err)
	}
	return c, nil
}

// Close menutup koneksi QMP.
func (c *QMPClient) Close() error { return c.conn.Close() }

// Execute menjalankan satu perintah QMP dan mengembalikan nilai "return".
// Pesan event asinkron (tanpa return/error) dilewati.
func (c *QMPClient) Execute(ctx context.Context, command string, args map[string]any) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	req := map[string]any{"execute": command}
	if args != nil {
		req["arguments"] = args
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = c.conn.SetDeadline(deadline)
		defer c.conn.SetDeadline(time.Time{})
	}
	if _, err := c.conn.Write(append(raw, '\n')); err != nil {
		return nil, err
	}
	for {
		line, err := c.readLine(ctx)
		if err != nil {
			return nil, err
		}
		var msg struct {
			Return json.RawMessage `json:"return"`
			Error  *struct {
				Class       string `json:"class"`
				Description string `json:"description"`
			} `json:"error"`
		}
		if err := json.Unmarshal(line, &msg); err != nil {
			continue // pesan tak dikenal: lewati
		}
		if msg.Error != nil {
			return nil, fmt.Errorf("QMP %s: %s: %s", command, msg.Error.Class, msg.Error.Description)
		}
		if msg.Return != nil {
			return msg.Return, nil
		}
		// event asinkron: lanjut baca
	}
}

func (c *QMPClient) readLine(ctx context.Context) ([]byte, error) {
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = c.conn.SetDeadline(time.Now())
		case <-done:
		}
	}()
	line, err := c.r.ReadBytes('\n')
	close(done)
	_ = c.conn.SetDeadline(time.Time{})
	return line, err
}

// Status adalah hasil query-status (ringkas).
type Status struct {
	Status  string `json:"status"`
	Running bool   `json:"running"`
}

// QueryStatus membaca status guest saat ini.
func (c *QMPClient) QueryStatus(ctx context.Context) (Status, error) {
	raw, err := c.Execute(ctx, "query-status", nil)
	if err != nil {
		return Status{}, err
	}
	var st Status
	if err := json.Unmarshal(raw, &st); err != nil {
		return Status{}, err
	}
	return st, nil
}

// Command menjalankan perintah tanpa argumen dan membuang return-nya.
func (c *QMPClient) Command(ctx context.Context, name string) error {
	_, err := c.Execute(ctx, name, nil)
	return err
}
