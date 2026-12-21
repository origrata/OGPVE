package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"

	"ogpve/internal/db"
	"ogpve/internal/qemu"
	"ogpve/internal/vmimg"
	"ogpve/internal/vmplan"
)

func parseVMID(w http.ResponseWriter, r *http.Request) (int, bool) {
	v, err := strconv.Atoi(r.PathValue("vmid"))
	if err != nil || v <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "vmid harus bilangan positif")
		return 0, false
	}
	return v, true
}

func (s *Server) vmOr404(w http.ResponseWriter, r *http.Request, vmid int) (db.VMDetail, bool) {
	detail, err := s.db.GetVM(r.Context(), vmid)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "VM tidak ada")
		return db.VMDetail{}, false
	}
	if err != nil {
		s.logger.Error("ambil VM gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca VM")
		return db.VMDetail{}, false
	}
	return detail, true
}

// validateVMConfig memvalidasi field konfigurasi (dipakai create & update).
func validateVMConfig(in db.NewVM) string {
	if !vmNameRe.MatchString(in.Name) {
		return "nama VM harus diawali alfanumerik dan hanya berisi [A-Za-z0-9._-]"
	}
	if in.Cores < 1 || in.Cores > 128 {
		return "cores harus 1..128"
	}
	if in.MemoryMB < 128 || in.MemoryMB > 2097152 {
		return "memory_mb harus 128..2097152"
	}
	switch in.BIOS {
	case "", "seabios", "ovmf":
	default:
		return "bios harus seabios|ovmf"
	}
	switch in.MachineType {
	case "", "q35", "pc", "virt":
	default:
		return "machine_type harus q35|pc|virt"
	}
	if len(in.BootOrder) > 64 {
		return "boot_order kepanjangan"
	}
	if strings.TrimSpace(in.BootOrder) != "" {
		allowed := map[string]bool{
			"disk": true, "cdrom": true, "network": true,
			"scsi0": true, "ide0": true, "ide2": true, "sata0": true, "virtio0": true, "net0": true,
			"c": true, "d": true, "n": true,
		}
		for _, tok := range strings.Split(strings.ReplaceAll(in.BootOrder, ",", ";"), ";") {
			t := strings.ToLower(strings.TrimSpace(tok))
			if !allowed[t] {
				return "boot_order tidak valid: " + t
			}
		}
	}
	if in.CloudInit != nil && strings.TrimSpace(in.CloudInit.Password) != "" && strings.TrimSpace(in.CloudInit.User) == "" {
		return "user cloud-init wajib diisi bila kata sandi diisi"
	}
	if in.CloudInit != nil && in.CloudInit.Autoinstall && strings.TrimSpace(in.CloudInit.User) == "" {
		return "autoinstall membutuhkan user cloud-init"
	}
	for _, d := range in.Disks {
		if d.StorageID <= 0 {
			return "storage_id disk harus > 0"
		}
		if d.SizeGB < 1 || d.SizeGB > 4096 {
			return "ukuran disk harus 1..4096 GB"
		}
		switch d.Bus {
		case "", "virtio", "scsi", "ide":
		default:
			return "bus disk harus virtio|scsi|ide"
		}
		switch d.Format {
		case "", "qcow2", "raw":
		default:
			return "format disk harus qcow2|raw"
		}
	}
	for _, n := range in.NICs {
		if n.Bridge != "" && !bridgeNameRe.MatchString(n.Bridge) {
			return "nama bridge tidak valid"
		}
		if n.MAC != "" && !macRe.MatchString(n.MAC) {
			return "format MAC tidak valid"
		}
		if n.VLANTag != nil && (*n.VLANTag < 0 || *n.VLANTag > 4094) {
			return "vlan_tag harus 0..4094"
		}
		if n.HostFwd != "" {
			if err := qemu.ValidateHostFwd(n.HostFwd); err != nil {
				return "hostfwd tidak valid: " + err.Error()
			}
		}
	}
	return ""
}

// lookupStorages memastikan semua storage_id pada disk ada; mengembalikan map id->Storage.
func (s *Server) lookupStorages(w http.ResponseWriter, r *http.Request, disks []db.NewDisk) (map[int64]db.Storage, bool) {
	out := map[int64]db.Storage{}
	for _, d := range disks {
		if _, seen := out[d.StorageID]; seen {
			continue
		}
		st, err := s.db.GetStorage(r.Context(), d.StorageID)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "storage_id tidak ditemukan: "+strconv.FormatInt(d.StorageID, 10))
			return nil, false
		}
		if st.Type != "dir" {
			writeError(w, http.StatusBadRequest, "unsupported_type", "hanya storage tipe dir yang didukung di M4")
			return nil, false
		}
		out[d.StorageID] = st
	}
	return out, true
}

// createDiskFiles membuat berkas fisik semua disk detail; gagal -> rollback pemanggil.
func (s *Server) createDiskFiles(r *http.Request, detail db.VMDetail, storages map[int64]db.Storage) ([]string, error) {
	made := []string{}
	for _, d := range detail.Disks {
		st := storages[d.StorageID]
		if err := s.createOneDiskFile(r, detail.VM.VMID, d, st.Path); err != nil {
			return made, err
		}
		made = append(made, diskPathFor(st.Path, detail.VM.VMID, d.Filename))
	}
	return made, nil
}

func removeFiles(paths []string) {
	for _, p := range paths {
		_ = vmimg.Delete(p)
	}
}

// handleCreateVM: POST /api/v1/vms
func (s *Server) handleCreateVM(w http.ResponseWriter, r *http.Request) {
	var in db.NewVM
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	if !s.resolveSourceDisks(w, r, in.Disks) {
		return
	}
	if msg := validateVMConfig(in); msg != "" {
		writeError(w, http.StatusBadRequest, "bad_request", msg)
		return
	}
	storages, ok := s.lookupStorages(w, r, in.Disks)
	if !ok {
		return
	}
	if !s.validateNodeRef(w, r, in.NodeID) {
		return
	}
	for _, st := range storages {
		if storageNodeMismatch(st, in.NodeID) {
			writeError(w, http.StatusBadRequest, "storage_node_mismatch",
				"storage '"+st.Name+"' terikat node '"+st.NodeID+"' tetapi VM memilih node '"+in.NodeID+"'")
			return
		}
	}
	if user := currentUser(r); user != nil {
		uid := user.ID
		in.UserID = &uid
	}
	detail, err := s.db.CreateVM(r.Context(), in)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			writeError(w, http.StatusConflict, "already_exists", "nama VM sudah dipakai")
			return
		}
		s.logger.Error("buat VM gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membuat VM")
		return
	}
	made, err := s.createDiskFiles(r, detail, storages)
	if err != nil {
		removeFiles(made)
		_, _ = s.db.DeleteVM(r.Context(), detail.VM.VMID)
		s.logger.Error("buat berkas disk gagal, VM di-rollback", "vmid", detail.VM.VMID, "error", err)
		writeError(w, http.StatusInternalServerError, "disk_create_failed", "gagal membuat berkas disk: "+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, detail)
}

// handleListVMs: GET /api/v1/vms
func (s *Server) handleListVMs(w http.ResponseWriter, r *http.Request) {
	list, err := s.db.ListVMs(r.Context())
	if err != nil {
		s.logger.Error("list VM gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca daftar VM")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"vms": list})
}

// handleGetVM: GET /api/v1/vms/{vmid}
func (s *Server) handleGetVM(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if detail, ok := s.vmOr404(w, r, vmid); ok {
		writeJSON(w, http.StatusOK, detail)
	}
}

// handleUpdateVM: PUT /api/v1/vms/{vmid} — konfigurasi dasar + cloud-init (disk/nic lewat endpoint sendiri)
func (s *Server) handleUpdateVM(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	// vmOr404 dipakai dua kali: nilai lamanya dibutuhkan di bawah untuk boot_order.
	existing, ok := s.vmOr404(w, r, vmid)
	if !ok {
		return
	}
	var in db.NewVM
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	// boot_order kosong pada update berarti "tidak mengubah", bukan menghapus:
	// tanpa ini nilai '' akan membuat generator menghapus -boot order= sama sekali.
	if in.BootOrder == "" {
		in.BootOrder = existing.VM.BootOrder
	}
	if msg := validateVMConfig(in); msg != "" {
		writeError(w, http.StatusBadRequest, "bad_request", msg)
		return
	}
	detail, err := s.db.UpdateVMConfig(r.Context(), vmid, in)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			writeError(w, http.StatusConflict, "already_exists", "nama VM sudah dipakai")
			return
		}
		s.logger.Error("update VM gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal mengubah VM")
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// handleDeleteVM: DELETE /api/v1/vms/{vmid} — hapus baris lalu berkas disknya.
func (s *Server) handleDeleteVM(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	// Guard: menghapus VM yang masih running/paused akan yatim-kan proses QEMU
	// (masih memegang port & berkas disk setelah baris DB dihapus). Hentikan
	// dulu VM-nya; ini juga selaras dengan Proxmox yang menolak destroy saat run.
	existing, ok := s.vmOr404(w, r, vmid)
	if !ok {
		return
	}
	if existing.VM.Status == "running" || existing.VM.Status == "paused" {
		writeError(w, http.StatusConflict, "vm_still_running",
			"VM masih "+existing.VM.Status+"; hentikan dulu sebelum menghapus")
		return
	}
	detail, err := s.db.DeleteVM(r.Context(), vmid)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "VM tidak ada")
		return
	}
	if err != nil {
		s.logger.Error("hapus VM gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal menghapus VM")
		return
	}
	for _, d := range detail.Disks {
		st, err := s.db.GetStorage(r.Context(), d.StorageID)
		if err != nil {
			continue // storage ikut terhapus? berkas yatim dibiarkan dan dicatat di log
		}
		if err := vmimg.Delete(diskPathFor(st.Path, vmid, d.Filename)); err != nil {
			s.logger.Warn("hapus berkas disk gagal", "vmid", vmid, "error", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted", "vmid": vmid})
}

// handleAddDisk: POST /api/v1/vms/{vmid}/disks
func (s *Server) handleAddDisk(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	var in db.NewDisk
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	{
		disks := []db.NewDisk{in}
		if !s.resolveSourceDisks(w, r, disks) {
			return
		}
		in = disks[0]
	}
	if msg := validateVMConfig(db.NewVM{Name: "uji", Cores: 1, MemoryMB: 512, Disks: []db.NewDisk{in}}); msg != "" {
		writeError(w, http.StatusBadRequest, "bad_request", msg)
		return
	}
	storages, ok := s.lookupStorages(w, r, []db.NewDisk{in})
	if !ok {
		return
	}
	disk, err := s.db.AddDisk(r.Context(), vmid, in)
	if err != nil {
		s.logger.Error("tambah disk gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal menambah disk")
		return
	}
	if err := s.createOneDiskFile(r, vmid, disk, storages[in.StorageID].Path); err != nil {
		_, _ = s.db.DeleteDisk(r.Context(), vmid, disk.ID)
		writeError(w, http.StatusInternalServerError, "disk_create_failed", "gagal membuat berkas disk: "+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, disk)
}

// resizeLockFor mengembalikan mutex per-VM untuk serialisasi resize disk.
func (s *Server) resizeLockFor(vmid int) *sync.Mutex {
	mu, _ := s.resizeMus.LoadOrStore(vmid, &sync.Mutex{})
	return mu.(*sync.Mutex)
}

// hasActiveVMLockTask melaporkan adanya task aktif (queued/running) pada
// resource vm:<vmid> — penanda start/stop/clone yang sedang antre/berjalan.
func (s *Server) hasActiveVMLockTask(ctx context.Context, vmid int) bool {
	key := fmt.Sprintf("vm:%d", vmid)
	for _, status := range []string{"queued", "running"} {
		tasks, err := s.db.ListTasks(ctx, status, 200, 0)
		if err != nil {
			return false
		}
		for _, t := range tasks {
			if t.ResourceKey != nil && *t.ResourceKey == key {
				return true
			}
		}
	}
	return false
}

// actualDiskGiB membaca ukuran virtual aktual berkas disk dalam GiB
// (dibulatkan ke atas); 0 bila tidak terbaca.
func actualDiskGiB(path, format string) int {
	if format == "raw" {
		info, err := os.Stat(path)
		if err != nil {
			return 0
		}
		return int((info.Size() + (1<<30 - 1)) >> 30)
	}
	return vmimg.VirtualSizeGib(path)
}

// handleResizeDisk: PUT /api/v1/vms/{vmid}/disks/{diskId} {size_gb}
// Memperbesar ukuran virtual disk (grow-only); VM harus berhenti (termasuk
// tidak ada task start yang antre) dan disk bukan CD-ROM. Berkas fisik
// di-resize lebih dulu, DB menyusul dengan CAS; drift ukuran aktual vs DB
// (mis. pasca snapshot-apply) diselaraskan dulu ke ukuran aktual.
func (s *Server) handleResizeDisk(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	diskID, ok := parsePathInt64(w, r, "diskId")
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	mu := s.resizeLockFor(vmid)
	mu.Lock()
	defer mu.Unlock()

	detail, ok := s.vmOr404(w, r, vmid)
	if !ok {
		return
	}
	var disk *db.VMDisk
	for i := range detail.Disks {
		if detail.Disks[i].ID == diskID {
			disk = &detail.Disks[i]
		}
	}
	if disk == nil {
		writeError(w, http.StatusNotFound, "disk_not_found", "disk tidak ada")
		return
	}
	var in struct {
		SizeGB int `json:"size_gb"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	if in.SizeGB < 1 || in.SizeGB > 4096 {
		writeError(w, http.StatusBadRequest, "bad_request", "ukuran disk harus 1..4096 GB")
		return
	}
	if disk.Readonly {
		writeError(w, http.StatusBadRequest, "bad_request", "disk readonly tidak bisa diubah ukurannya")
		return
	}
	if detail.VM.Status == "running" || detail.VM.Status == "paused" {
		// Jalur online: antrekan task agent (QMP block_resize); validasi
		// shrink di sini terhadap DB, handler memvalidasi ulang vs aktual.
		if in.SizeGB < disk.SizeGB {
			writeError(w, http.StatusBadRequest, "bad_request",
				fmt.Sprintf("ukuran baru harus lebih besar dari ukuran saat ini (%d GB)", disk.SizeGB))
			return
		}
		if in.SizeGB == disk.SizeGB {
			writeJSON(w, http.StatusOK, *disk)
			return
		}
		params, err := json.Marshal(map[string]any{"vmid": vmid, "disk_id": diskID, "size_gb": in.SizeGB})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal", "gagal menyiapkan task")
			return
		}
		tk, aerr := s.enqueueTask(r.Context(), userIDFrom(r), "vm.disk.resize", params, fmt.Sprintf("vm:%d", vmid))
		if aerr != nil {
			writeError(w, aerr.status, aerr.code, aerr.message)
			return
		}
		writeJSON(w, http.StatusAccepted, tk)
		return
	}
	if detail.VM.Status != "stopped" {
		writeError(w, http.StatusConflict, "vm_not_stopped", "VM harus berhenti untuk mengubah ukuran disk")
		return
	}
	st, err := s.db.GetStorage(r.Context(), disk.StorageID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "storage disk tidak ditemukan")
		return
	}
	path := diskPathFor(st.Path, vmid, disk.Filename)

	// Selaraskan drift DB vs ukuran aktual berkas (mis. snapshot-apply
	// mengembalikan ukuran virtual tanpa menyentuh DB).
	currentGB := disk.SizeGB
	if actualGB := actualDiskGiB(path, disk.Format); actualGB > 0 && actualGB != currentGB {
		if _, err := s.updateDiskSizeFn(r.Context(), vmid, diskID, currentGB, actualGB); err != nil {
			s.logger.Warn("penyelarasan ukuran disk gagal", "error", err, "vmid", vmid, "disk_id", diskID)
		} else {
			s.logger.Info("ukuran disk diselaraskan ke berkas aktual", "vmid", vmid, "disk_id", diskID, "from_gb", currentGB, "to_gb", actualGB)
			currentGB = actualGB
		}
	}

	if in.SizeGB < currentGB {
		writeError(w, http.StatusBadRequest, "bad_request",
			fmt.Sprintf("ukuran baru harus lebih besar dari ukuran saat ini (%d GB)", currentGB))
		return
	}
	if in.SizeGB == currentGB {
		disk.SizeGB = currentGB
		writeJSON(w, http.StatusOK, *disk)
		return
	}
	// TOCTOU: start yang baru diantrekan di antara cek status dan resize
	// berkas akan menahan lock berkas; periksa antrean + status sekali lagi
	// tepat sebelum menyentuh berkas.
	if s.hasActiveVMLockTask(r.Context(), vmid) {
		writeError(w, http.StatusConflict, "vm_not_stopped", "VM sedang memiliki task aktif; coba lagi nanti")
		return
	}
	if fresh, ok := s.vmOr404(w, r, vmid); !ok || fresh.VM.Status != "stopped" {
		if ok {
			writeError(w, http.StatusConflict, "vm_not_stopped", "VM harus berhenti untuk mengubah ukuran disk")
		}
		return
	}

	if err := vmimg.Resize(path, disk.Format, in.SizeGB); err != nil {
		writeError(w, http.StatusInternalServerError, "disk_resize_failed", "gagal mengubah ukuran berkas disk: "+err.Error())
		return
	}
	updated, err := s.updateDiskSizeFn(r.Context(), vmid, diskID, currentGB, in.SizeGB)
	if err != nil {
		s.logger.Error("update ukuran disk di DB gagal setelah berkas ter-resize", "error", err, "vmid", vmid, "disk_id", diskID)
		if rbErr := vmimg.Resize(path, disk.Format, currentGB); rbErr != nil {
			// Rollback gagal: selaraskan DB ke ukuran berkas aktual (baru)
			// daripada meninggalkan drift yang diketahui.
			if aligned, aErr := s.updateDiskSizeFn(r.Context(), vmid, diskID, currentGB, in.SizeGB); aErr == nil {
				s.logger.Error("rollback resize gagal; DB diselaraskan ke ukuran berkas aktual", "error", rbErr, "vmid", vmid, "disk_id", diskID)
				writeJSON(w, http.StatusOK, aligned)
				return
			} else {
				s.logger.Error("penyelarasan DB ke ukuran aktual juga gagal", "error", aErr, "vmid", vmid, "disk_id", diskID)
			}
		}
		if errors.Is(err, db.ErrDiskSizeConflict) {
			writeError(w, http.StatusConflict, "size_conflict", "ukuran disk sedang diubah; coba lagi")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal", "gagal memperbarui ukuran disk")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// handleDeleteDisk: DELETE /api/v1/vms/{vmid}/disks/{diskId}
func (s *Server) handleDeleteDisk(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	diskID, ok := parsePathInt64(w, r, "diskId")
	if !ok {
		return
	}
	disk, err := s.db.DeleteDisk(r.Context(), vmid, diskID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "disk tidak ada")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "gagal menghapus disk")
		return
	}
	if st, err := s.db.GetStorage(r.Context(), disk.StorageID); err == nil {
		if err := vmimg.Delete(diskPathFor(st.Path, vmid, disk.Filename)); err != nil {
			s.logger.Warn("hapus berkas disk gagal", "error", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}

// handleAddNIC: POST /api/v1/vms/{vmid}/nics
func (s *Server) handleAddNIC(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	if _, ok := s.vmOr404(w, r, vmid); !ok {
		return
	}
	var in db.NewNIC
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	if msg := validateVMConfig(db.NewVM{Name: "uji", Cores: 1, MemoryMB: 512, NICs: []db.NewNIC{in}}); msg != "" {
		writeError(w, http.StatusBadRequest, "bad_request", msg)
		return
	}
	nic, err := s.db.AddNIC(r.Context(), vmid, in)
	if err != nil {
		s.logger.Error("tambah NIC gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal menambah NIC")
		return
	}
	writeJSON(w, http.StatusCreated, nic)
}

// handleDeleteNIC: DELETE /api/v1/vms/{vmid}/nics/{nicId}
func (s *Server) handleDeleteNIC(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	nicID, ok := parsePathInt64(w, r, "nicId")
	if !ok {
		return
	}
	if err := s.db.DeleteNIC(r.Context(), vmid, nicID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "NIC tidak ada")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal", "gagal menghapus NIC")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}

// handleQemuArgs: GET /api/v1/vms/{vmid}/qemu-args — preview argv yang akan dijalankan M5.
func (s *Server) handleQemuArgs(w http.ResponseWriter, r *http.Request) {
	vmid, ok := parseVMID(w, r)
	if !ok {
		return
	}
	detail, ok := s.vmOr404(w, r, vmid)
	if !ok {
		return
	}
	storages := map[int64]db.Storage{}
	for _, d := range detail.Disks {
		st, err := s.db.GetStorage(r.Context(), d.StorageID)
		if err != nil {
			s.logger.Error("storage disk tidak ditemukan saat generate args", "error", err)
			writeError(w, http.StatusInternalServerError, "internal", "storage salah satu disk hilang")
			return
		}
		storages[d.StorageID] = st
	}
	opts := vmplan.Options{}
	if detail.VM.BIOS == "ovmf" {
		// Preview: path firmware konvensional Ubuntu; salinan VARS per-VM dibuat driver saat start.
		opts.OVMFCode = "/usr/share/OVMF/OVMF_CODE_4M.fd"
		opts.UEFIVarsPath = "/var/lib/ogpve/efi/" + strconv.Itoa(vmid) + "_VARS.fd"
	}
	cfg, err := vmplan.Build(detail, storages, opts)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_config", err.Error())
		return
	}
	args, err := qemu.Generate(cfg)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_config", err.Error())
		return
	}
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = shellQuote(a)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"vmid":    vmid,
		"binary":  args[0],
		"args":    args[1:],
		"command": strings.Join(parts, " "),
		"note":    "pratinjau M4 — proses belum dijalankan (driver runtime di M5)",
	})
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if strings.ContainsAny(s, " \t\n\"'\\$`!#&|;()<>*?") {
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return s
}
