package hypervisor

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"ogpve/internal/db"
)

// QGAClient berbicara protokol qemu-guest-agent langsung ke socket
// virtio-serial VM (org.qemu.guest_agent.0). Jalur ini portabel: tidak
// bergantung perintah guest-* di QMP yang tidak ada di sebagian build QEMU.
type QGAClient struct {
	conn net.Conn
	r    *bufio.Reader
}

// GuestSocketPath path socket kanal guest-agent satu VM.
func (m *Manager) GuestSocketPath(vmid int) string {
	return m.runDir() + "/" + strconv.Itoa(vmid) + ".qga.sock"
}

// DialQGA terhubung ke socket guest-agent VM.
func DialQGA(socketPath string) (*QGAClient, error) {
	conn, err := net.DialTimeout("unix", socketPath, 3*time.Second)
	if err != nil {
		return nil, err
	}
	return &QGAClient{conn: conn, r: bufio.NewReader(conn)}, nil
}

// Close menutup koneksi.
func (c *QGAClient) Close() error { return c.conn.Close() }

// Execute menjalankan satu perintah QGA dan mengembalikan isi "return".
func (c *QGAClient) Execute(ctx context.Context, command string) (json.RawMessage, error) {
	if deadline, ok := ctx.Deadline(); ok {
		_ = c.conn.SetDeadline(deadline)
		defer c.conn.SetDeadline(time.Time{})
	}
	req, _ := json.Marshal(map[string]any{"execute": command})
	if _, err := c.conn.Write(append(req, '\n')); err != nil {
		return nil, err
	}
	line, err := c.r.ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	var resp struct {
		Return json.RawMessage `json:"return"`
		Error  *struct {
			Class       string `json:"class"`
			Description string `json:"description"`
		} `json:"error"`
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		return nil, err
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("QGA %s: %s: %s", command, resp.Error.Class, resp.Error.Description)
	}
	if resp.Return == nil {
		return json.RawMessage("{}"), nil
	}
	return resp.Return, nil
}

type guestNetRaw struct {
	Name            string `json:"name"`
	HardwareAddress string `json:"hardware-address"`
	IPAddress       []struct {
		IPAddress     string `json:"ip-address"`
		IPAddressType string `json:"ip-address-type"`
		Prefix        int    `json:"prefix"`
	} `json:"ip-addresses"`
}

// ParseGuestInterfaces mem-parse return guest-network-get-interfaces:
// alamat loopback disaring, sisanya dipertahankan apa adanya.
func ParseGuestInterfaces(raw json.RawMessage) ([]db.GuestInterface, error) {
	var raws []guestNetRaw
	if err := json.Unmarshal(raw, &raws); err != nil {
		return nil, err
	}
	out := []db.GuestInterface{}
	for _, iface := range raws {
		gi := db.GuestInterface{Name: iface.Name, MAC: iface.HardwareAddress, IPs: []string{}}
		for _, addr := range iface.IPAddress {
			if isLoopbackOrInvalid(addr.IPAddress) {
				continue
			}
			gi.IPs = append(gi.IPs, addr.IPAddress)
		}
		out = append(out, gi)
	}
	return out, nil
}

func isLoopbackOrInvalid(s string) bool {
	ip := net.ParseIP(s)
	return ip == nil || ip.IsLoopback()
}

// collectGuestInfo menanyai guest-agent langsung lewat socket kanalnya;
// hasil apa pun yang berhasil didapat disimpan sebagai cache DB.
func (c *Collector) collectGuestInfo(ctx context.Context, vm db.VM) {
	client, err := DialQGA(c.Manager.GuestSocketPath(vm.VMID))
	if err != nil {
		return // belum ada socket / guest agent belum terhubung: bukan error collector
	}
	defer client.Close()

	gctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	info := db.GuestInfo{VMID: vm.VMID}
	anySuccess := false

	if raw, err := client.Execute(gctx, "guest-network-get-interfaces"); err == nil {
		if ifaces, err := ParseGuestInterfaces(raw); err == nil {
			info.Interfaces = ifaces
			anySuccess = true
		}
	}
	if raw, err := client.Execute(gctx, "guest-get-host-name"); err == nil {
		var r struct {
			HostName string `json:"host-name"`
		}
		if err := json.Unmarshal(raw, &r); err == nil && strings.TrimSpace(r.HostName) != "" {
			info.Hostname = r.HostName
			anySuccess = true
		}
	}
	if raw, err := client.Execute(gctx, "guest-get-osinfo"); err == nil {
		var r struct {
			PrettyName string `json:"pretty-name"`
			Name       string `json:"name"`
		}
		if err := json.Unmarshal(raw, &r); err == nil {
			info.OSName = r.PrettyName
			if info.OSName == "" {
				info.OSName = r.Name
			}
			if info.OSName != "" {
				anySuccess = true
			}
		}
	}
	if !anySuccess {
		return
	}
	if prior, err := c.Store.GetGuestInfo(ctx, vm.VMID); err == nil {
		if info.Hostname == "" {
			info.Hostname = prior.Hostname
		}
		if info.OSName == "" {
			info.OSName = prior.OSName
		}
		if len(info.Interfaces) == 0 {
			info.Interfaces = prior.Interfaces
		}
	}
	if err := c.Store.UpsertGuestInfo(ctx, info); err != nil {
		c.logger().Debug("simpan guest info gagal", "vmid", vm.VMID, "error", err)
	}
}
