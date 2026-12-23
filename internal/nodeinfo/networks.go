// Kolektor jaringan host READ-ONLY untuk halaman Networks — spec:
// docs/superpowers/specs/2026-12-20-networks-page-design.md. Prinsip: never-crash
// (agent tidak boleh mati karena halaman ini) — error perintah/parse → struktur bersih.
package nodeinfo

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// NetworksInfo adalah snapshot kebenaran jaringan host.
type NetworksInfo struct {
	Bridges    []BridgeInfo    `json:"bridges"`
	Interfaces []InterfaceInfo `json:"interfaces"`
	Backend    string          `json:"backend,omitempty"` // networkmanager|netplan|unknown
}

// InterfaceInfo adalah satu interface host kandidat/non-kandidat port bridge.
type InterfaceInfo struct {
	Name         string   `json:"name"`
	Type         string   `json:"type"` // ethernet|wireless|bridge|other
	MAC          string   `json:"mac,omitempty"`
	OperState    string   `json:"operstate,omitempty"`
	IPv4         []string `json:"ipv4,omitempty"`
	SSID         string   `json:"ssid,omitempty"`
	Connection   string   `json:"connection,omitempty"`     // profil NM aktif (wireless)
	BridgePortOf string   `json:"bridge_port_of,omitempty"` // nama bridge bila sudah jadi port
}

// BridgeInfo adalah satu bridge Linux di host + status VLAN-nya. VMs diisi merge
// API dari DB (omitempty — kolektor agent tidak menyentuh DB).
type BridgeInfo struct {
	Name             string     `json:"name"`
	VLANTagFiltering bool       `json:"vlan_filtering"`
	Ports            []PortInfo `json:"ports"`
	VMs              []VMUsage  `json:"vms,omitempty"`
}

// PortInfo adalah satu port (device) bridge beserta entri VLAN-nya.
type PortInfo struct {
	Name  string     `json:"name"`
	Vlans []VlanInfo `json:"vlans"`
}

// VlanInfo satu entri VLAN port: vid + flag pvid/untagged dari `bridge -j vlan show`.
type VlanInfo struct {
	Vid      int  `json:"vid"`
	PVID     bool `json:"pvid"`
	Untagged bool `json:"untagged"`
}

// VMUsage satu VM pemakai bridge (merge API).
type VMUsage struct {
	VMID int64  `json:"vmid"`
	Name string `json:"name"`
}

// sysClassNet root sysfs antarmuka — disuntik unit test.
var sysClassNet = "/sys/class/net"

// netplanDir direktori berkas netplan untuk deteksi backend — disuntik unit test.
var netplanDir = "/etc/netplan"

// runNetCmd eksekusi perintah host — disuntik unit test (fake runner).
var runNetCmd = func(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return string(out), err
}

// CollectNetworks mendaftarkan bridge host + status VLAN (read-only):
// ip -j link show type bridge → daftar bridge (urut nama); per bridge: sysfs
// vlan_filtering + `bridge -j vlan show dev <name>` (asosiasi port→bridge benar;
// map global datar tidak memuat info parent).
func CollectNetworks() NetworksInfo {
	info := NetworksInfo{Bridges: []BridgeInfo{}, Interfaces: []InterfaceInfo{}}
	linksRaw, err := runNetCmd("ip", "-j", "link", "show", "type", "bridge")
	if err != nil {
		return info // never-crash: gagal daftar → kosong
	}
	var links []struct {
		Ifname string `json:"ifname"`
	}
	if err := json.Unmarshal([]byte(linksRaw), &links); err != nil {
		return info
	}
	names := make([]string, 0, len(links))
	for _, l := range links {
		if l.Ifname != "" {
			names = append(names, l.Ifname)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		b := BridgeInfo{Name: name, Ports: []PortInfo{}}
		if raw, err := os.ReadFile(filepath.Join(sysClassNet, name, "bridge", "vlan_filtering")); err == nil {
			b.VLANTagFiltering = strings.TrimSpace(string(raw)) == "1"
		}
		b.Ports = bridgePorts(name)
		info.Bridges = append(info.Bridges, b)
	}
	info.Interfaces = collectInterfaces(info.Bridges)
	info.Backend = detectBackend()
	return info
}

// collectInterfaces mendaftar interface host (never-crash):
// ip -j link/addr show + sysfs (phy80211/device) + info NM best-effort
// untuk wireless terhubung. Loopback dibuang.
func collectInterfaces(bridges []BridgeInfo) []InterfaceInfo {
	ifaces := []InterfaceInfo{}
	linksRaw, err := runNetCmd("ip", "-j", "link", "show")
	if err != nil {
		return ifaces
	}
	var links []struct {
		Ifname    string   `json:"ifname"`
		Address   string   `json:"address"`
		Operstate string   `json:"operstate"`
		Flags     []string `json:"flags"`
	}
	if err := json.Unmarshal([]byte(linksRaw), &links); err != nil {
		return ifaces
	}
	ipv4ByName := map[string][]string{}
	if addrRaw, err := runNetCmd("ip", "-j", "addr", "show"); err == nil {
		var addrs []struct {
			Ifname   string `json:"ifname"`
			AddrInfo []struct {
				Family    string `json:"family"`
				Local     string `json:"local"`
				Prefixlen int    `json:"prefixlen"`
			} `json:"addr_info"`
		}
		if json.Unmarshal([]byte(addrRaw), &addrs) == nil {
			for _, a := range addrs {
				for _, ai := range a.AddrInfo {
					if ai.Family == "inet" && ai.Local != "" {
						ipv4ByName[a.Ifname] = append(ipv4ByName[a.Ifname], fmt.Sprintf("%s/%d", ai.Local, ai.Prefixlen))
					}
				}
			}
		}
	}
	bridgeNames := map[string]bool{}
	portOf := map[string]string{}
	for _, b := range bridges {
		bridgeNames[b.Name] = true
		for _, p := range b.Ports {
			portOf[p.Name] = b.Name
		}
	}
	for _, l := range links {
		if l.Ifname == "" || l.Ifname == "lo" {
			continue
		}
		loopback := false
		for _, f := range l.Flags {
			if f == "LOOPBACK" {
				loopback = true
			}
		}
		if loopback {
			continue
		}
		ifc := InterfaceInfo{
			Name:         l.Ifname,
			MAC:          l.Address,
			OperState:    l.Operstate,
			IPv4:         ipv4ByName[l.Ifname],
			BridgePortOf: portOf[l.Ifname],
		}
		switch {
		case bridgeNames[l.Ifname]:
			ifc.Type = "bridge"
		case exists(filepath.Join(sysClassNet, l.Ifname, "phy80211")):
			ifc.Type = "wireless"
		case exists(filepath.Join(sysClassNet, l.Ifname, "device")):
			ifc.Type = "ethernet"
		default:
			ifc.Type = "other"
		}
		ifaces = append(ifaces, ifc)
	}
	sort.Slice(ifaces, func(i, j int) bool { return ifaces[i].Name < ifaces[j].Name })
	fillWirelessNMInfo(ifaces)
	return ifaces
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// fillWirelessNMInfo mengisi Connection/SSID wireless dari nmcli bila
// tersedia (best-effort: kegagalan dibiarkan kosong).
func fillWirelessNMInfo(ifaces []InterfaceInfo) {
	out, err := runNetCmd("nmcli", "-t", "-f", "DEVICE,TYPE,STATE,CONNECTION", "device")
	if err != nil {
		return
	}
	ssidByConn := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		parts := strings.SplitN(line, ":", 4)
		if len(parts) < 4 || parts[3] == "" {
			continue
		}
		for i := range ifaces {
			if ifaces[i].Name != parts[0] || ifaces[i].Type != "wireless" {
				continue
			}
			ifaces[i].Connection = parts[3]
			ssid, ok := ssidByConn[parts[3]]
			if !ok {
				if sraw, serr := runNetCmd("nmcli", "-t", "-f", "802-11-wireless.ssid", "connection", "show", parts[3]); serr == nil {
					ssid = strings.TrimSpace(strings.SplitN(sraw, "\n", 2)[0])
					// nmcli -t mencetak "802-11-wireless.ssid:<nilai>"; buang prefixnya.
					ssid = strings.TrimPrefix(ssid, "802-11-wireless.ssid:")
				}
				ssidByConn[parts[3]] = ssid
			}
			ifaces[i].SSID = ssid
		}
	}
}

// detectBackend melaporkan pengelola jaringan host: NetworkManager aktif,
// else netplan bila ada berkasnya, else unknown.
func detectBackend() string {
	if out, err := runNetCmd("nmcli", "-t", "-f", "RUNNING", "general"); err == nil {
		if strings.TrimSpace(out) == "running" {
			return "networkmanager"
		}
	}
	for _, pat := range []string{"*.yaml", "*.yml"} {
		if matches, _ := filepath.Glob(filepath.Join(netplanDir, pat)); len(matches) > 0 {
			return "netplan"
		}
	}
	return "unknown"
}

// bridgePorts adalah port satu bridge: semua device di map `vlan` KECUALI nama
// bridge itu sendiri (bridge = switch, bukan port). Error/parse gagal → kosong.
func bridgePorts(bridge string) []PortInfo {
	empty := []PortInfo{}
	raw, err := runNetCmd("bridge", "-j", "vlan", "show", "dev", bridge)
	if err != nil {
		return empty
	}
	var parsed struct {
		VLAN map[string]map[string]struct {
			Flags []string `json:"flags"`
		} `json:"vlan"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil || parsed.VLAN == nil {
		return empty
	}
	ports := make([]PortInfo, 0, len(parsed.VLAN))
	for dev, vlans := range parsed.VLAN {
		if dev == bridge {
			continue
		}
		p := PortInfo{Name: dev, Vlans: []VlanInfo{}}
		for vidStr, fl := range vlans {
			vid, err := strconv.Atoi(vidStr)
			if err != nil {
				continue // vid non-numeric: skip (never-crash)
			}
			v := VlanInfo{Vid: vid}
			for _, f := range fl.Flags {
				switch f {
				case "pvid":
					v.PVID = true
				case "untagged":
					v.Untagged = true
				}
			}
			p.Vlans = append(p.Vlans, v)
		}
		sort.Slice(p.Vlans, func(i, j int) bool { return p.Vlans[i].Vid < p.Vlans[j].Vid })
		ports = append(ports, p)
	}
	sort.Slice(ports, func(i, j int) bool { return ports[i].Name < ports[j].Name })
	return ports
}
