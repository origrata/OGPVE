package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"strings"
)

// VM adalah definisi satu mesin virtual (desired state; status aktual diverifikasi M5).
type VM struct {
	ID              int64  `json:"id"`
	VMID            int    `json:"vmid"`
	Name            string `json:"name"`
	NodeID          string `json:"node_id"`
	Status          string `json:"status"`
	Cores           int    `json:"cores"`
	MemoryMB        int    `json:"memory_mb"`
	MachineType     string `json:"machine_type"`
	BIOS            string `json:"bios"`
	BootOrder       string `json:"boot_order"`
	Template        bool   `json:"template"`
	FirewallEnabled bool   `json:"firewall_enabled"`
	UserID          *int64 `json:"user_id,omitempty"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

// VMDisk adalah satu disk VM pada satu storage.
type VMDisk struct {
	ID           int64  `json:"id"`
	VMID         int64  `json:"vm_id"`
	StorageID    int64  `json:"storage_id"`
	Bus          string `json:"bus"`
	Position     int    `json:"position"`
	SizeGB       int    `json:"size_gb"`
	Format       string `json:"format"`
	Filename     string `json:"filename"`
	Cache        string `json:"cache"`
	Readonly     bool   `json:"readonly"`
	SourceFileID *int64 `json:"source_file_id,omitempty"` // asal import (storage_files), bila hasil salinan
}

// VMNIC adalah satu antarmuka jaringan VM.
type VMNIC struct {
	ID      int64  `json:"id"`
	VMID    int64  `json:"vm_id"`
	Model   string `json:"model"`
	Bridge  string `json:"bridge"`
	VLANTag *int   `json:"vlan_tag,omitempty"`
	MAC     string `json:"mac"`
	// HostFwd forward TCP host->guest "hostport:guestport[,...]"; hanya berarti
	// di mode jaringan user (SLiRP), bind ke 127.0.0.1 host.
	HostFwd string `json:"hostfwd,omitempty"`
}

// VMCloudInit adalah konfigurasi cloud-init satu VM (baris opsional).
type VMCloudInit struct {
	VMID        int64  `json:"vm_id"`
	User        string `json:"user"`
	Password    string `json:"password"` // kata sandi user pertama (plaintext, seperti Proxmox)
	SSHKeys     string `json:"sshkeys"`
	IPConfig    string `json:"ipconfig"`
	Nameserver  string `json:"nameserver"`
	DNSDomain   string `json:"dns_domain"`            // domain pencarian DNS (nameservers.search)
	Packages    string `json:"packages,omitempty"`    // satu paket per baris (cloud-init `packages:`)
	Autoinstall bool   `json:"autoinstall,omitempty"` // install dari ISO tanpa pengawasan (subiquity autoinstall)
}

// VMDetail adalah VM lengkap dengan disk, NIC, dan cloud-init-nya.
type VMDetail struct {
	VM        VM           `json:"vm"`
	Disks     []VMDisk     `json:"disks"`
	NICs      []VMNIC      `json:"nics"`
	CloudInit *VMCloudInit `json:"cloudinit,omitempty"`
}

// NewDisk adalah input disk baru; Position dihitung DB (per bus).
// Filename kosong = dihitung DB (disk-<bus><pos>.<format>); terisi hanya untuk
// CD-ROM ISO (bus ide + readonly) yang menunjuk berkas ISO terunggah.
// SourceFileID>0 berarti salin isi berkas import tersebut sebagai isi disk awal
// (ukuran pada berkas sumber yang dipakai; SizeGB diabaikan untuk salinan) —
// khusus disk CD-ROM ISO, berkas sumber ditautkan langsung tanpa disalin.
type NewDisk struct {
	StorageID    int64  `json:"storage_id"`
	Bus          string `json:"bus"`
	SizeGB       int    `json:"size_gb"`
	Format       string `json:"format"`
	Filename     string `json:"filename,omitempty"`
	Cache        string `json:"cache,omitempty"`
	Readonly     bool   `json:"readonly,omitempty"`
	SourceFileID int64  `json:"source_file_id,omitempty"`
}

// NewNIC adalah input NIC baru.
type NewNIC struct {
	Model   string `json:"model,omitempty"`
	Bridge  string `json:"bridge,omitempty"`
	VLANTag *int   `json:"vlan_tag,omitempty"`
	MAC     string `json:"mac,omitempty"`
	// HostFwd forward TCP host->guest "hostport:guestport[,...]"; hanya berarti
	// di mode jaringan user (SLiRP), bind ke 127.0.0.1 host.
	HostFwd string `json:"hostfwd,omitempty"`
}

// NewVM adalah input pembuatan VM (VMID dialokasikan DB: mulai 100).
type NewVM struct {
	Name            string       `json:"name"`
	NodeID          string       `json:"node_id,omitempty"` // hostname node tujuan; kosong = lokal/tanpa penargetan
	Cores           int          `json:"cores"`
	MemoryMB        int          `json:"memory_mb"`
	MachineType     string       `json:"machine_type,omitempty"`
	BIOS            string       `json:"bios,omitempty"`
	BootOrder       string       `json:"boot_order,omitempty"`
	FirewallEnabled bool         `json:"firewall_enabled,omitempty"`
	UserID          *int64       `json:"-"`
	Disks           []NewDisk    `json:"disks,omitempty"`
	NICs            []NewNIC     `json:"nics,omitempty"`
	CloudInit       *VMCloudInit `json:"cloudinit,omitempty"`
}

const vmColumns = `id, vmid, name, node_id, status, cores, memory_mb, machine_type, bios, boot_order, template, user_id, created_at, updated_at, firewall_enabled`

func scanVM(row interface{ Scan(dest ...any) error }) (VM, error) {
	var v VM
	var tmpl, fw int
	err := row.Scan(&v.ID, &v.VMID, &v.Name, &v.NodeID, &v.Status, &v.Cores, &v.MemoryMB,
		&v.MachineType, &v.BIOS, &v.BootOrder, &tmpl, &v.UserID, &v.CreatedAt, &v.UpdatedAt, &fw)
	if errors.Is(err, sql.ErrNoRows) {
		return VM{}, ErrNotFound
	}
	v.Template = tmpl != 0
	v.FirewallEnabled = fw != 0
	return v, err
}

func diskFilename(bus string, pos int, format string) string {
	return fmt.Sprintf("disk-%s%d.%s", bus, pos, format)
}

// CreateVM membuat VM + disk + NIC + cloud-init dalam satu transaksi.
// VMID = max(vmid)+1 (mulai 100) di dalam transaksi yang sama.
func (s *Store) CreateVM(ctx context.Context, in NewVM) (VMDetail, error) {
	if in.MachineType == "" {
		in.MachineType = "q35"
	}
	if in.BIOS == "" {
		in.BIOS = "seabios"
	}
	if in.BootOrder == "" {
		in.BootOrder = "disk"
	}
	if in.Cores <= 0 {
		in.Cores = 1
	}
	if in.MemoryMB <= 0 {
		in.MemoryMB = 512
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return VMDetail{}, err
	}
	defer tx.Rollback() // nol bila sudah Commit

	res, err := tx.ExecContext(ctx, `
		INSERT INTO vms(vmid, name, node_id, cores, memory_mb, machine_type, bios, boot_order, user_id, firewall_enabled)
		VALUES ((SELECT COALESCE(MAX(vmid), 99) + 1 FROM vms), ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.Name, in.NodeID, in.Cores, in.MemoryMB, in.MachineType, in.BIOS, in.BootOrder, in.UserID, boolToInt(in.FirewallEnabled))
	if err != nil {
		return VMDetail{}, err
	}
	vmInternalID, err := res.LastInsertId()
	if err != nil {
		return VMDetail{}, err
	}

	posByBus := map[string]int{}
	importedImage := false
	for _, d := range in.Disks {
		bus := d.Bus
		if bus == "" {
			bus = "virtio"
		}
		if d.SourceFileID > 0 && bus != "ide" {
			// Disk dari image impor/cloud (BUKAN CD-ROM ISO): guest-nya
			// cloud image yang hidup dari cloud-init.
			importedImage = true
		}
		format := d.Format
		if format == "" {
			format = "qcow2"
		}
		cache := d.Cache
		if cache == "" {
			cache = "none"
		}
		pos := posByBus[bus]
		posByBus[bus] = pos + 1
		filename := diskFilename(bus, pos, format)
		if d.Filename != "" {
			filename = path.Base(d.Filename)
		}
		var srcID any
		if d.SourceFileID > 0 {
			srcID = d.SourceFileID
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO vm_disks(vm_id, storage_id, bus, position, size_gb, format, filename, cache, readonly, source_file_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			vmInternalID, d.StorageID, bus, pos, d.SizeGB, format, filename, cache, boolToInt(d.Readonly), srcID); err != nil {
			return VMDetail{}, err
		}
	}
	for _, n := range in.NICs {
		if err := insertNIC(ctx, tx, vmInternalID, n); err != nil {
			return VMDetail{}, err
		}
	}
	// VM dari image impor membutuhkan qemu-guest-agent terpasang agar
	// info IP/hostname/OS guest bisa dibaca panel; UI selalu mengirimnya
	// lewat cloud-init, tetapi pemanggil API bisa lupa (kasus VM 103:
	// tanpa cloud-init sama sekali, agent tidak pernah terpasang dan
	// detail VM selalu kosong). Samakan perilakunya di lapisan DB:
	// image impor tanpa cloud-init mendapat default DHCP+agent, dan
	// cloud-init eksplisit tanpa paket itu ditambahi paketnya.
	if importedImage {
		if in.CloudInit == nil {
			in.CloudInit = &VMCloudInit{IPConfig: "dhcp", Packages: "qemu-guest-agent"}
		} else if !packagesContain(in.CloudInit.Packages, "qemu-guest-agent") {
			in.CloudInit.Packages = appendPackage(in.CloudInit.Packages, "qemu-guest-agent")
		}
	}
	if in.CloudInit != nil {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO vm_cloudinit(vm_id, user, password, sshkeys, ipconfig, nameserver, dns_domain, packages, autoinstall) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			vmInternalID, in.CloudInit.User, in.CloudInit.Password, in.CloudInit.SSHKeys, in.CloudInit.IPConfig, in.CloudInit.Nameserver, in.CloudInit.DNSDomain, in.CloudInit.Packages, boolToInt(in.CloudInit.Autoinstall)); err != nil {
			return VMDetail{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return VMDetail{}, err
	}

	vm, err := scanVM(s.DB.QueryRowContext(ctx, `SELECT `+vmColumns+` FROM vms WHERE id = ?`, vmInternalID))
	if err != nil {
		return VMDetail{}, err
	}
	return s.vmDetail(ctx, vm)
}

func packagesContain(packages, pkg string) bool {
	for _, f := range strings.FieldsFunc(packages, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == ' ' || r == '\t'
	}) {
		if f == pkg {
			return true
		}
	}
	return false
}

func appendPackage(packages, pkg string) string {
	if strings.TrimSpace(packages) == "" {
		return pkg
	}
	return strings.TrimRight(packages, " \t\r\n") + "\n" + pkg
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func insertNIC(ctx context.Context, ex execer, vmInternalID int64, n NewNIC) error {
	model := n.Model
	if model == "" {
		model = "virtio-net-pci"
	}
	bridge := n.Bridge
	if bridge == "" {
		bridge = "vmbr0"
	}
	_, err := ex.ExecContext(ctx,
		`INSERT INTO vm_nics(vm_id, model, bridge, vlan_tag, mac, hostfwd) VALUES (?, ?, ?, ?, ?, ?)`,
		vmInternalID, model, bridge, n.VLANTag, n.MAC, n.HostFwd)
	return err
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// GetVM mengambil detail VM berdasarkan nomor VMID publik.
func (s *Store) GetVM(ctx context.Context, vmid int) (VMDetail, error) {
	vm, err := scanVM(s.DB.QueryRowContext(ctx, `SELECT `+vmColumns+` FROM vms WHERE vmid = ?`, vmid))
	if err != nil {
		return VMDetail{}, err
	}
	return s.vmDetail(ctx, vm)
}

// VMNICUsage satu baris pemakaian VM↔bridge (join untuk halaman Networks read-only).
type VMNICUsage struct {
	VMID   int64  `json:"vmid"`
	Name   string `json:"name"`
	Bridge string `json:"bridge"`
}

// ListVMNICUsage semua NIC VM → bridge (urut bridge, vmid). VM tanpa NIC tidak ikut.
func (s *Store) ListVMNICUsage(ctx context.Context) ([]VMNICUsage, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT v.vmid, v.name, n.bridge FROM vms v JOIN vm_nics n ON n.vm_id = v.id ORDER BY n.bridge, v.vmid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VMNICUsage
	for rows.Next() {
		var u VMNICUsage
		if err := rows.Scan(&u.VMID, &u.Name, &u.Bridge); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) vmDetail(ctx context.Context, vm VM) (VMDetail, error) {
	detail := VMDetail{VM: vm, Disks: []VMDisk{}, NICs: []VMNIC{}}

	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, vm_id, storage_id, bus, position, size_gb, format, filename, cache, readonly, source_file_id
		 FROM vm_disks WHERE vm_id = ? ORDER BY bus, position`, vm.ID)
	if err != nil {
		return VMDetail{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var d VMDisk
		var ro int
		if err := rows.Scan(&d.ID, &d.VMID, &d.StorageID, &d.Bus, &d.Position, &d.SizeGB, &d.Format, &d.Filename, &d.Cache, &ro, &d.SourceFileID); err != nil {
			return VMDetail{}, err
		}
		d.Readonly = ro != 0
		detail.Disks = append(detail.Disks, d)
	}
	if err := rows.Err(); err != nil {
		return VMDetail{}, err
	}
	rows.Close()

	nrows, err := s.DB.QueryContext(ctx,
		`SELECT id, vm_id, model, bridge, vlan_tag, mac, hostfwd FROM vm_nics WHERE vm_id = ? ORDER BY id`, vm.ID)
	if err != nil {
		return VMDetail{}, err
	}
	defer nrows.Close()
	for nrows.Next() {
		var n VMNIC
		if err := nrows.Scan(&n.ID, &n.VMID, &n.Model, &n.Bridge, &n.VLANTag, &n.MAC, &n.HostFwd); err != nil {
			return VMDetail{}, err
		}
		detail.NICs = append(detail.NICs, n)
	}
	if err := nrows.Err(); err != nil {
		return VMDetail{}, err
	}
	nrows.Close()

	var ci VMCloudInit
	var autoInt int
	err = s.DB.QueryRowContext(ctx,
		`SELECT vm_id, user, password, sshkeys, ipconfig, nameserver, dns_domain, packages, autoinstall FROM vm_cloudinit WHERE vm_id = ?`, vm.ID).
		Scan(&ci.VMID, &ci.User, &ci.Password, &ci.SSHKeys, &ci.IPConfig, &ci.Nameserver, &ci.DNSDomain, &ci.Packages, &autoInt)
	if err == nil {
		ci.Autoinstall = autoInt != 0
		detail.CloudInit = &ci
	} else if !errors.Is(err, sql.ErrNoRows) {
		return VMDetail{}, err
	}
	return detail, nil
}

// ListVMs memuat semua VM (ringkas, tanpa disk/nic) urut VMID.
func (s *Store) ListVMs(ctx context.Context) ([]VM, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+vmColumns+` FROM vms ORDER BY vmid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VM{}
	for rows.Next() {
		v, err := scanVM(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// UpdateVMConfig mengubah field konfigurasi dasar (+ cloud-init bila diberikan).
func (s *Store) UpdateVMConfig(ctx context.Context, vmid int, in NewVM) (VMDetail, error) {
	detail, err := s.GetVM(ctx, vmid)
	if err != nil {
		return VMDetail{}, err
	}
	res, err := s.DB.ExecContext(ctx, `
		UPDATE vms SET name = ?, cores = ?, memory_mb = ?, machine_type = ?, bios = ?, boot_order = ?,
			firewall_enabled = ?, updated_at = datetime('now') WHERE vmid = ?`,
		in.Name, in.Cores, in.MemoryMB, in.MachineType, in.BIOS, in.BootOrder, boolToInt(in.FirewallEnabled), vmid)
	if err != nil {
		return VMDetail{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return VMDetail{}, ErrNotFound
	}
	if in.CloudInit != nil {
		_, err := s.DB.ExecContext(ctx, `
			INSERT INTO vm_cloudinit(vm_id, user, password, sshkeys, ipconfig, nameserver, dns_domain, packages, autoinstall) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(vm_id) DO UPDATE SET user = excluded.user, password = excluded.password, sshkeys = excluded.sshkeys,
				ipconfig = excluded.ipconfig, nameserver = excluded.nameserver, dns_domain = excluded.dns_domain, packages = excluded.packages, autoinstall = excluded.autoinstall`,
			detail.VM.ID, in.CloudInit.User, in.CloudInit.Password, in.CloudInit.SSHKeys, in.CloudInit.IPConfig, in.CloudInit.Nameserver, in.CloudInit.DNSDomain, in.CloudInit.Packages, boolToInt(in.CloudInit.Autoinstall))
		if err != nil {
			return VMDetail{}, err
		}
	}
	return s.GetVM(ctx, vmid)
}

// DeleteVM menghapus VM (cascade disk/nic/cloudinit) dan mengembalikan detail terakhirnya
// agar pemanggil bisa membersihkan berkas disk.
func (s *Store) DeleteVM(ctx context.Context, vmid int) (VMDetail, error) {
	detail, err := s.GetVM(ctx, vmid)
	if err != nil {
		return VMDetail{}, err
	}
	// vm_guest_info dan vm_metrics berkunci vmid langsung (tanpa FK ke
	// vms), jadi cascade DELETE vms tidak menyentuhnya. Tanpa ini VMID
	// hasil pakai ulang mewarisi IP/metrik basi milik VM lama.
	for _, stmt := range []string{
		`DELETE FROM vm_guest_info WHERE vmid = ?`,
		`DELETE FROM vm_metrics WHERE vmid = ?`,
	} {
		if _, err := s.DB.ExecContext(ctx, stmt, vmid); err != nil {
			return VMDetail{}, err
		}
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM vms WHERE vmid = ?`, vmid); err != nil {
		return VMDetail{}, err
	}
	return detail, nil
}

// AddDisk menambah disk ke VM yang ada (posisi berikutnya per bus).
func (s *Store) AddDisk(ctx context.Context, vmid int, d NewDisk) (VMDisk, error) {
	detail, err := s.GetVM(ctx, vmid)
	if err != nil {
		return VMDisk{}, err
	}
	bus := d.Bus
	if bus == "" {
		bus = "virtio"
	}
	format := d.Format
	if format == "" {
		format = "qcow2"
	}
	cache := d.Cache
	if cache == "" {
		cache = "none"
	}
	pos := 0
	for _, existing := range detail.Disks {
		if existing.Bus == bus {
			pos++
		}
	}
	var srcID any
	if d.SourceFileID > 0 {
		srcID = d.SourceFileID
	}
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO vm_disks(vm_id, storage_id, bus, position, size_gb, format, filename, cache, readonly, source_file_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		detail.VM.ID, d.StorageID, bus, pos, d.SizeGB, format, diskFilename(bus, pos, format), cache, boolToInt(d.Readonly), srcID)
	if err != nil {
		return VMDisk{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return VMDisk{}, err
	}
	updated, err := s.GetVM(ctx, vmid)
	if err != nil {
		return VMDisk{}, err
	}
	for _, disk := range updated.Disks {
		if disk.ID == id {
			return disk, nil
		}
	}
	return VMDisk{}, ErrNotFound
}

// DeleteDisk menghapus satu disk dan mengembalikan barisnya (untuk bersih-bersih berkas).
func (s *Store) DeleteDisk(ctx context.Context, vmid int, diskID int64) (VMDisk, error) {
	detail, err := s.GetVM(ctx, vmid)
	if err != nil {
		return VMDisk{}, err
	}
	var target *VMDisk
	for i := range detail.Disks {
		if detail.Disks[i].ID == diskID {
			target = &detail.Disks[i]
		}
	}
	if target == nil {
		return VMDisk{}, ErrNotFound
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM vm_disks WHERE id = ?`, diskID); err != nil {
		return VMDisk{}, err
	}
	return *target, nil
}

// ErrDiskSizeConflict menandai size_gb berubah sejak dibaca pemanggil
// (update CAS gagal) pada UpdateDiskSize.
var ErrDiskSizeConflict = errors.New("ukuran disk berubah sejak dibaca")

// UpdateDiskSize memperbarui size_gb satu disk dengan CAS terhadap ukuran
// lama yang diharapkan pemanggil; mengembalikan baris terbarui.
func (s *Store) UpdateDiskSize(ctx context.Context, vmid int, diskID int64, expectedOldGB, newGB int) (VMDisk, error) {
	detail, err := s.GetVM(ctx, vmid)
	if err != nil {
		return VMDisk{}, err
	}
	found := false
	for _, d := range detail.Disks {
		if d.ID == diskID {
			found = true
		}
	}
	if !found {
		return VMDisk{}, ErrNotFound
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE vm_disks SET size_gb = ? WHERE id = ? AND size_gb = ?`, newGB, diskID, expectedOldGB)
	if err != nil {
		return VMDisk{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return VMDisk{}, ErrDiskSizeConflict
	}
	updated, err := s.GetVM(ctx, vmid)
	if err != nil {
		return VMDisk{}, err
	}
	for _, d := range updated.Disks {
		if d.ID == diskID {
			return d, nil
		}
	}
	return VMDisk{}, ErrNotFound
}

// SetVMNodeID mencatat node pemilik VM (mis. agent mencap VM legacy saat start).
func (s *Store) SetVMNodeID(ctx context.Context, vmid int, nodeID string) error {
	_, err := s.DB.ExecContext(ctx,
		`UPDATE vms SET node_id = ?, updated_at = datetime('now') WHERE vmid = ?`, nodeID, vmid)
	return err
}

// SetVMStatus memperbarui status VM (disinkron driver runtime dari QMP/proses).
func (s *Store) SetVMStatus(ctx context.Context, vmid int, status string) error {
	res, err := s.DB.ExecContext(ctx,
		`UPDATE vms SET status = ?, updated_at = datetime('now') WHERE vmid = ?`, status, vmid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// AddNIC menambah NIC ke VM.
func (s *Store) AddNIC(ctx context.Context, vmid int, n NewNIC) (VMNIC, error) {
	detail, err := s.GetVM(ctx, vmid)
	if err != nil {
		return VMNIC{}, err
	}
	if err := insertNIC(ctx, s.DB, detail.VM.ID, n); err != nil {
		return VMNIC{}, err
	}
	updated, err := s.GetVM(ctx, vmid)
	if err != nil {
		return VMNIC{}, err
	}
	if len(updated.NICs) == 0 {
		return VMNIC{}, ErrNotFound
	}
	return updated.NICs[len(updated.NICs)-1], nil
}

// DeleteNIC menghapus satu NIC.
func (s *Store) DeleteNIC(ctx context.Context, vmid int, nicID int64) error {
	detail, err := s.GetVM(ctx, vmid)
	if err != nil {
		return err
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM vm_nics WHERE id = ? AND vm_id = ?`, nicID, detail.VM.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
