# Create Container — Modal Bertab Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Form "Buat Container" berubah dari kartu inline menjadi modal bertab persis pola "Buat VM" — satu file, nol perubahan backend.

**Architecture:** `web/src/views/ContainersView.vue`: kartu inline (baris 353-396) diganti `.page-toolbar` + tombol pembuka; modal `n-modal preset="card"` dengan `n-tabs` dua tab dinamis (Umum + tab runtime aktif LXC/Docker); validasi & reset meniru `VMsView.vue` (referensi implementasi: toolbar 1176-1188, modal 1190-1334, `swalDark` 348-355, CSS `.vm-form-grid` 1615-1631).

**Tech Stack:** Vue 3 `<script setup>` + TypeScript, Naive UI (NModal/NTabs/NTabPane), sweetalert2 (sudah di deps), vue-tsc + vite (verifikasi).

**Spec:** docs/superpowers/specs/2026-12-20-container-create-modal-design.md

## Global Constraints

- SATU file diubah: `web/src/views/ContainersView.vue`. CSS `swal-on-top` sudah global (`web/src/style.css:348`) — tidak disentuh.
- Konstruksi payload `api.createContainer(...)` di dalam `createContainer()` TIDAK berubah satu byte pun.
- Gating Docker dipertahankan: `runtimeOptions` (opsi Docker disabled saat `!dockerAvailable`) tidak boleh disentuh.
- Salinan UI bahasa Indonesia; pola meniru `VMsView.vue` (referensi baris di atas).
- Tidak ada dependensi baru; tidak ada test runner frontend di repo ini — verifikasi = `cd web && npm run build` (vue-tsc --noEmit + vite build) exit 0 + checklist manual (preseden milestone docker-containers Task 7).
- Nilai `form.runtime` hanya `'lxc'` | `'docker'` (lihat `runtimeOptions`).

## Review Focus

1. **Docker tidak terdeteksi di node** → opsi Docker harus tetap disabled (regresi gating existing). Pin: Step 1 melarang sentuhan `runtimeOptions` + checklist item 2.
2. **Ganti Runtime di tab Umum** → tab aktif harus otomatis mengikuti (harapan desain). Pin: `watch` Step 1 + checklist item 3.
3. **Submit ganda / menutup modal saat proses berjalan** → guard `creating` (loading tombol, mask/closable terkunci). Pin: Step 3 struktur verbatim pola VM + checklist item 4.
4. **Field teks basi saat modal dibuka lagi** setelah sukses → reset list eksplisit. Pin: Step 1 reset + checklist item 5.
5. **Docker tanpa image** → tombol Buat disabled DAN bila dipaksa submit, pesan Swal menyebut "tab Docker". Pin: Step 1 kondisi disabled + teks pesan persis + checklist item 6.

---

### Task 1: Modal bertab Buat Container

**Files:**
- Modify: `web/src/views/ContainersView.vue`

**Interfaces:**
- Consumes: `form` (reactive existing — semua field dipakai apa adanya), `api.createContainer(payload)` (unchanged), `runtimeOptions`/`distroOptions`/`restartPolicyOptions`/`storages`/`dockerAvailable`/`dockerVersion`/`loadAll`/`loading`/`containers`/`error` (existing), `AppIcon` (`../components/AppIcon.vue`, ikon `plus` & `refresh` — sudah dipakai VMsView).
- Produces: `showCreateModal: Ref<boolean>`, `creating: Ref<boolean>`, `activeTab: Ref<'umum'|'lxc'|'docker'>`, `openCreate(): void`, `swalDark` (konstanta lokal). Tidak ada task berikutnya.

- [ ] **Step 1: Bagian `<script setup>` — impor, refs, watch, guard, reset**

Di `ContainersView.vue`:
1. Tambah ke impor `vue`: `watch`. Tambah ke impor `naive-ui`: `NModal`, `NTabPane`, `NTabs` (pertahankan urutan alfabet). Tambah impor: `import Swal from 'sweetalert2'` dan `import AppIcon from '../components/AppIcon.vue'`.
2. Tambah konstanta `swalDark` — salin PERSIS dari `VMsView.vue:349-355` (termasuk `customClass: { container: 'swal-on-top' }`; CSS-nya global di `style.css:348`).
3. Tambah refs: `const showCreateModal = ref(false)`, `const creating = ref(false)`, `const activeTab = ref<'umum' | 'lxc' | 'docker'>('umum')`.
4. Tambah `watch(() => form.runtime, (rt) => { activeTab.value = rt })`.
5. Tambah `function openCreate() { activeTab.value = 'umum'; showCreateModal.value = true }`.
6. Ubah `createContainer()`: di paling atas `if (creating.value) return`; lalu validasi docker: `if (form.runtime === 'docker' && !form.docker_image.trim())` → `await Swal.fire({ ...swalDark, icon: 'error', title: 'Image belum diisi', text: 'Isi image pada tab Docker.', confirmButtonText: 'Mengerti' })` lalu `return`; set `creating.value = true` sebelum try, `creating.value = false` di `finally`; pada jalur SUKSES tambahan: `showCreateModal.value = false` dan reset field teks: `form.name = ''; form.docker_image = ''; form.docker_command = ''; form.docker_env = ''; form.docker_ports = ''; form.release = ''; form.bridge = ''` (input-number/select/switch biarkan — nilai awal tetap). Konstruksi payload & pesan `message.success` existing TIDAK berubah.

- [ ] **Step 2: Template — kartu inline → toolbar**

Hapus blok `<n-card title="Buat Container">…</n-card>` (baris 353-396). Di posisinya, sisipkan toolbar meniru `VMsView.vue:1176-1188`:

```html
<div class="page-toolbar">
  <span class="toolbar-note">{{ containers.length }} container terdaftar</span>
  <n-space>
    <n-button size="small" :loading="loading" @click="loadAll">
      <template #icon><AppIcon name="refresh" :size="15" /></template>
      Muat ulang
    </n-button>
    <n-button size="small" type="primary" @click="openCreate">
      <template #icon><AppIcon name="plus" :size="15" /></template>
      Buat Container
    </n-button>
  </n-space>
</div>
```

- [ ] **Step 3: Template — modal bertab**

Sisipkan segera setelah toolbar (pola struktural verbatim `VMsView.vue:1190-1334`; semua `v-model` memakai field `form` yang SUDAH ada; semua opsi memakai konstanta yang SUDAH ada):

- `<n-modal v-model:show="showCreateModal" preset="card" title="Buat Container" :style="{ width: 'min(720px, calc(100vw - 2rem))' }" :mask-closable="!creating" :closable="!creating">`
- Di dalamnya `<n-form label-placement="top">` + `<n-tabs v-model:value="activeTab" type="line" animated>`:
  - `<n-tab-pane name="umum" tab="Umum">` → `<div class="ct-form-grid">`: Nama (`span-2`, placeholder `ct-alpine-1`), Runtime (`runtimeOptions`, lebar 100%), CPU core (`form.cores`, 1–64), RAM MB (`form.memory_mb`, min 0, step 256) — masing-masing `style="width: 100%"` seperti pola VM.
  - `<n-tab-pane v-if="form.runtime === 'lxc'" name="lxc" tab="LXC">` → grid: Distro (`distroOptions`), Rilis (placeholder `(default distro)`), Storage rootfs (`storages` select, clearable, placeholder `lokasi bawaan LXC`), Bridge (placeholder `(kosong = tanpa jaringan)`), Unprivileged (`form.unprivileged` switch). Di bawah grid: teks catatan LXC existing (unduh template images.linuxcontainers.org + ADR-0001) dipindah apa adanya sebagai `n-text depth="3"`.
  - `<n-tab-pane v-if="form.runtime === 'docker'" name="docker" tab="Docker">` → grid: Image (`span-2`, placeholder `busybox:latest`), Command (placeholder JSON array), Restart (`restartPolicyOptions`), Env (textarea 2 baris), Ports (textarea 2 baris). Di bawah grid: teks catatan Docker existing dipindah apa adanya.
- Footer (`<template #footer>` + `<n-space justify="end">`): `Batal` (`:disabled="creating"`, tutup modal) + `Buat Container` (primary, `:loading="creating"`, `:disabled="!form.name.trim() || (form.runtime === 'docker' && !form.docker_image.trim())"`, `@click="createContainer"`).

- [ ] **Step 4: `<style scoped>` baru di akhir file**

`ContainersView.vue` belum punya blok style — tambahkan di akhir file: `.page-toolbar` + `.toolbar-note` salinan persis `VMsView.vue:1605-1615` (plus aturan lanjutan toolbar bila ada), dan rule grid `VMsView.vue:1615-1631` (`.vm-form-grid` base + `.span-2` + media 560px) disalin dengan nama `.ct-form-grid` / `.ct-form-grid .span-2`.

- [ ] **Step 5: Verifikasi build**

Run: `cd web && npm run build`
Expected: `vue-tsc --noEmit` bersih + `✓ built` (exit 0). Gagal typecheck → perbaiki impor/nama ref sesuai Step 1.

- [ ] **Step 6: Checklist manual (tanpa test runner frontend — preseden docker-containers Task 7)**

Di browser owner (`http://127.0.0.1:8080/`, halaman Containers):
1. Toolbar tampil: "N container terdaftar" + Muat ulang + Buat Container; kartu inline hilang.
2. Buka modal → tab Umum; opsi Docker disabled berlabel "Docker (tidak terdeteksi di node)" bila daemon tidak ada.
3. Ganti Runtime → Docker: tab aktif otomatis pindah ke "Docker" (dan sebaliknya ke "LXC").
4. Tombol Buat: loading + modal tak bisa ditutup (mask/X) selama submit berjalan.
5. Sukses → modal tertutup; buka lagi → field teks kosong (nama/image/command/env/ports/rilis/bridge).
6. Docker tanpa image → tombol disabled; pesan validasi menyebut "tab Docker".

- [ ] **Step 7: Commit**

```bash
git add web/src/views/ContainersView.vue
git commit -m "feat: create container — modal bertab mengikuti pola Buat VM"
```
