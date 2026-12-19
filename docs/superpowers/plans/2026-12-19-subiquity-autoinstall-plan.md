# Subiquity Autoinstall Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** VM dengan toggle autoinstall aktif terinstall Ubuntu dari ISO tanpa pengawasan, memakai blok `autoinstall` pada seed NoCloud yang diturunkan dari field cloud-init existing.

**Architecture:** Kolom baru `vm_cloudinit.autoinstall` → `cloudinit.Config.Autoinstall+PasswordHash` → `RenderUserData` menambahkan blok `autoinstall` (identity ter-hash SHA512-crypt, ssh, packages); UI modal Buat VM mendapat satu switch. Validasi API: autoinstall butuh user.

**Tech Stack:** Go (`internal/db`, `internal/cloudinit`, `internal/api`, `internal/hypervisor`), Vue 3 + Naive UI (web/), Playwright/QGA untuk live E2E.

**Spec:** docs/superpowers/specs/2026-12-19-subiquity-autoinstall-design.md

## Global Constraints

- Tanpa toggle (default) user-data byte-identical dengan perilaku sebelum perubahan untuk konfigurasi yang sama.
- Sandi pada blok identity wajib hash `$6$…` (SHA512-crypt), tidak pernah plaintext tambahan di seed.
- Blok hanya ditulis bila autoinstall aktif dan user non-kosong; validasi API menolak autoinstall tanpa user (400).
- Storage/network subiquity memakai default guided/live — tidak ada field baru untuk keduanya (non-goal).
- Commit per task gaya repo; verifikasi sebelum klaim selesai.

## Review Focus

1. **Subiquity guided memilih disk yang salah** (VM punya CD-ROM ISO + disk sistem): install harus mendarat di disk virtio VM, bukan gagal karena CD. Pin live E2E Task 5 (guest terboot dari disk terinstall).
2. **Hash tidak valid format** → subiquity menolak identity dan install gagal: pin unit `HashPassword` (format `$6$…` + verifikasi ulang) Task 2 dan login guest Task 5.
3. **Toggle aktif tanpa user**: API menolak 400 dan render tidak menulis blok setengah-setengah. Pin Task 2 (render) + Task 3 (API).
4. **Regresi seed normal**: user-data tanpa autoinstall untuk konfigurasi sama harus byte-identical. Pin test kesetaraan Task 2.
5. **Sandi berisi karakter YAML khusus** (`:`, `#`, spasi): aman karena hanya hash yang ditulis; pin render test dengan sandi semacam itu Task 2.

---
<!-- Task 1 — DB: kolom + field -->

### Task 1: Kolom `autoinstall` pada vm_cloudinit + field Go

**Files:**
- Create: `internal/db/migrations/0022_cloudinit_autoinstall.sql`
- Modify: `internal/db/vm.go` (field `VMCloudInit.Autoinstall`, semua query cloud-init: scan/insert/update)
- Modify: `internal/db/snapshot.go` (insert cloud-init di clone bila ada)
- Test: `internal/db/` (test baru kecil) atau `internal/api/vm_test.go`

**Interfaces:**
- Consumes: sistem migrasi existing (file SQL bernomor berurutan, terapan saat startup).
- Produces: `db.VMCloudInit.Autoinstall bool \`json:"autoinstall,omitempty"\``; `ALTER TABLE vm_cloudinit ADD COLUMN autoinstall INTEGER NOT NULL DEFAULT 0`.

- [ ] **Step 1: Temukan semua situs SQL cloud-init**

Run: `grep -rn "vm_cloudinit" internal/db/*.go`
Expected: daftar situs INSERT/SELECT/UPDATE yang harus menyertakan kolom baru (termasuk snapshot/clone bila menulis baris cloud-init).

- [ ] **Step 2: Migrasi + field + query**

Buat `0022_cloudinit_autoinstall.sql`:
```sql
ALTER TABLE vm_cloudinit ADD COLUMN autoinstall INTEGER NOT NULL DEFAULT 0;
```
Tambah field ke `VMCloudInit`; sertakan kolom di semua situs dari Step 1 (scan ke variabel bertipe, tulis sebagai 0/1 dari bool).

- [ ] **Step 3: Test round-trip**

Test baru (pola test db/api existing): buat VM dengan `CloudInit{User:"ubuntu", Autoinstall:true}` → baca detail → `Autoinstall==true`; buat VM tanpa cloud-init → detail `Autoinstall==false`.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/db/ ./internal/api/ -v`
Expected: PASS semua (DB test lama tetap hijau — migrasi baru diterapkan ke DB uji fresh).

- [ ] **Step 5: Commit**

```bash
git add internal/db/migrations/0022_cloudinit_autoinstall.sql internal/db/vm.go internal/db/snapshot.go
git commit -m "feat: kolom autoinstall pada vm_cloudinit"
```

---
<!-- Task 2 — cloudinit: render + hash -->

### Task 2: Blok autoinstall di RenderUserData + HashPassword

**Files:**
- Modify: `internal/cloudinit/cloudinit.go` (`Config.Autoinstall`, `Config.PasswordHash`, `HashPassword`, blok render)
- Modify: `internal/hypervisor/manager.go` (`prepareCloudInit` mengisi PasswordHash)
- Test: `internal/cloudinit/cloudinit_test.go`

**Interfaces:**
- Consumes: `golang.org/x/crypto/sha512crypt` (dep baru — Step 1); `sshKeyLines`, `sanitizeYAMLValue` existing.
- Produces: `cloudinit.HashPassword(plaintext string) (string, error)`; `Config.Autoinstall bool`, `Config.PasswordHash string`; `RenderUserData` menulis blok `autoinstall` sesuai spec (hanya bila `cfg.Autoinstall && cfg.User != ""`).

- [ ] **Step 1: Tambah dependency sha512crypt**

Run: `go get golang.org/x/crypto/sha512crypt@v0.62.0 && go doc golang.org/x/crypto/sha512crypt | head -20`
Expected: paket terunduh, `go.mod/go.sum` berubah. Bila unduhan gagal (tidak ada jaringan): fallback — implementasikan `HashPassword` lewat `openssl passwd -6 -stdin` (`exec.CommandContext`, timeout 10 dtk) dan catat ruling di ledger; signature persis sama.

- [ ] **Step 2: Write the failing tests**

Di `internal/cloudinit/cloudinit_test.go`:
- `TestRenderAutoinstall`: Config{VMID:100, Hostname:"vm-uji", User:"ubuntu", PasswordHash:"$6$salt$hash", SSHKeys:"ssh-ed25519 AAAA uji", Packages:"curl\nhtop", Autoinstall:true} → user-data mengandung blok:
  ```
  autoinstall:
    version: 1
    identity:
      hostname: vm-uji
      username: ubuntu
      password: $6$salt$hash
    ssh:
      install-server: true
      authorized-keys:
        - ssh-ed25519 AAAA uji
    packages:
      - curl
      - htop
  ```
  (assert per baris dengan `strings.Contains` pola existing di file test.)
- Hostname kosong → `hostname: vm-100`.
- Autoinstall tanpa user → tidak ada blok `autoinstall`.
- Nonaktif dengan Config identik → output byte-identical dengan sebelum perubahan (bandingkan terhadap string ekspektasi lengkap dari perilaku lama untuk fixture yang sama — tulis fixture dari output saat ini sebelum perubahan lalu pin).
- `TestHashPassword`: hasil berprefix `$6$`, dan terverifikasi cocok dengan sandi asal lewat mekanisme paket (mis. hitung ulang dengan salt terekstrak dari hash, atau `Verify` bila paket menyediakannya — call builder dari `go doc` Step 1); sandi salah → tidak cocok. Sandi berisi `: #` spasi ikut diuji pada render (hash tetap satu baris skalar aman).

- [ ] **Step 3: Run tests to verify they fail**

Run: `go test ./internal/cloudinit/ -run 'TestRenderAutoinstall|TestHashPassword' -v`
Expected: FAIL (blok belum ada)

- [ ] **Step 4: Implement**

- `HashPassword`: `sha512crypt.Generate([]byte(plaintext), nil)` (atau sesuai API dari `go doc`) → string.
- `Config`: tambah field di atas.
- `RenderUserData`: setelah blok packages existing, bila aktif dan user non-kosong tulis blok sesuai spec; hostname dari `cfg.Hostname` ter-sanitize atau `vm-<VMID>`; baris `password:` hanya bila `PasswordHash != ""`; blok `ssh:` hanya bila ada kunci; blok `packages:` hanya bila ada paket.
- `prepareCloudInit` (hypervisor/manager.go): isi `cfg.Autoinstall` dari `detail.CloudInit.Autoinstall`; bila sandi non-kosong, `cfg.PasswordHash, _ = cloudinit.HashPassword(...)` (abaikan error → kosong, render melewatkan baris sandi).

- [ ] **Step 5: Run tests**

Run: `go test ./internal/cloudinit/ ./internal/hypervisor/ -v`
Expected: PASS semua (termasuk `TestRenderers`, `TestRenderCloudInitInputs` lama).

- [ ] **Step 6: Commit**

```bash
git add internal/cloudinit/cloudinit.go internal/cloudinit/cloudinit_test.go internal/hypervisor/manager.go go.mod go.sum
git commit -m "feat: blok autoinstall pada user-data + hash sandi SHA512-crypt"
```

---
<!-- Task 3 — API validasi -->

### Task 3: Validasi API autoinstall-butuh-user

**Files:**
- Modify: `internal/api/vm.go` (`validateVMConfig`)
- Test: `internal/api/vm_test.go`

**Interfaces:**
- Consumes: `db.VMCloudInit.Autoinstall` (Task 1).
- Produces: `validateVMConfig` menolak `CloudInit.Autoinstall==true && User==""` dengan pesan persis `autoinstall membutuhkan user cloud-init` (berlaku create dan update).

- [ ] **Step 1: Write the failing tests**

Tambahkan ke test validasi existing (pola `TestValidateVMConfigPasswordNeedsUser`):
- `CloudInit{Autoinstall:true}` tanpa user → pesan sama persis.
- `CloudInit{Autoinstall:true, User:"ubuntu"}` → lolos.
- HTTP-level: POST create VM dengan `"cloudinit":{"autoinstall":true,"user":""}` → 400; dengan user → 201 dan detail `cloudinit.autoinstall==true`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/api/ -run 'TestValidateVMConfig' -v`
Expected: FAIL (kasus tanpa user lolos saat ini)

- [ ] **Step 3: Implement**

Di `validateVMConfig` pada bagian cloud-init existing (bersebelahan aturan password-butuh-user): bila `in.CloudInit != nil && in.CloudInit.Autoinstall && trim(in.CloudInit.User) == ""` kembalikan pesan di atas.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/api/ -v`
Expected: PASS semua.

- [ ] **Step 5: Commit**

```bash
git add internal/api/vm.go internal/api/vm_test.go
git commit -m "feat: validasi autoinstall membutuhkan user cloud-init"
```

---
<!-- Task 4 — UI toggle -->

### Task 4: Switch Autoinstall di modal Buat VM

**Files:**
- Modify: `web/src/views/VMsView.vue` (form field + buildCloudInit + reset)
- Modify: `web/src/api/client.ts` (`VMCreateInput.cloudinit.autoinstall?: boolean`)

**Interfaces:**
- Consumes: tipe `VMCreateInput` existing.
- Produces: `form.ci_autoinstall: boolean` (default false); payload `cloudinit.autoinstall` hanya dikirim bersama blok cloudinit (ikut di `anyFilled` agar toggle saja tanpa field lain tetap membentuk blok — dengan user kosong API akan menolak dengan pesan jelas).

- [ ] **Step 1: Implement**

- `client.ts`: tambah `autoinstall?: boolean` pada interface cloudinit di `VMCreateInput`.
- Form: field `ci_autoinstall: false` pada reactive form; `resetCloudInitForm` mengosongkannya.
- `buildCloudInit`: sertakan `autoinstall: form.ci_autoinstall` pada objek yang dikembalikan; `anyFilled` ikut mempertimbangkan toggle.
- Template tab Jaringan & Cloud-Init: `n-form-item` dengan `n-switch` berlabel "Autoinstall (install dari ISO tanpa pengawasan)" + catatan kecil bahwa butuh user terisi dan hanya berlaku saat VM di-boot dari ISO installer.

- [ ] **Step 2: Typecheck + build**

Run: `cd web && npm run build`
Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add web/src/views/VMsView.vue web/src/api/client.ts
git commit -m "feat: switch autoinstall di tab cloud-init modal Buat VM"
```

---
<!-- Task 5 — live E2E di VM 100 -->

### Task 5: Verifikasi live — install VM 100 tanpa pengawasan sampai terboot dari disk

**Files:**
- Test: `/tmp/opencode/ogpve-shots/autoinstall_e2e.py` (throwaway)

**Interfaces:**
- Consumes: seluruh Task 1–4; VM 100 existing (ISO Ubuntu 22.04 terpasang, disk virtio0); QGA.

- [ ] **Step 1: Siapkan VM 100 via API**

PUT detail VM 100 dengan cloudinit `{user:"ubuntu", password:"test12345", autoinstall:true}` (field wajib lain sesuai `handleUpdateVM`: nama, cores, memory, bios, boot_order dari GET saat ini). Bila memori 1024 MB menghambat installer (bukti: OOM di jurnal guest / install tidak maju dalam 10 mnt), naikkan `memory_mb` ke 2048 pada PUT yang sama dan catat di log sesi — call builder berdasarkan bukti, bukan tebakan.

- [ ] **Step 2: Tulis skrip uji**

Playwright/API (pola `cloudimg_import_test.py`): login → PUT cloudinit → stop VM 100 bila running → start → poll QGA `guest-ping` ≤ 25 mnt (selama itu screendump berkala disimpan; kedipan TUI boleh terjadi) → setelah QGA hidup: `guest-exec` capture-output: `cat /etc/os-release | head -2`, `id ubuntu`, `hostname`, `systemctl is-system-running` → assert user ada + hostname cocok + running/degraded wajar → screendump konsol login → catat: apakah framebuffer sempat berkedip selama proses (dari seri screendump).

- [ ] **Step 3: Jalankan**

Run: `/tmp/opencode/pw-venv/bin/python /tmp/opencode/ogpve-shots/autoinstall_e2e.py`
Expected: `ALL OK` — guest terinstall dan QGA menjawab dari sistem terinstall (bukti: `id ubuntu` sukses dan hostname dari identity).

- [ ] **Step 4: Catat hasil di ledger; tidak ada commit kode dari task ini.**

---