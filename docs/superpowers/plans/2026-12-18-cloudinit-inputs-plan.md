# Cloud-Init Inputs Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Modal Buat VM mengumpulkan user, kata sandi, kunci SSH, jaringan (DHCP/statis), server DNS, dan domain DNS cloud-init yang tersimpan dan ter-render sungguhan saat VM pertama boot.

**Architecture:** Field terstruktur di UI dirakit frontend menjadi string `ipconfig` gaya Proxmox (`ip=<addr>/<prefix>,gw=<gw>`) pada kolom lama; backend mem-parsing format itu saat men-generate network-config netplan v2, termasuk `search:` dari kolom `dns_domain` baru. Password mendapat kolom baru dan dirender ke user-data sebagai `users[].password` + `expire: false` + `ssh_pwauth: true`.

**Tech Stack:** Go (internal/cloudinit, internal/db, internal/hypervisor), SQLite migrations, Vue 3 + Naive UI + SweetAlert2 (web/), Playwright (venv `/tmp/opencode/pw-venv`) untuk uji live.

**Spec:** docs/superpowers/specs/2026-12-18-cloudinit-inputs-design.md

## Global Constraints

- Migrasi wajib bernama `0021_cloudinit_password_dns.sql`; kolom `password` dan `dns_domain` bertipe `TEXT NOT NULL DEFAULT ''` pada tabel `vm_cloudinit`.
- `ipconfig` terstruktur disimpan sebagai `ip=<alamat>/<prefix>,gw=<gateway>` (bagian `gw=` dihilangkan bila gateway kosong); nilai tanpa `=` tetap passthrough YAML lama apa adanya.
- Password dirender hanya di dalam blok user pertama (`password:` + `expire: false`) dan hanya bila password terisi; `ssh_pwauth: true` ditulis di tingkat atas hanya bila password terisi. Semua nilai skalar disanitasi dengan `sanitizeYAMLValue` yang ada.
- `nameservers.search` hanya dari `dns_domain`; `nameservers.addresses` dari `nameserver` yang dipisah koma/spasi (perilaku lama).
- Password plaintext di SQLite (konsisten Proxmox); dilarang hashing di browser maupun DB layer.
- Nama JSON di seluruh stack persis: `password` dan `dns_domain`.
- Commit per task dengan pesan gaya repo (`feat: ...`); verifikasi sebelum klaim selesai (`verification-before-completion`).

## Review Focus

1. **Password terisi tapi user kosong** — user-data saat ini hanya menulis blok `users:` bila user non-kosong; password tanpa user akan hilang diam-diam. Ekspektasi orang wajar: sandi terpasang pada user yang dibuat. Test di Task 1 mem-pin perilaku backend; frontend di Task 3 menolak submit sandi tanpa user.
2. **Injeksi YAML lewat password/dns_domain** — nilai berisi baris baru tidak boleh menjadi direktif cloud-config baru. Test pola `evil` yang sudah ada di `TestRenderers` diperluas ke password dan domain.
3. **`ipconfig` lama berisi `=` yang bukan format k=v** (mis. YAML mentah dengan `=` di nilai) — tidak boleh salah parse menjadi netplan rusak. Test di Task 1: hanya string satu baris tanpa spasi yang diawali `ip=` atau `gw=` yang diparse; sisanya passthrough.
4. **Hanya domain DNS yang diisi (DHCP, tanpa nameserver)** — orang wajar mengharapkan domain tetap berlaku; network-config harus tetap dihasilkan berisi `search:` saja pada cabang DHCP.
5. **Mode statis tanpa `ip=` (hanya `gw=`)** — tidak boleh menghasilkan `addresses` kosong/rusak; perlakukan sebagai DHCP. Test di Task 1.

---
<!-- Task 1 — rendering -->

### Task 1: Rendering cloud-init (password, ipconfig terstruktur, DNS search)

**Files:**
- Modify: `internal/cloudinit/cloudinit.go`
- Test: `internal/cloudinit/cloudinit_test.go`

**Interfaces:**
- Consumes: `Config` yang ada (`User`, `SSHKeys`, `IPConfig`, `Nameserver`, `Packages`).
- Produces: `Config.Password string`, `Config.DNSDomain string`; perilaku baru `RenderUserData` (password + expire + ssh_pwauth) dan `RenderNetworkConfig` (parse `k=v`, search domain). Task 2 memetakan field ini dari `db.VMCloudInit`.

- [ ] **Step 1: Write the failing tests**

Tambahkan ke `internal/cloudinit/cloudinit_test.go` (ikuti pola `TestRenderers` yang ada):

```go
func TestRenderCloudInitInputs(t *testing.T) {
	// Password: masuk user pertama, expire false, ssh_pwauth aktif.
	ud := RenderUserData(Config{User: "ubuntu", Password: "rahasia123"})
	if !strings.Contains(ud, "    password: rahasia123\n") ||
		!strings.Contains(ud, "    expire: false\n") ||
		!strings.Contains(ud, "ssh_pwauth: true\n") {
		t.Fatalf("password user-data tidak sesuai:\n%s", ud)
	}
	// Tanpa password: tidak ada direktif sandi.
	if ud2 := RenderUserData(Config{User: "ubuntu"}); strings.Contains(ud2, "password:") || strings.Contains(ud2, "ssh_pwauth") {
		t.Fatalf("tanpa password tidak boleh ada direktif sandi:\n%s", ud2)
	}
	// Password tanpa user: blok users tidak ditulis (password tidak menggantung).
	if ud3 := RenderUserData(Config{Password: "rahasia123"}); strings.Contains(ud3, "password:") {
		t.Fatalf("password tanpa user harus diabaikan:\n%s", ud3)
	}
	// Injeksi lewat password tidak lolos.
	evil := RenderUserData(Config{User: "ubuntu", Password: "x\npwned: true"})
	if strings.Contains(evil, "\npwned: true") {
		t.Fatalf("injeksi YAML via password lolos:\n%s", evil)
	}
	// Statis dari ipconfig gaya Proxmox + nameserver + search domain.
	nc := RenderNetworkConfig(Config{
		IPConfig: "ip=10.0.0.5/24,gw=10.0.0.1", Nameserver: "1.1.1.1, 8.8.8.8", DNSDomain: "example.local",
	})
	for _, want := range []string{"dhcp4: false", "- 10.0.0.5/24", "gateway4: 10.0.0.1", "- 1.1.1.1", "- 8.8.8.8", "search:", "- example.local"} {
		if !strings.Contains(nc, want) {
			t.Fatalf("network-config statis kurang %q:\n%s", want, nc)
		}
	}
	// Hanya gw= tanpa ip= -> DHCP (tanpa addresses).
	ncGw := RenderNetworkConfig(Config{IPConfig: "gw=10.0.0.1"})
	if strings.Contains(ncGw, "addresses:") || !strings.Contains(ncGw, "dhcp4: true") {
		t.Fatalf("gw-saja harus DHCP:\n%s", ncGw)
	}
	// Domain saja pada DHCP tetap menghasilkan network-config berisi search.
	ncDom := RenderNetworkConfig(Config{IPConfig: "dhcp", DNSDomain: "example.local"})
	if !strings.Contains(ncDom, "search:") || !strings.Contains(ncDom, "- example.local") || !strings.Contains(ncDom, "dhcp4: true") {
		t.Fatalf("DHCP+domain saja harus menghasilkan search:\n%s", ncDom)
	}
	// YAML mentah lama tetap passthrough utuh.
	raw := "version: 2\nethernets:\n  eth0:\n    dhcp4: true\n"
	if got := RenderNetworkConfig(Config{IPConfig: raw}); got != raw+"\n" {
		t.Fatalf("passthrough YAML berubah: %q", got)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/cloudinit/ -run TestRenderCloudInitInputs -v`
Expected: FAIL (compile error: field Password/DNSDomain belum ada)

- [ ] **Step 3: Implement in `internal/cloudinit/cloudinit.go`**

- Tambahkan field ke `Config`: `Password string` dan `DNSDomain string`.
- `RenderUserData`: di dalam blok user (setelah `shell:`), bila password terisi tulis
  `    password: <sanitizeYAMLValue(Password)>` dan `    expire: false`.
  Bila password terisi, tulis `ssh_pwauth: true` sebagai direktif tingkat atas
  (setelah blok users, sebelum packages). Tanpa user, blok users tidak ditulis
  sama sekali (perilaku sekarang), sehingga password ikut terabaikan.
- `RenderNetworkConfig`: sebelum cabang passthrough yang ada, deteksi format
  terstruktur: satu baris, tanpa spasi, berisi `=`, dan pasangan pertamanya
  berkey `ip` atau `gw`. Bila cocok, parse pasangan `k=v` (pisah koma):
  hasilkan netplan v2 (`version: 2`, `ethernets.id0.match.name: "e*"`):
  - `ip` terisi -> `dhcp4: false`, `addresses: [<ip>]`, dan `gateway4: <gw>` bila `gw` terisi.
  - `ip` kosong -> `dhcp4: true` (gateway diabaikan).
  - `nameservers:` hanya bila `Nameserver` atau `DNSDomain` terisi;
    `addresses:` dari nameserver seperti cabang DHCP lama, `search: [<dns_domain>]` bila terisi.
  Selain itu perilaku lama persis: YAML mentah passthrough; `dhcp`+nameserver
  menghasilkan konfigurasi lama **ditambah** `search:` bila `DNSDomain` terisi;
  dhcp polos tanpa keduanya tetap `""`.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/cloudinit/ -v`
Expected: PASS (`TestRenderers` lama tetap hijau — perhatikan asersi dhcp polos kosong tidak berubah)

- [ ] **Step 5: Commit**

```bash
git add internal/cloudinit/cloudinit.go internal/cloudinit/cloudinit_test.go
git commit -m "feat: render password, ipconfig terstruktur, dan DNS search di cloud-init"
```

---
<!-- Task 2 — persistence -->

### Task 2: Persistensi password + dns_domain (migrasi, DB, pemetaan agent)

**Files:**
- Create: `internal/db/migrations/0021_cloudinit_password_dns.sql`
- Modify: `internal/db/vm.go` (struct `VMCloudInit`, INSERT CreateVM, SELECT detail, UPSERT UpdateVMConfig)
- Modify: `internal/db/snapshot.go` (INSERT salinan cloud-init pada clone VM)
- Modify: `internal/hypervisor/manager.go` (`prepareCloudInit`: syarat aktif + pemetaan ke `cloudinit.Config`)
- Test: `internal/db/vm_test.go` (tambah satu test roundtrip mengikuti helper setup yang sudah ada di berkas itu)

**Interfaces:**
- Consumes: `cloudinit.Config.Password` dan `cloudinit.Config.DNSDomain` dari Task 1.
- Produces: `db.VMCloudInit.Password` (`json:"password"`), `db.VMCloudInit.DNSDomain` (`json:"dns_domain"`); kolom `password`/`dns_domain` di `vm_cloudinit`; backup/restore ikut membawa keduanya lewat struct `db.VMCloudInit` pada metadata (tanpa perubahan kode backup).

- [ ] **Step 1: Write the failing test**

Di `internal/db/vm_test.go`, ikuti pola setup test create VM yang sudah ada
di berkas tersebut, tambah test roundtrip cloud-init lengkap:

```go
func TestVMCloudInitPasswordDNSRoundtrip(t *testing.T) {
	// setup store persis pola test create di berkas ini, lalu:
	in := NewVM{
		Name: "vm-cloudinit", Cores: 1, MemoryMB: 512, BIOS: "seabios", BootOrder: "disk",
		Disks: []NewDisk{{StorageID: <storage id dari setup>, Bus: "virtio", SizeGB: 1, Format: "qcow2"}},
		CloudInit: &VMCloudInit{
			User: "ubuntu", SSHKeys: "ssh-ed25519 AAAA kunci", IPConfig: "ip=10.0.0.5/24,gw=10.0.0.1",
			Nameserver: "1.1.1.1", DNSDomain: "example.local", Password: "rahasia123", Packages: "htop",
		},
	}
	detail, err := store.CreateVM(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.GetVM(ctx, detail.VM.VMID)
	if err != nil {
		t.Fatal(err)
	}
	if got.CloudInit == nil || got.CloudInit.Password != "rahasia123" || got.CloudInit.DNSDomain != "example.local" {
		t.Fatalf("cloud-init roundtrip meleset: %+v", got.CloudInit)
	}
}
```

Catatan nama variabel store/ctx/storage mengikuti helper yang sudah ada di
`vm_test.go` — samakan persis, jangan buat helper baru.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/db/ -run TestVMCloudInitPasswordDNSRoundtrip -v`
Expected: FAIL (compile error: field belum ada; atau `no such column` bila migrasi belum dibuat)

- [ ] **Step 3: Implement**

- `internal/db/migrations/0021_cloudinit_password_dns.sql` (ikuti gaya 0005):

```sql
-- 0021_cloudinit_password_dns.sql: kata sandi user cloud-init dan domain DNS (search).
ALTER TABLE vm_cloudinit ADD COLUMN password TEXT NOT NULL DEFAULT '';
ALTER TABLE vm_cloudinit ADD COLUMN dns_domain TEXT NOT NULL DEFAULT '';
```

- `internal/db/vm.go`: tambah `Password string \`json:"password"\`` dan
  `DNSDomain string \`json:"dns_domain"\`` ke struct `VMCloudInit`; perbarui
  ketiga SQL yang menyentuh `vm_cloudinit` (kolom + argumen, urutan kolom
  bebas asal konsisten): INSERT pada `CreateVM`, SELECT pada detail
  (`GetVM`), dan UPSERT pada `UpdateVMConfig` (termasuk klausa `DO UPDATE`).
- `internal/db/snapshot.go`: INSERT salinan cloud-init pada clone VM ikutkan
  kedua kolom baru dari `src.CloudInit`.
- `internal/hypervisor/manager.go` `prepareCloudInit`:
  syarat aktif ditambah `ci.Password == ""` dan `ci.DNSDomain == ""` pada
  rantai kosong yang ada; pemetaan `cloudinit.Config` tambah
  `Password: ci.Password, DNSDomain: ci.DNSDomain`.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/db/ ./internal/hypervisor/ ./internal/api/ -v`
Expected: PASS (test cloud-init lain di paket ini tidak regresi)

- [ ] **Step 5: Commit**

```bash
git add internal/db/migrations/0021_cloudinit_password_dns.sql internal/db/vm.go internal/db/snapshot.go internal/hypervisor/manager.go internal/db/vm_test.go
git commit -m "feat: simpan password dan dns_domain cloud-init (migrasi 0021)"
```

---
<!-- Task 3 — frontend -->

### Task 3: Field cloud-init di modal Buat VM + verifikasi live

**Files:**
- Modify: `web/src/api/client.ts` (tipe cloudinit pada `VMDetail` dan `VMCreateInput`)
- Modify: `web/src/views/VMsView.vue` (state form, tab Jaringan & Cloud-Init, perakitan payload, validasi)

**Interfaces:**
- Consumes: JSON `password`/`dns_domain` dari Task 2; format `ipconfig` gaya `ip=...,gw=...` dari Task 1.
- Produces: payload `cloudinit: { user, password, sshkeys, ipconfig, nameserver, dns_domain, packages }`.

- [ ] **Step 1: Typecheck baseline**

Run: `cd web && npm run typecheck`
Expected: PASS sebelum perubahan (baseline bersih).

- [ ] **Step 2: Implement types + form + payload**

- `web/src/api/client.ts`: pada `VMDetail.cloudinit` dan `VMCreateInput.cloudinit`
  tambahkan `password: string` dan `dns_domain: string` (input: opsional).
- `web/src/views/VMsView.vue`:
  - State form tambah: `ci_user`, `ci_password`, `ci_sshkeys`, `ci_dns_servers`,
    `ci_dns_domain`, `ci_net_mode` (`'dhcp' | 'static'`), `ci_ip`, `ci_gw`.
    Pertahankan field lama `packages` dan `bridge`/`firewall_enabled`.
  - Tab "Jaringan & Cloud-Init": susun ulang menjadi
    User (span-2), Kata sandi (span-2, `type="password" show-password-on="click"`,
    catatan kecil "Disimpan di database dan disuntikkan ke cloud-init saat VM pertama boot."),
    Kunci publik SSH (textarea span-2, hint satu kunci per baris),
    Bridge + Firewall (yang ada), Mode jaringan (select DHCP/Statis),
    IP + prefix dan Gateway (hanya tampil saat mode statis),
    Server DNS (span-2), Domain DNS (span-2), Paket cloud-init menjadi textarea.
  - `createVM`: rakit `ipconfig` — statis: `ip=${ci_ip.trim()}` + `,gw=${ci_gw.trim()}` bila gw terisi;
    dhcp: `'dhcp'`. Validasi sebelum submit: mode statis wajib `ci_ip` berisi `/`;
    password terisi wajib user terisi — pelanggaran memakai SweetAlert error
    tema `swalDark` yang sama dan modal tetap terbuka.
  - Kirim `cloudinit` bila salah satu dari user/password/sshkeys/ipconfig-statis/dns/packages terisi:
    `{ user, password, sshkeys, ipconfig, nameserver: ci_dns_servers, dns_domain: ci_dns_domain, packages: <string gabungan \n seperti sekarang> }`;
    selain itu `undefined` (perilaku lama).
  - Sukses: kosongkan field-field cloud-init di samping `form.name` pada jalur
    sukses yang sudah ada.

- [ ] **Step 3: Typecheck + build**

Run: `cd web && npm run build`
Expected: PASS (build menjalankan vue-tsc lebih dulu).

- [ ] **Step 4: Live verification (Playwright, pola skrip uji sebelumnya di /tmp/opencode/ogpve-shots/)**

1. Rebuild binary (`make build-go` dari root), restart agent+API seperti redeploy biasa.
2. Skrip Python (venv `/tmp/opencode/pw-venv`): login UI → `/vms` → tombol Buat VM →
   tab Jaringan & Cloud-Init → isi user `ubuntu`, sandi `rahasia123`, satu baris
   kunci SSH contoh, mode Statis dengan `10.0.0.5/24` + gw `10.0.0.1`,
   DNS `1.1.1.1` + domain `example.local` → tab Disk pilih ISO Ubuntu →
   tab Umum isi nama `vm-ci-test` → submit → assert popup SweetAlert sukses →
   via API konteks: GET detail VM assert `cloudinit.password`/`dns_domain`/
   `ipconfig` sesuai isian; GET `qemu-args` assert `media=cdrom` tetap ada.
3. Start VM uji via API, tunggu `running`, stop, tunggu `stopped`, DELETE VM uji.
   Screenshot modal tab terisi dan popup sukses simpan ke `/tmp/opencode/ogpve-shots/`.

Expected: semua assert hijau; tidak ada VM/kertas uji tertinggal di DB.

- [ ] **Step 5: Commit + push**

```bash
git add web/src/api/client.ts web/src/views/VMsView.vue
git commit -m "feat: input user, sandi, kunci SSH, jaringan, dan DNS cloud-init di modal Buat VM"
git push origin main
```

---
