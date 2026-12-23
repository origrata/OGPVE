// Package hostnet mengeksekusi konfigurasi bridge host dari panel API
// (spec: docs/superpowers/specs/2026-12-23-network-bridge-ui-design.md).
// Backend v1 hanya NetworkManager; kegagalan sesudah mutasi wajib
// rollback ke profil standalone semula. Password tidak pernah masuk
// package ini: port Wi-Fi selalu memakai profil NM yang sudah ada.
package hostnet

import "regexp"

var bridgeNameRe = regexp.MustCompile(`^vmbr[0-9]+$`)

// ValidBridgeName melaporkan apakah nama layak menjadi nama bridge
// yang dibuat dari UI (vmbr<angka>, gaya Proxmox).
func ValidBridgeName(name string) bool {
	return bridgeNameRe.MatchString(name)
}
