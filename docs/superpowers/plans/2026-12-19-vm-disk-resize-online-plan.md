# VM Disk Resize Online Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Disk VM yang sedang berjalan dapat diperbesar secara online lewat task agent (QMP `block_resize`) dari endpoint yang sama dengan resize offline.

**Architecture:** Endpoint `PUT /vms/{vmid}/disks/{diskId}` bercabang pada status: `stopped` → jalur berkas sinkron existing; `running`/`paused` → antrekan task `vm.disk.resize` (202) yang dijalankan handler agent: query-block → cari device by filename → heal drift → `block_resize` → verifikasi → update DB CAS (rollback/align bila gagal sesudah QMP sukses).

**Tech Stack:** Go (`internal/api`, `internal/hypervisor`), Vue 3 + Naive UI (web/), Playwright/QGA untuk live E2E.

**Spec:** docs/superpowers/specs/2026-12-19-vm-disk-resize-online-design.md

## Global Constraints

- Grow-only di kedua jalur; shrink vs DB (endpoint) dan vs aktual (handler) sama-sama ditolak sebelum menyentuh apa pun.
- Tipe task `vm.disk.resize` **tidak** masuk `allowedTaskTypes` generik — hanya endpoint khusus yang mengantrekan; handler memvalidasi ulang params dari DB.
- Resource key task `vm:<vmid>` (serialisasi alami dengan start/stop/clone via indeks unik task aktif).
- DB hanya berubah setelah ukuran aktual terkonfirmasi (`query-block` sesudah `block_resize`); rollback gagal → DB diselaraskan ke aktual, tidak ada drift diam.
- Privilege sama dengan resize offline: `PrivVMConfigDisk`.
- Filesystem guest tidak disentuh (non-goal); UI mencatat perintah manualnya.

## Review Focus

1. **Device QMP salah/tak ditemukan** (filename tak cocok): task error, DB tidak berubah, tidak ada `block_resize` ke device lain. Pin fake-QMP test Task 1.
2. **Shrink online** harus ditolak handler bila aktual > target (drift membuat cek endpoint berbasis DB lolos): pin fake-QMP test Task 1.
3. **Task start antre bersamaan**: kunci resource membuat antrean kedua 409 di endpoint; handler juga menolak bila status akhir bukan running/paused. Pin HTTP Task 2 + live Task 4.
4. **DB gagal setelah QMP sukses**: rollback `block_resize` ke ukuran lama; bila rollback gagal → DB diselaraskan ke aktual. Pin test helper Task 1 (injeksi fungsi DB gagal).
5. **Drift DB vs aktual saat handler mulai** (mis. grow manual via QMP di luar OGPVE): heal ke aktual dulu sebelum membandingkan target. Pin fake-QMP test Task 1.

---
<!-- Task 1 — handler agent -->

### Task 1: Handler `vm.disk.resize` (QMP block_resize) + fake-QMP tests

**Files:**
- Create: `internal/hypervisor/diskresize.go`
- Modify: `internal/hypervisor/manager.go` (`Handlers()` tambah entri)
- Test: `internal/hypervisor/diskresize_test.go` (pola fake QMP dari `livesnapshot_test.go: startFakeQMP`)

**Interfaces:**
- Consumes: `QMPClient.Execute` (`internal/hypervisor/qmp.go`), `Manager.Store`, `db.UpdateDiskSize` CAS, `diskPathFor`-ekuivalen path (`filepath.Join(storage.Path, "images", itoa(vmid), disk.Filename)` — hypervisor menghitung path sendiri dari row disk).
- Produces: `handleDiskResize(tc *task.Context) error` terdaftar sebagai `"vm.disk.resize"`; helper teruji `applyOnlineResize(ctx, qmpExec func(cmd string, args map[string]any) (json.RawMessage, error), device string, targetBytes int64, dbUpdate func(expectedOldGB, newGB int) error, oldGB int) error` — urutan: block_resize → verifikasi query-block → dbUpdate; gagal dbUpdate → block_resize balik → gagal rollback → dbUpdate ke target (align) dan error berisi keadaan akhir.

- [ ] **Step 1: Write the failing tests (fake QMP)**

Server unix socket palsu meniru QMP: greeting `{"QMP":{...}}`, balas `qmp_capabilities`, `query-block` fixture (satu device `drive-virtio0` file `/…/disk-virtio0.qcow2` virtual-size X, dapat diatur Xs), `block_resize` merekam args dan memperbarui fixture. DB test: store temp dengan VM+disk (pola test hypervisor existing — builder mengikuti pola `livesnapshot_test.go` untuk Manager+Store).

Kasus:
- Sukses: DB 10G, aktual 10G, target 15 → block_resize dipanggil dengan size 15<<30; DB jadi 15; task nil error.
- Device tak ditemukan (filename fixture beda) → error, DB tetap, nol panggilan block_resize.
- Aktual 20G, DB 10G (drift), target 15 → heal DB ke 20 lalu tolak shrink (error), tanpa block_resize.
- Disk readonly di DB → error sebelum QMP.
- `applyOnlineResize` dengan dbUpdate selalu gagal → block_resize dipanggil dua kali (ke target, lalu balik) dan error dikembalikan; dbUpdate selaras-ke-target dipanggil dan berhasil → hasil akhir error tetap (task gagal) tetapi helper mengembalikan status selaras — builder merancang permukaan return helper agar kedua cabang pin ini bisa diassert tanpa DB sungguhan.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/hypervisor/ -run 'TestDiskResize|TestApplyOnlineResize' -v`
Expected: FAIL (build error: handler/helper belum ada)

- [ ] **Step 3: Implement**

`diskresize.go`:
- `type diskResizeParams struct { VMID int; DiskID int64; SizeGB int }`
- `handleDiskResize`: parse params; `Store.GetVM`; cari disk (tidak ada → error); readonly → error; status VM harus `running`/`paused` (lainnya → error "VM tidak berjalan"); storage via `Store.GetStorage(disk.StorageID)`; path absolut disk; `DialQMP(m.SocketPath(vmid))`; `query-block` → cari device ber-filename == pathAbs (normalisasi `filepath.Clean`); tidak ketemu → error.
- `tc.Progress(10)` → heal drift (aktual GiB dari `virtual-size` bytes, bulat ke atas; beda DB → `UpdateDiskSize(expected=db, actual)` CAS, log) → shrink/no-op checks vs aktual → `applyOnlineResize` dengan `dbUpdate = func(expectedOld, newGB) error { _, e := m.Store.UpdateDiskSize(ctx, vmid, diskID, expectedOld, newGB); return e }` dan qmpExec = client.Execute.
- Daftarkan `"vm.disk.resize": m.handleDiskResize` di `Handlers()`.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/hypervisor/ -v`
Expected: PASS semua.

- [ ] **Step 5: Commit**

```bash
git add internal/hypervisor/diskresize.go internal/hypervisor/diskresize_test.go internal/hypervisor/manager.go
git commit -m "feat: handler task vm.disk.resize — QMP block_resize online"
```

---
<!-- Task 2 — endpoint bercabang -->

### Task 2: Cabang endpoint resize untuk VM running/paused (202 + antrean)

**Files:**
- Modify: `internal/api/vm.go` (`handleResizeDisk` bercabang)
- Test: `internal/api/vm_test.go`

**Interfaces:**
- Consumes: `enqueueTask` existing; tipe task `vm.disk.resize` (Task 1, **tidak** ditambahkan ke `allowedTaskTypes`).
- Produces: `PUT` pada VM `running`/`paused` dengan validasi lolos → `202` body task (`type:"vm.disk.resize"`); shrink/readonly/rentang ditolak sinkron seperti jalur stopped; bentrok kunci resource → 409 existing (`resource_locked`).

- [ ] **Step 1: Write the failing HTTP tests**

Di `TestResizeDisk` existing tambah (set status via store seperti pola di sana):
- Status `running`, resize 10→20 → 202, task type benar, params memuat disk_id+size_gb benar; DB `size_gb` **belum** berubah (tetap 10 — berubah oleh handler).
- Status `running`, resize 5 → 400 (sebelum antrean).
- Status `paused`, resize 20 → 202.
- `POST /api/v1/tasks {"type":"vm.disk.resize",…}` → 400 `unknown_task_type` (generik dilarang).
- Antre task aktif kunci `vm:<vmid>` dibuat langsung via store di test → PUT resize running → 409.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/api/ -run TestResizeDisk -v`
Expected: FAIL (running masih 409 `vm_not_stopped` untuk kasus 202)

- [ ] **Step 3: Implement**

Di `handleResizeDisk`, setelah validasi rentang + readonly + shrink-vs-DB + sama-ukuran (urutan: rentang → readonly → stopped? Sesuaikan: cek status setelah readonly):
- `stopped` → alur existing apa adanya.
- `running`/`paused` → setelah validasi di atas: marshal params `{vmid, disk_id, size_gb}`, `enqueueTask(..., "vm.disk.resize", params, fmt.Sprintf("vm:%d", vmid))`; error antrean → teruskan `aerr` (409 untuk locked); sukses → `writeJSON(202, task)`.
- Status lain → 409 existing.
Catatan urutan: cek shrink memakai DB size (heal aktual terjadi di handler untuk jalur online).

- [ ] **Step 4: Run tests**

Run: `go test ./internal/api/ -v`
Expected: PASS semua (jalur stopped existing tetap hijau).

- [ ] **Step 5: Commit**

```bash
git add internal/api/vm.go internal/api/vm_test.go
git commit -m "feat: resize online via antrean task untuk VM running/paused"
```

---
<!-- Task 3 — UI -->

### Task 3: UI resize online (tombol aktif saat running + polling task)

**Files:**
- Modify: `web/src/api/client.ts` (`resizeDisk` membedakan VMDisk vs Task)
- Modify: `web/src/views/VMsView.vue` (tombol + catatan modal per status + polling)

**Interfaces:**
- Consumes: endpoint Task 2 (200 VMDisk / 202 Task); `api.getTask`.
- Produces: `api.resizeDisk(...)` mengembalikan `{kind:'disk',disk} | {kind:'task',task}` berdasar status HTTP — client `request` membuang status; builder menyesuaikan pemakaian `fetch` mentah khusus method ini atau menebak dari bentuk body (`type` ada → task). Tombol "Ubah ukuran" aktif untuk semua status kecuali transisi; modal menampilkan catatan sesuai status; submit pada jalur task → polling 2 dtk sampai terminal → muat ulang detail + toast hasil.

- [ ] **Step 1: Implement client + UI**

- Tombol: hapus `:disabled="selected.vm.status !== 'stopped'"` (tetap sembunyi untuk readonly).
- Modal: catatan dinamis — stopped: teks sekarang; running/paused: "VM berjalan: ukuran host diubah online tanpa restart; filesystem di dalam guest perlu diperbesar manual setelah ini (mis. `growpart`/`resize2fs`). Progres tampil di sini dan halaman Tasks."
- `submitResizeDisk`: hasil kind disk → alur sekarang; kind task → toast "Resize berjalan di background", polling `getTask` (interval dibersihkan saat terminal/unmount, pola import URL), terminal `success` → muat ulang detail + toast sukses; `error` → toast `task.error`; `cancelled` → toast peringatan. Submit disabled tetap `resizeSize <= resizeCurrent`.

- [ ] **Step 2: Typecheck + build**

Run: `cd web && npm run build`
Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add web/src/api/client.ts web/src/views/VMsView.vue
git commit -m "feat: UI resize disk online dengan polling task"
```

---
<!-- Task 4 — live E2E -->

### Task 4: Verifikasi live — resize online VM 100: 21 GB → 22 GB tanpa restart

**Files:**
- Test: `/tmp/opencode/ogpve-shots/disk_resize_online_test.py` (throwaway)

**Interfaces:**
- Consumes: seluruh Task 1–3; VM 100 running (disk 21G); QGA.

- [ ] **Step 1: Tulis skrip uji**

Playwright/API: login → assert VM100 running, disk 21G → UI panel detail: Ubah ukuran → 22 → Simpan → tunggu task selesai via polling API (≤300 dtk) → assert detail DB 22 → QGA: `blockdev --getsize64 /dev/vda` == 22<<30 → guest tetap `running` (uptime tidak reset: `uptime -s` sama sebelum/sesudah — catat boot id dari `/proc/sys/kernel/random/boot_id` sebelum dan sesudah, harus sama) → screendump konsol tidak crash → shrink online via API 10 → 400 (sebelum antrean) → resize saat stopped sebagai regresi cepat (stop → resize 23 via API → start → QGA getsize 23G) → biarkan VM running di akhir dengan disk 23G.

- [ ] **Step 2: Jalankan**

Run: `/tmp/opencode/pw-venv/bin/python /tmp/opencode/ogpve-shots/disk_resize_online_test.py`
Expected: `ALL OK` — termasuk boot_id sama sebelum/sesudah resize online.

- [ ] **Step 3: Catat hasil di ledger; tidak ada commit kode dari task ini.**

---