// Kolektor jaringan host READ-ONLY untuk halaman Networks — spec:
// docs/superpowers/specs/2026-12-20-networks-page-design.md. Prinsip: never-crash
// (agent tidak boleh mati karena halaman ini) — error perintah/parse → struktur bersih.
package nodeinfo

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// NetworksInfo adalah snapshot kebenaran jaringan host.
type NetworksInfo struct {
	Bridges []BridgeInfo `json:"bridges"`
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
	info := NetworksInfo{Bridges: []BridgeInfo{}}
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
	return info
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
