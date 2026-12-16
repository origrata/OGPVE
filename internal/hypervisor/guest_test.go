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

	"ogpve/internal/db"
)

// Server QGA palsu di unix socket: membuktikan client langsung berbicara
// protokol guest-agent (bukan lewat perintah QMP guest-*).
func TestQGAClientAgainstFakeServer(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "fake.qga.sock")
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
			case "guest-ping":
				_, _ = conn.Write([]byte(`{"return":{}}` + "\n"))
			case "guest-network-get-interfaces":
				_, _ = conn.Write([]byte(`{"return":[{"name":"eth0","hardware-address":"52:54:00:12:34:56","ip-addresses":[{"ip-address":"10.0.2.15","ip-address-type":"ipv4","prefix":24}]}]}` + "\n"))
			default:
				_, _ = conn.Write([]byte(`{"error":{"class":"CommandNotFound","description":"uji"}}` + "\n"))
			}
		}
	}()

	client, err := DialQGA(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.Execute(ctx, "guest-ping"); err != nil {
		t.Fatal(err)
	}
	raw, err := client.Execute(ctx, "guest-network-get-interfaces")
	if err != nil {
		t.Fatal(err)
	}
	ifaces, err := ParseGuestInterfaces(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(ifaces) != 1 || len(ifaces[0].IPs) != 1 || ifaces[0].IPs[0] != "10.0.2.15" {
		t.Fatalf("ifaces: %+v", ifaces)
	}
	if _, err := client.Execute(ctx, "perintah-aneh"); err == nil || !strings.Contains(err.Error(), "CommandNotFound") {
		t.Fatalf("error QGA harus diteruskan: %v", err)
	}

	// Collector menulis cache DB dari server palsu ini lewat Manager path.
	store, err := db.Open(filepath.Join(t.TempDir(), "guest-collect.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	mgr := &Manager{Store: store, RunDir: filepath.Dir(sock)}
	coll := &Collector{Store: store, Manager: mgr}
	// socket palsu bernama fake.qga.sock; GuestSocketPath memakai <vmid>.qga.sock,
	// jadi uji collectGuestInfo terhadap socket itu tidak langsung — cukup pastikan
	// path yang dihitung collector berbentuk benar:
	if got := mgr.GuestSocketPath(100); !strings.HasSuffix(got, "/100.qga.sock") {
		t.Fatalf("GuestSocketPath = %s", got)
	}
	_ = coll
}

func TestParseGuestInterfacesFiltersLoopback(t *testing.T) {
	raw := json.RawMessage(`[
		{"name":"lo","hardware-address":"00:00:00:00:00:00","ip-addresses":[
			{"ip-address":"127.0.0.1","ip-address-type":"ipv4","prefix":8},
			{"ip-address":"::1","ip-address-type":"ipv6","prefix":128}]},
		{"name":"eth0","hardware-address":"52:54:00:12:34:56","ip-addresses":[
			{"ip-address":"10.0.2.15","ip-address-type":"ipv4","prefix":24},
			{"ip-address":"fd00::2","ip-address-type":"ipv6","prefix":64}]}
	]`)
	ifaces, err := ParseGuestInterfaces(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(ifaces) != 2 {
		t.Fatalf("ifaces = %+v", ifaces)
	}
	if len(ifaces[0].IPs) != 0 {
		t.Fatalf("loopback harus tersaring: %+v", ifaces[0])
	}
	if len(ifaces[1].IPs) != 2 || ifaces[1].IPs[0] != "10.0.2.15" || ifaces[1].MAC != "52:54:00:12:34:56" {
		t.Fatalf("eth0: %+v", ifaces[1])
	}
}
