# Boot Order Setting Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Pengguna dapat memilih boot order saat membuat VM dan mengubahnya dari panel detail VM, dengan nilai yang tervalidasi backend dan langsung berlaku pada start berikutnya.

**Architecture:** Frontend menyediakan select terstruktur (`disk`, `cdrom`, `cdrom;disk`, `disk;cdrom`, `network`) di modal buat VM (default mengikuti ISO terpilih sampai pengguna mengubahnya manual) dan select inline di panel detail yang menyimpan lewat endpoint update config yang sudah ada. Backend menolak token boot order di luar allowlist pada `validateVMConfig` (dipakai create dan update).

**Tech Stack:** Go (`internal/api`), Vue 3 + Naive UI (web/), Playwright (venv `/tmp/opencode/pw-venv`) untuk uji live.

**Spec:** docs/superpowers/specs/2026-12-18-boot-order-setting-design.md

## Global Constraints

- Opsi select persis: `Disk saja`→`disk`, `CD-ROM saja`→`cdrom`, `CD-ROM lalu Disk`→`cdrom;disk`, `Disk lalu CD-ROM`→`disk;cdrom`, `Network saja`→`network`.
- Token yang diizinkan backend: `disk, cdrom, network, scsi0, ide0, ide2, sata0, virtio0, net0` atau satu huruf `c|d|n`; pemisah `;` atau `,`; string kosong tetap lolos (DB mengisi default `disk`).
- Default efektif modal: ISO terpilih → `cdrom;disk`, tanpa ISO → `disk`, **kecuali** pengguna sudah menyentuh select (pilihan manual menang).
- Update dari panel detail mengirim konfigurasi penuh VM terpilih dengan `boot_order` baru dan **tanpa** `cloudinit` (tidak tersentuh); perubahan hanya berlaku pada start berikutnya (tanpa restart otomatis).
- Nilai tersimpan di luar daftar opsi (mis. warisan `scsi0;net0`) tetap tampil sebagai opsi dinamis berlabel nilai itu sendiri; select tidak pernah kosong/menyesatkan.
- Commit per task dengan pesan gaya repo (`feat: ...`); verifikasi sebelum klaim selesai.

## Review Focus

1. **Nilai legacy di luar opsi** (`scsi0;net0` dari baris lama): panel detail harus menampilkannya apa adanya, dan menyimpan field lain tidak boleh menulis ulang boot order secara diam-diam — hanya perubahan eksplisit pada select yang menyimpan. Pin di Task 2 live check dengan VM yang dibuat via API bernilai `scsi0;net0`.
2. **Token sampah via API langsung** (`floppy`, `disk;ngawur`, `a=b`, token kosong dari `;;`): harus 400, bukan boot order kosong diam-diam di QEMU. Pin test Task 1.
3. **ISO dipilih lalu pengguna memilih manual `disk`** — pilihan manual menang atas default otomatis; VM tetap punya CD-ROM terpasang tetapi boot dari disk. Pin live check Task 2.
4. **Ubah boot order saat VM running**: diterima, tidak me-restart VM, berlaku pada start berikutnya; toast menyatakan itu. Perilaku update-existing tidak berubah (tidak ada test khusus; dibatasi pada wording UI).
5. **Select detail gagal simpan** (mis. API menolak): nilai select kembali ke nilai tersimpan via muat ulang detail, bukan menampilkan nilai yang tidak pernah tersimpan. Pin jalur catch di Task 2.

---
<!-- Task 1 — backend validation -->

### Task 1: Validasi token boot order di backend

**Files:**
- Modify: `internal/api/vm.go` (`validateVMConfig`)
- Test: `internal/api/vm_test.go` (test baru `TestValidateVMConfigBootOrder`, pola `TestValidateVMConfigPasswordNeedsUser` yang ada)

**Interfaces:**
- Consumes: `db.NewVM.BootOrder string` yang ada.
- Produces: penolakan 400 untuk token di luar allowlist pada create **dan** update (keduanya lewat `validateVMConfig`); pesan error persis: `boot_order tidak valid: <token>`.

- [ ] **Step 1: Write the failing test**

Tambahkan ke `internal/api/vm_test.go`:

```go
func TestValidateVMConfigBootOrder(t *testing.T) {
	base := db.NewVM{Name: "vm-uji", Cores: 1, MemoryMB: 512}
	for _, okOrder := range []string{"", "disk", "cdrom", "network", "cdrom;disk", "disk;cdrom", "dc", "scsi0;net0"} {
		v := base
		v.BootOrder = okOrder
		if msg := validateVMConfig(v); msg != "" {
			t.Fatalf("boot_order %q harus lolos, dapat: %s", okOrder, msg)
		}
	}
	for _, badOrder := range []string{"floppy", "disk;ngawur", "a=b", "disk;;cdrom"} {
		v := base
		v.BootOrder = badOrder
		if msg := validateVMConfig(v); msg == "" {
			t.Fatalf("boot_order %q harus ditolak", badOrder)
		}
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/api/ -run TestValidateVMConfigBootOrder -v`
Expected: FAIL (`floppy` dkk lolos validasi saat ini, hanya cek panjang)

- [ ] **Step 3: Implement in `internal/api/vm.go`**

Di `validateVMConfig`, setelah cek panjang `boot_order` yang ada, tambahkan
validasi token: bila `in.BootOrder` tidak kosong, pecah dengan
`strings.FieldsFunc` pemisah `;` dan `,`; tiap token di-trim dan
di-lowercase; izinkan tepat salah satu dari
`disk, cdrom, network, scsi0, ide0, ide2, sata0, virtio0, net0` atau satu
huruf `c`, `d`, `n`. Token pertama yang melanggar menghasilkan
`boot_order tidak valid: <token>` (token setelah trim+lowercase).

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/api/ -v`
Expected: PASS (termasuk `TestStorageUploadAndVMPreview` lama)

- [ ] **Step 5: Commit**

```bash
git add internal/api/vm.go internal/api/vm_test.go
git commit -m "feat: validasi token boot order pada create/update VM"
```

---
<!-- Task 2 — frontend -->

### Task 2: Select boot order di modal + panel detail, verifikasi live

**Files:**
- Modify: `web/src/api/client.ts` (method `updateVMConfig`)
- Modify: `web/src/views/VMsView.vue` (opsi, state form, select modal, select detail, handler simpan)

**Interfaces:**
- Consumes: endpoint `PUT /api/v1/vms/{vmid}` yang ada; token hasil Task 1.
- Produces: `api.updateVMConfig(vmid, input)` dengan input
  `{ name, cores, memory_mb, machine_type?, bios, boot_order, firewall_enabled? }`
  mengembalikan `Promise<VMDetail>`; konstanta `bootOrderOptions` (label/nilai per Global Constraints) dipakai modal dan panel detail.

- [ ] **Step 1: Typecheck baseline**

Run: `cd web && npm run typecheck`
Expected: PASS sebelum perubahan.

- [ ] **Step 2: Implement**

- `web/src/api/client.ts`: tambah method mengikuti pola `updateNode` yang ada:

```ts
updateVMConfig: (
  vmid: number,
  input: {
    name: string
    cores: number
    memory_mb: number
    machine_type?: string
    bios: string
    boot_order: string
    firewall_enabled?: boolean
  },
) => request<VMDetail>(`/api/v1/vms/${vmid}`, { method: 'PUT', body: JSON.stringify(input) }),
```

- `web/src/views/VMsView.vue`:
  - Konstanta `bootOrderOptions` dengan lima opsi Global Constraints.
  - State form: `boot_order: 'disk'`, `bootOrderTouched = ref(false)`.
    Select "Boot order" di tab Umum sesudah BIOS; `@update:value` men-set
    `bootOrderTouched = true`.
  - Di `createVM`: nilai efektif
    `bootOrderTouched.value ? form.boot_order : (isoTerpilih ? 'cdrom;disk' : 'disk')`
    menggantikan logika `let bootOrder` yang ada (lampiran disk ISO tidak berubah).
    Sukses: reset `form.boot_order = 'disk'` dan `bootOrderTouched = false`
    di samping reset yang ada.
  - Panel detail: ganti item teks Boot menjadi `n-select` kecil terikat
    `bootOrderDraft` (ref baru, disinkronkan dari `selected.vm.boot_order`
    lewat `watch` pada `selected`); opsi computed = `bootOrderOptions`
    ditambah `{ label: <nilai>, value: <nilai> }` di depan bila draft tidak
    ada di daftar. Handler `onBootOrderChange(v)`:
    abaikan bila sama dengan tersimpan; panggil `api.updateVMConfig` dengan
    konfigurasi penuh VM terpilih dan `boot_order: v` (tanpa `cloudinit`);
    sukses → `message.success('Boot order disimpan. Berlaku saat VM start berikutnya.')`
    lalu muat ulang detail dari `api.getVM`; gagal →
    `message.error(...)` lalu muat ulang detail (select kembali ke tersimpan).

- [ ] **Step 3: Typecheck + build**

Run: `cd web && npm run build`
Expected: PASS.

- [ ] **Step 4: Live verification (Playwright, pola skrip uji sebelumnya)**

1. `make build-go` dari root, restart agent+API seperti redeploy biasa.
2. Buat VM legacy via API konteks browser dengan `boot_order: "scsi0;net0"`.
3. UI: login → `/vms` → klik VM legacy → assert select Boot menampilkan
   `scsi0;net0` (opsi dinamis).
4. Modal Buat VM: isi nama `vm-boot-test`, tab Disk pilih ISO Ubuntu,
   tab Umum **tidak** menyentuh select → submit → assert detail API
   `boot_order == "cdrom;disk"`.
5. Buat VM kedua `vm-boot-test2` dengan ISO dipilih tetapi select manual
   diubah ke `Disk saja` → assert detail `boot_order == "disk"`.
6. Pada VM pertama (panel detail): ubah select ke `Disk saja` → tunggu
   toast sukses → GET detail assert `boot_order == "disk"`; screenshot
   panel detail dan modal terisi.
7. Hapus kedua VM uji via API; assert daftar VM bersih dari keduanya.

Expected: semua assert hijau.

- [ ] **Step 5: Commit + push**

```bash
git add web/src/api/client.ts web/src/views/VMsView.vue
git commit -m "feat: pilihan boot order di modal Buat VM dan panel detail VM"
git push origin main
```

---
