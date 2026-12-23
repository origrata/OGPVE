// Package authz mendefinisikan privilege granular dan role bawaan (pondasi §13).
//
// Model v1: role-based global (bukan ACL per-objek /vms/{vmid} seperti Proxmox penuh).
// Endpoint API dipetakan ke satu privilege; middleware menolak dengan 403 bila role
// user tidak memilikinya. ACL per-path per-objek adalah iterasi lanjutan di atas
// konstruksi yang sama (Has() adalah satu-satunya titik pemeriksaan).
package authz

import "strings"

// Privilege adalah satu izin granular.
type Privilege string

const (
	// Baca (semua role bawaan memilikinya)
	PrivVMAudit        Privilege = "VM.Audit"
	PrivDatastoreAudit Privilege = "Datastore.Audit"
	PrivSysAudit       Privilege = "Sys.Audit"

	// VM / container
	PrivVMAllocate      Privilege = "VM.Allocate"
	PrivVMClone         Privilege = "VM.Clone"
	PrivVMConfigOptions Privilege = "VM.Config.Options"
	PrivVMConfigDisk    Privilege = "VM.Config.Disk"
	// PrivVMConfigDiskResize khusus administrator: operator sengaja tidak
	// memilikinya (resize disk adalah perubahan kapasitas yang sensitif).
	PrivVMConfigDiskResize Privilege = "VM.Config.Disk.Resize"
	PrivVMConfigNetwork    Privilege = "VM.Config.Network"
	PrivVMPowerMgmt        Privilege = "VM.PowerMgmt"
	PrivVMConsole          Privilege = "VM.Console"
	PrivVMDelete           Privilege = "VM.Delete"
	PrivVMSnapshot         Privilege = "VM.Snapshot"
	PrivVMSnapshotRollback Privilege = "VM.Snapshot.Rollback"
	PrivVMBackup           Privilege = "VM.Backup"

	// Storage
	PrivDatastoreAllocate Privilege = "Datastore.Allocate"

	// Sistem
	PrivUserModify Privilege = "User.Modify"
	// PrivNetworkModify khusus administrator: operator sengaja tidak
	// memilikinya (mengubah bridge host menyentuh interface manajemen).
	PrivNetworkModify Privilege = "Network.Modify"
)

// Role adalah nama role bawaan yang disimpan pada kolom users.role.
const (
	RoleAdministrator = "administrator"
	RoleOperator      = "operator"
	RoleViewer        = "viewer"
)

// AllPrivileges adalah daftar semua privilege (untuk UI/dokumentasi).
var AllPrivileges = []Privilege{
	PrivVMAudit, PrivDatastoreAudit, PrivSysAudit,
	PrivVMAllocate, PrivVMClone, PrivVMConfigOptions, PrivVMConfigDisk, PrivVMConfigNetwork, PrivVMConfigDiskResize,
	PrivVMPowerMgmt, PrivVMConsole, PrivVMDelete, PrivVMSnapshot, PrivVMSnapshotRollback, PrivVMBackup,
	PrivDatastoreAllocate, PrivUserModify, PrivNetworkModify,
}

var auditPrivileges = []Privilege{PrivVMAudit, PrivDatastoreAudit, PrivSysAudit}

var operatorPrivileges = append(append([]Privilege{}, auditPrivileges...),
	PrivVMAllocate, PrivVMClone, PrivVMConfigOptions, PrivVMConfigDisk, PrivVMConfigNetwork,
	PrivVMPowerMgmt, PrivVMConsole, PrivVMSnapshot, PrivVMSnapshotRollback, PrivVMBackup,
	PrivDatastoreAllocate,
	// Operator sengaja TIDAK punya VM.Delete, User.Modify, Network.Modify, dan VM.Config.Disk.Resize.
)

// Roles memetakan nama role -> privilege-nya. Administrator memakai wildcard "*".
var Roles = map[string][]Privilege{
	RoleAdministrator: {"*"},
	RoleOperator:      operatorPrivileges,
	RoleViewer:        append([]Privilege{}, auditPrivileges...),
}

// ValidRole melaporkan apakah nama role dikenal.
func ValidRole(role string) bool {
	_, ok := Roles[role]
	return ok
}

// Has memeriksa apakah role memiliki privilege (administrator = wildcard).
func Has(role string, priv Privilege) bool {
	for _, p := range Roles[role] {
		if p == "*" || p == priv {
			return true
		}
	}
	return false
}

// Grant adalah satu entri ACL: role berlaku pada path (dan semua turunannya).
type Grant struct {
	Path string
	Role string
}

// PathMatches melaporkan apakah grantPath berlaku untuk objectPath:
// "/" berlaku untuk semua; selain itu sama persis atau prefix path + "/".
func PathMatches(grantPath, objectPath string) bool {
	if grantPath == "/" {
		return true
	}
	return objectPath == grantPath || strings.HasPrefix(objectPath, grantPath+"/")
}

// ValidACLPath memvalidasi format path ACL: diawali "/", tanpa "//",
// tanpa trailing slash (kecuali root), hanya [A-Za-z0-9/_-].
func ValidACLPath(p string) bool {
	if p == "" || len(p) > 128 || !strings.HasPrefix(p, "/") {
		return false
	}
	if p != "/" && strings.HasSuffix(p, "/") {
		return false
	}
	if strings.Contains(p, "//") {
		return false
	}
	for _, r := range p {
		if !(r == '/' || r == '-' || r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}

// EffectiveHas memeriksa privilege efektif: role global user ATAU role dari
// grant ACL yang path-nya cocok dengan objectPath request.
func EffectiveHas(globalRole string, grants []Grant, priv Privilege, objectPath string) bool {
	if Has(globalRole, priv) {
		return true
	}
	for _, g := range grants {
		if PathMatches(g.Path, objectPath) && Has(g.Role, priv) {
			return true
		}
	}
	return false
}
