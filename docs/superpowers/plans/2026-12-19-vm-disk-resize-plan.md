# VM Disk Resize Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Pengguna dapat memperbesar disk VM ke ukuran absolut baru (mis. 10 GB → 20 GB) lewat endpoint API dan panel detail, dengan VM berhenti dan hanya membesar.

**Architecture:** `vmimg.Resize` memperbesar berkas fisik (qemu-img resize / truncate), `db.UpdateDiskSize` memperbarui baris setelah berkas berhasil; endpoint `PUT /vms/{vmid}/disks/{diskId}` menjaga guard (stopped, non-readonly, grow-only). UI menambah aksi per-disk di panel detail.

**Tech Stack:** Go (`internal/vmimg`, `internal/db`, `internal/api`), Vue 3 + Naive UI (web/), Playwright/QGA untuk live E2E.

**Spec:** docs/superpowers/specs/2026-12-19-vm-disk-resize-design.md

## Global Constraints

- Hanya membesar: ukuran baru `<` sekarang → 400; sama → 200 no-op; CD-ROM (readonly) → 400.
- VM wajib `stopped` → selain itu 409 `vm_not_stopped`.
- Urutan: berkas fisik dulu, DB sesudah; gagal berkas → DB tidak berubah; gagal DB setelah berkas ter-resize → coba rollback berkas ke ukuran lama (best-effort) dan log.
- Batas ukuran 1..4096 GB dengan pesan validasi existing.
- Privilege endpoint: `PrivVMConfigDisk` (sama dengan tambah/hapus disk).
- Filesystem di dalam guest tidak diubah otomatis — UI mencatatnya.

## Review Focus

1. **Resize saat VM running** harus 409 (lock QEMU). Pin HTTP Task 2 + live Task 4.
2. **Shrink ditolak** 400 agar tidak mengkorupsi filesystem guest. Pin HTTP Task 2.
3. **Drift DB vs berkas** bila gagal di tengah: DB tidak berubah saat resize berkas gagal. Pin HTTP Task 2 (berkas fisik dihapus sebelum resize → 500, DB tetap).
4. **Disk CD-ROM readonly** ditolak 400. Pin HTTP Task 2.
5. **Ukuran sama = no-op** 200 tanpa mengubah berkas. Pin HTTP Task 2.

---
<!-- Task 1 — vmimg.Resize -->

### Task 1: `vmimg.Resize` (qcow2 + raw) dengan unit test

**Files:**
- Modify: `internal/vmimg/img.go`
- Test: `internal/vmimg/img_test.go` (baru; pola skip bila qemu-img absen mengikuti `TestGenerateISORealTool` di cloudinit)

**Interfaces:**
- Consumes: `runQemuImg` existing.
- Produces: `vmimg.Resize(path, format string, sizeGB int) error` — qcow2 via `qemu-img resize <path> <size>G`, raw via truncate sparse; berkas tidak ada → error (tidak membuat baru); format selain qcow2/raw → error.

- [ ] **Step 1: Write the failing tests**

```go
func TestResizeRawAndQcow2(t *testing.T) {
	dir := t.TempDir()
	raw := filepath.Join(dir, "d.raw")
	if err := Create(raw, "raw", 1); err != nil { t.Fatal(err) }
	if err := Resize(raw, "raw", 2); err != nil { t.Fatal(err) }
	if info, _ := os.Stat(raw); info.Size() != 2<<30 {
		t.Fatalf("raw size = %d, harap %d", info.Size(), int64(2)<<30)
	}
	if _, err := exec.LookPath("qemu-img"); err != nil {
		t.Skip("qemu-img tidak ada")
	}
	q := filepath.Join(dir, "d.qcow2")
	if err := Create(q, "qcow2", 1); err != nil { t.Fatal(err) }
	if err := Resize(q, "qcow2", 2); err != nil { t.Fatal(err) }
	if got := VirtualSizeGib(q); got != 2 {
		t.Fatalf("qcow2 virtual = %d, harap 2", got)
	}
	if err := Resize(filepath.Join(dir, "tidak-ada.raw"), "raw", 2); err == nil {
		t.Fatal("resize berkas tidak ada harus error")
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/vmimg/ -run TestResizeRawAndQcow2 -v`
Expected: FAIL (build error: Resize belum ada)

- [ ] **Step 3: Implement**

```go
// Resize mengubah ukuran virtual berkas disk yang sudah ada.
func Resize(path, format string, sizeGB int) error {
	switch format {
	case "qcow2":
		return runQemuImg("resize", path, fmt.Sprintf("%dG", sizeGB))
	case "raw":
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil { return err }
		defer f.Close()
		return f.Truncate(int64(sizeGB) << 30)
	default:
		return fmt.Errorf("format resize tidak didukung: %s", format)
	}
}
```
(`runQemuImg` tidak membuat direktori — berkas harus sudah ada, selaras test.)

- [ ] **Step 4: Run tests**

Run: `go test ./internal/vmimg/ -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/vmimg/img.go internal/vmimg/img_test.go
git commit -m "feat: vmimg.Resize untuk qcow2 dan raw"
```

---
<!-- Task 2 — DB + endpoint -->

### Task 2: `db.UpdateDiskSize` + endpoint PUT resize disk

**Files:**
- Modify: `internal/db/vm.go` (`UpdateDiskSize` di dekat `AddDisk`/`DeleteDisk`)
- Modify: `internal/api/vm.go` (`handleResizeDisk` di dekat `handleDeleteDisk`)
- Modify: `internal/api/api.go` (route PUT)
- Test: `internal/api/vm_test.go`

**Interfaces:**
- Consumes: `vmimg.Resize` (Task 1), `s.vmOr404`, validasi ukuran 1..4096 existing.
- Produces: `db.UpdateDiskSize(ctx, vmid int, diskID int64, sizeGB int) error` (`ErrNotFound` bila disk/VM tidak ada); endpoint `PUT /api/v1/vms/{vmid}/disks/{diskId}` `{size_gb}` → 200 `VMDisk` terbarui dengan guard spec (409 running, 400 shrink/readonly/di luar rentang, 404 disk, 200 no-op sama ukuran, rollback best-effort bila DB gagal setelah berkas ter-resize).

- [ ] **Step 1: Write the failing HTTP tests**

`TestResizeDisk` di `internal/api/vm_test.go` (harness existing: storage + VM raw 10G stopped):
- resize ke 20 → 200, `size_gb==20`, berkas fisik `Stat` = 20G.
- resize ke 5 → 400 (shrink), `size_gb` tetap 20.
- resize ke 20 lagi → 200 no-op.
- resize diskId 9999 → 404.
- VM kedua dengan disk CD-ROM ISO (pola `TestDeleteContentISOInUse`) → resize disk CD-ROM → 400.
- Berkas fisik disk pertama dihapus dari disk (`os.Remove`) → resize → 500 dan `GET detail` tetap `size_gb==20`.
- Running guard: bila harness memungkinkan menyetel status VM ke `running` lewat store server (`testServer` mengembalikan `http.Handler`; di paket yang sama assert ke `*Server` dan pakai field db-nya sesuai pola test lain — builder cek), resize → 409. Bila tidak memungkinkan, catat di ledger dan andalkan live E2E Task 4 untuk guard ini.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/api/ -run TestResizeDisk -v`
Expected: FAIL (route belum ada → 405)

- [ ] **Step 3: Implement**

- `db.UpdateDiskSize`: resolve internal id dari vmid (pola `AddDisk`), `UPDATE vm_disks SET size_gb=? WHERE id=? AND vm_id=?`; rows=0 → `ErrNotFound`.
- Route: `PUT /api/v1/vms/{vmid}/disks/{diskId}` privilege `PrivVMConfigDisk`.
- `handleResizeDisk`: parse vmid+diskId; `vmOr404`; muat detail, cari disk (tidak ada → 404 `disk_not_found`); decode `{size_gb}`; validasi urutan spec: rentang 1..4096 (pesan existing) → VM stopped (409) → readonly (400) → shrink (400, pesan memuat ukuran sekarang) → sama (200 disk apa adanya) → lookup storage disk → `vmimg.Resize` (gagal → 500 `disk_resize_failed`) → `UpdateDiskSize` (gagal → coba `vmimg.Resize` balik ke ukuran lama, log warn bila rollback gagal, balas 500) → muat ulang disk dari detail, balas 200.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/api/ ./internal/db/ -v`
Expected: PASS semua.

- [ ] **Step 5: Commit**

```bash
git add internal/db/vm.go internal/api/vm.go internal/api/api.go internal/api/vm_test.go
git commit -m "feat: endpoint resize disk VM (grow-only, VM berhenti)"
```

---
<!-- Task 3 — UI -->

### Task 3: Aksi ubah ukuran disk di panel detail VM

**Files:**
- Modify: `web/src/api/client.ts` (`resizeDisk`)
- Modify: `web/src/views/VMsView.vue` (baris disk per item + modal ukuran)

**Interfaces:**
- Consumes: endpoint Task 2; `api.getVM` untuk muat ulang detail.
- Produces: `api.resizeDisk(vmid: number, diskId: number, sizeGb: number): Promise<VMDisk>`; UI: daftar disk di panel detail menjadi per-baris dengan tombol "Ubah ukuran" untuk disk non-readonly (disabled bila VM tidak berhenti), modal input `size_gb` default ukuran sekarang + catatan filesystem guest.

- [ ] **Step 1: Implement client**

```ts
resizeDisk: (vmid: number, diskId: number, sizeGb: number) =>
  request<VMDisk>(`/api/v1/vms/${vmid}/disks/${diskId}`, {
    method: 'PUT',
    body: JSON.stringify({ size_gb: sizeGb }),
  }),
```
(`VMDisk` interface existing di client.ts — builder memastikan nama/jenisnya.)

- [ ] **Step 2: Implement UI**

- Panel detail: ganti item teks `Disk` gabungan menjadi daftar per disk (bus+posisi, ukuran/format, tombol kecil "Ubah ukuran" untuk non-readonly; CD-ROM tetap teks `CD-ROM <nama>` tanpa tombol). Tombol `disabled` bila `selected.vm.status !== 'stopped'`.
- Klik → modal kecil: `n-input-number` ukuran GB (min = ukuran sekarang), teks bantuan: ukuran sekarang, "VM harus berhenti. Setelah start, filesystem di dalam guest perlu diperbesar manual (mis. `growpart` + `resize2fs`)."
- Submit → `api.resizeDisk` → sukses: tutup modal, `selected = await api.getVM(vmid)`, toast sukses; gagal: toast error pesan API, modal tetap terbuka.

- [ ] **Step 3: Typecheck + build**

Run: `cd web && npm run build`
Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add web/src/api/client.ts web/src/views/VMsView.vue
git commit -m "feat: ubah ukuran disk dari panel detail VM"
```

---
<!-- Task 4 — live E2E -->

### Task 4: Verifikasi live — resize disk VM 100: 10 GB → 20 GB

**Files:**
- Test: `/tmp/opencode/ogpve-shots/disk_resize_test.py` (throwaway)

**Interfaces:**
- Consumes: seluruh Task 1–3; VM 100 terinstall (disk virtio0 10G); QGA.

- [ ] **Step 1: Tulis skrip uji**

Playwright/API: login → assert VM100 stopped (stop via API bila running, tunggu stopped) → catat ukuran disk dari API (10) → **negatif**: resize via API ke 5 → 400; assert tetap 10 → **positif UI**: buka `/vms`, klik VM 100, Ubah ukuran → isi 20 → submit → toast sukses → assert detail API `size_gb==20` → `qemu-img info` berkas disk VM100 menunjukkan virtual 20G → start VM → QGA `guest-ping` ≤ 180 dtk → `guest-exec` `lsblk -b -o SIZE,NAME /dev/vda` menunjukkan 20G-ish (20000000000±) → **negatif running**: resize via API saat running → 409 → stop VM (biarkan stopped di akhir; pengguna yang start lagi nanti).

- [ ] **Step 2: Jalankan**

Run: `/tmp/opencode/pw-venv/bin/python /tmp/opencode/ogpve-shots/disk_resize_test.py`
Expected: `ALL OK`. Partisi guest tetap 10G (filesystem manual) — dicatat di log, bukan kegagalan.

- [ ] **Step 3: Catat hasil di ledger; tidak ada commit kode dari task ini.**

---