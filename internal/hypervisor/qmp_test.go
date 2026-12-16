package hypervisor

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Server QMP palsu: greeting -> terima qmp_capabilities -> event perantara ->
// jawab query-status. Menguji framing JSON-lines client kami.
func TestDialQMPTimesOutWithoutGreeting(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "silent.qmp")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		time.Sleep(30 * time.Second) // tidak pernah menyapa
	}()
	start := time.Now()
	_, err = DialQMP(sock)
	if err == nil {
		t.Fatal("handshake tanpa greeting harus gagal")
	}
	if elapsed := time.Since(start); elapsed > 8*time.Second {
		t.Fatalf("DialQMP menggantung %v, harus timeout ~5 dtk", elapsed)
	}
}

func TestQMPClientAgainstFakeServer(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "fake.qmp")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		_, _ = conn.Write([]byte(`{"QMP":{"version":{"qemu":{"major":8,"minor":2,"micro":0},"package":"uji"},"capabilities":[]}}` + "\n"))
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				return
			}
			var req struct {
				Execute string `json:"execute"`
			}
			_ = json.Unmarshal(line, &req)
			switch req.Execute {
			case "qmp_capabilities":
				_, _ = conn.Write([]byte(`{"return":{}}` + "\n"))
			case "query-status":
				// event asinkron dulu, baru jawaban — client harus melewatinya
				_, _ = conn.Write([]byte(`{"timestamp":{"seconds":1,"microseconds":0},"event":"RESET"}` + "\n"))
				_, _ = conn.Write([]byte(`{"return":{"status":"running","singlestep":false,"running":true}}` + "\n"))
			case "system_reset":
				_, _ = conn.Write([]byte(`{"return":{}}` + "\n"))
			default:
				_, _ = conn.Write([]byte(`{"error":{"class":"CommandNotFound","desc":"uji"}}` + "\n"))
			}
		}
	}()

	client, err := DialQMP(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := client.QueryStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != "running" || !st.Running {
		t.Fatalf("status: %+v", st)
	}
	if err := client.Command(ctx, "system_reset"); err != nil {
		t.Fatal(err)
	}
	err = client.Command(ctx, "perintah-aneh")
	if err == nil || !strings.Contains(err.Error(), "CommandNotFound") {
		t.Fatalf("error QMP tidak diteruskan: %v", err)
	}
}
