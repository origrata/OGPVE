// Package authz mendefinisikan privilege granular dan role bawaan (pondasi §13).
//
// Model v1: role-based global (bukan ACL per-objek /vms/{vmid} seperti Proxmox penuh).
// Endpoint API dipetakan ke satu privilege; middleware menolak dengan 403 bila role
// user tidak memilikinya. ACL per-path per-objek adalah iterasi lanjutan di atas
// konstruksi yang sama (Has() adalah satu-satunya titik pemeriksaan).
package authz

// Privilege adalah satu izin granular.
type Privilege string

const (
	// Baca (semua role bawaan memilikinya)
	PrivVMAudit        Privilege = "VM.Audit"
	PrivDatastoreAudit Privilege = "Datastore.Audit"
	PrivSysAudit       Privilege = "Sys.Audit"

	// VM / container
	PrivVMAllocate         Privilege = "VM.Allocate"
	PrivVMClone            Privilege = "VM.Clone"
	PrivVMConfigOptions    Privilege = "VM.Config.Options"
	PrivVMConfigDisk       Privilege = "VM.Config.Disk"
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
	PrivVMAllocate, PrivVMClone, PrivVMConfigOptions, PrivVMConfigDisk, PrivVMConfigNetwork,
	PrivVMPowerMgmt, PrivVMConsole, PrivVMDelete, PrivVMSnapshot, PrivVMSnapshotRollback, PrivVMBackup,
	PrivDatastoreAllocate, PrivUserModify,
}

var auditPrivileges = []Privilege{PrivVMAudit, PrivDatastoreAudit, PrivSysAudit}

var operatorPrivileges = append(append([]Privilege{}, auditPrivileges...),
	PrivVMAllocate, PrivVMClone, PrivVMConfigOptions, PrivVMConfigDisk, PrivVMConfigNetwork,
	PrivVMPowerMgmt, PrivVMConsole, PrivVMSnapshot, PrivVMSnapshotRollback, PrivVMBackup,
	PrivDatastoreAllocate,
	// Operator sengaja TIDAK punya VM.Delete dan User.Modify.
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
