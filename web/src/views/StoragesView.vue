<script setup lang="ts">
import { h, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import {
  NAlert,
  NButton,
  NCard,
  NDataTable,
  NEmpty,
  NForm,
  NFormItem,
  NInput,
  NProgress,
  NSpace,
  NTag,
  NText,
  useDialog,
  useMessage,
  type DataTableColumns,
} from 'naive-ui'
import AppLayout from '../layouts/AppLayout.vue'
import { api, uploadContent, type Storage, type StorageFile, type Task } from '../api/client'

const dialog = useDialog()
const message = useMessage()

const storages = ref<Storage[]>([])
const files = ref<StorageFile[]>([])
const selectedId = ref<number | null>(null)
const loading = ref(false)
const uploading = ref(false)
const uploadPct = ref(0)
const uploadLoaded = ref(0)
const uploadTotal = ref(0)
const uploadName = ref('')
let uploadController: AbortController | null = null
const error = ref('')
const fileInput = ref<HTMLInputElement | null>(null)
const importInput = ref<HTMLInputElement | null>(null)
const createForm = reactive({ name: '', path: '' })

const storageColumns: DataTableColumns<Storage> = [
  { title: 'Nama', key: 'name', width: 160 },
  { title: 'Tipe', key: 'type', width: 90 },
  { title: 'Path', key: 'path', ellipsis: { tooltip: true } },
  {
    title: 'Status',
    key: 'enabled',
    width: 100,
    render: (row) =>
      h(NTag, { type: row.enabled ? 'success' : 'default', size: 'small' }, { default: () => (row.enabled ? 'aktif' : 'nonaktif') }),
  },
]

const fileColumns: DataTableColumns<StorageFile> = [
  { title: 'Berkas', key: 'filename', ellipsis: { tooltip: true } },
  {
    title: 'Jenis',
    key: 'kind',
    width: 90,
    render: (row) =>
      h(NTag, { size: 'small', bordered: false, type: row.kind === 'iso' ? 'info' : 'success' }, { default: () => (row.kind === 'iso' ? 'ISO' : 'Import') }),
  },
  {
    title: 'Ukuran',
    key: 'size_bytes',
    width: 120,
    render: (row) => formatSize(row.size_bytes),
  },
  {
    title: 'SHA-256',
    key: 'sha256',
    width: 180,
    ellipsis: { tooltip: true },
    render: (row) => row.sha256,
  },
  {
    title: 'Aksi',
    key: 'actions',
    width: 100,
    render: (row) =>
      h(NButton, { size: 'tiny', type: 'error', onClick: () => confirmDeleteFile(row) }, { default: () => 'Hapus' }),
  },
]

function formatSize(bytes: number): string {
  if (bytes >= 1024 ** 3) return `${(bytes / 1024 ** 3).toFixed(2)} GiB`
  if (bytes >= 1024 ** 2) return `${(bytes / 1024 ** 2).toFixed(1)} MiB`
  return `${bytes} B`
}

async function loadStorages() {
  loading.value = true
  error.value = ''
  try {
    const { storages: list } = await api.listStorages()
    storages.value = list
    if (selectedId.value == null && list.length > 0) {
      selectedId.value = list[0].id
    }
    if (selectedId.value != null) {
      await loadFiles(selectedId.value)
    }
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memuat storage'
  } finally {
    loading.value = false
  }
}

async function loadFiles(storageId: number) {
  try {
    const { files: list } = await api.listContent(storageId)
    files.value = list
  } catch {
    files.value = []
  }
}

async function selectStorage(row: Storage) {
  selectedId.value = row.id
  await loadFiles(row.id)
}

async function createStorage() {
  error.value = ''
  try {
    const created = await api.createStorage(createForm.name.trim(), createForm.path.trim())
    message.success(`Storage ${created.name} dibuat`)
    createForm.name = ''
    createForm.path = ''
    selectedId.value = created.id
    await loadStorages()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal membuat storage'
  }
}

function pickFile(kind: 'iso' | 'import') {
  if (kind === 'iso') fileInput.value?.click()
  else importInput.value?.click()
}

async function onFileChosen(event: Event, kind: 'iso' | 'import') {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || selectedId.value == null) return
  uploading.value = true
  uploadPct.value = 0
  uploadLoaded.value = 0
  uploadTotal.value = file.size
  uploadName.value = file.name
  error.value = ''
  uploadController = new AbortController()
  try {
    await uploadContent(
      selectedId.value,
      file,
      kind,
      (percent, loaded, total) => {
        uploadPct.value = percent
        uploadLoaded.value = loaded
        uploadTotal.value = total
      },
      uploadController.signal,
    )
    uploadPct.value = 100
    message.success(`${file.name} terunggah`)
    await loadFiles(selectedId.value)
    // Beri jeda agar bar 100% sempat terlihat sebelum panel progres hilang.
    await new Promise((r) => setTimeout(r, 600))
  } catch (e) {
    if (e instanceof Error && e.message === 'Upload dibatalkan') {
      message.warning('Upload dibatalkan')
    } else {
      error.value = e instanceof Error ? e.message : 'Upload gagal'
    }
  } finally {
    uploading.value = false
    uploadPct.value = 0
    uploadLoaded.value = 0
    uploadController = null
  }
}

function cancelUpload() {
  uploadController?.abort()
}

// Impor dari URL: antrean task storage.import-url, progres dipantau di sini.
const importUrl = ref('')
const importName = ref('')
const importNameTouched = ref(false)
const importTask = ref<Task | null>(null)
let importTimer: ReturnType<typeof setInterval> | null = null
let importStorageId: number | null = null
let importSubmittedName = ''

function onImportURLInput() {
  if (importNameTouched.value) return
  try {
    const u = new URL(importUrl.value.trim())
    importName.value = u.pathname.split('/').filter(Boolean).pop() ?? ''
  } catch {
    // URL belum lengkap; nama berkas menyusul saat URL valid.
  }
}

function stopImportPolling() {
  if (importTimer) {
    clearInterval(importTimer)
    importTimer = null
  }
}

function startImportPolling(taskId: string) {
  stopImportPolling()
  importTimer = setInterval(async () => {
    try {
      const t = await api.getTask(taskId)
      importTask.value = t
      if (t.status === 'success') {
        stopImportPolling()
        message.success(`Image ${importSubmittedName} terimpor`)
        importUrl.value = ''
        importName.value = ''
        importNameTouched.value = false
        importTask.value = null
        if (importStorageId != null && importStorageId === selectedId.value) await loadFiles(importStorageId)
      } else if (t.status === 'error') {
        stopImportPolling()
        message.error(t.error || 'Import gagal')
        importTask.value = null
      } else if (t.status === 'cancelled') {
        stopImportPolling()
        message.warning('Import dibatalkan')
        importTask.value = null
      }
    } catch {
      // Polling sesaat gagal (mis. jaringan); coba lagi pada interval berikutnya.
    }
  }, 2000)
}

async function submitImportURL() {
  if (selectedId.value == null || !importUrl.value.trim() || !importName.value.trim()) return
  error.value = ''
  try {
    const t = await api.importFromURL(selectedId.value, importUrl.value.trim(), importName.value.trim())
    importStorageId = selectedId.value
    importSubmittedName = importName.value.trim()
    importTask.value = t
    message.success('Import dimulai — progres tampil di sini dan halaman Tasks')
    startImportPolling(t.id)
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Import gagal dimulai'
    message.error(error.value)
  }
}

async function cancelImportURL() {
  if (!importTask.value) return
  try {
    await api.cancelTask(importTask.value.id)
  } catch {
    // Status akhir tetap terbaca lewat polling.
  }
}

onBeforeUnmount(stopImportPolling)

function confirmDeleteFile(row: StorageFile) {
  dialog.warning({
    title: 'Hapus berkas',
    content: `Hapus ${row.filename} dari storage?`,
    positiveText: 'Hapus',
    negativeText: 'Batal',
    onPositiveClick: async () => {
      if (selectedId.value == null) return
      await api.deleteContent(selectedId.value, row.id)
      message.success('Berkas terhapus')
      await loadFiles(selectedId.value)
    },
  })
}

onMounted(() => void loadStorages())
</script>

<style scoped>
.upload-progress {
  margin-bottom: 14px;
  padding: 12px 14px;
  border: 1px solid var(--color-success-border);
  border-radius: var(--radius-md);
  background: var(--color-success-soft);
}
.upload-progress-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 9px;
}
.upload-progress-label {
  font-size: 12px;
  color: var(--color-success-text);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.upload-progress-sub {
  margin-top: 7px;
  font-size: 11px;
  color: var(--color-muted-foreground);
}
</style>

<template>
  <AppLayout>
    <n-alert v-if="error" type="error" :title="error" style="margin-bottom: 16px" />

    <n-card title="Buat storage (dir)" style="margin-bottom: 16px">
      <n-form inline @submit.prevent="createStorage">
        <n-form-item label="Nama">
          <n-input v-model:value="createForm.name" placeholder="local" />
        </n-form-item>
        <n-form-item label="Path absolut">
          <n-input v-model:value="createForm.path" placeholder="/var/lib/ogpve/storage" style="width: 320px" />
        </n-form-item>
        <n-button type="primary" attr-type="submit" :disabled="!createForm.name.trim() || !createForm.path.trim()">
          Buat
        </n-button>
      </n-form>
      <n-text depth="3" style="font-size: 12px">
        Folder iso/import/images/backups/template dibuat otomatis di dalam path tersebut.
      </n-text>
    </n-card>

    <n-card title="Storage pool" style="margin-bottom: 16px">
      <n-data-table
        :columns="storageColumns"
        :data="storages"
        :row-key="(row: Storage) => row.id"
        :loading="loading"
        :row-props="(row: Storage) => ({ style: 'cursor: pointer', onClick: () => selectStorage(row) })"
        size="small"
      />
      <n-empty v-if="!loading && storages.length === 0" description="Belum ada storage — buat satu di atas" style="padding: 24px 0" />
    </n-card>

    <n-card v-if="selectedId != null" title="Konten storage terpilih">
      <template #header-extra>
        <n-space>
          <input ref="fileInput" type="file" accept=".iso" style="display: none" @change="(e) => onFileChosen(e, 'iso')" />
          <input ref="importInput" type="file" accept=".qcow2,.raw,.img" style="display: none" @change="(e) => onFileChosen(e, 'import')" />
          <n-button size="small" type="primary" :loading="uploading" :disabled="uploading" @click="() => pickFile('iso')">
            {{ uploading ? `Mengunggah… ${uploadPct}%` : 'Upload ISO' }}
          </n-button>
          <n-button size="small" :loading="uploading" :disabled="uploading" @click="() => pickFile('import')">
            Impor image
          </n-button>
          <n-button size="small" @click="() => selectedId != null && loadFiles(selectedId)">Muat ulang</n-button>
        </n-space>
      </template>
      <n-form inline style="margin-bottom: 12px" @submit.prevent="submitImportURL">
        <n-form-item label="URL cloud image">
          <n-input
            v-model:value="importUrl"
            placeholder="https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-amd64.img"
            style="width: 420px"
            :disabled="importTask != null"
            @input="onImportURLInput"
          />
        </n-form-item>
        <n-form-item label="Nama berkas">
          <n-input
            v-model:value="importName"
            placeholder="noble-server-cloudimg-amd64.img"
            style="width: 260px"
            :disabled="importTask != null"
            @input="importNameTouched = true"
          />
        </n-form-item>
        <n-button
          type="primary"
          attr-type="submit"
          size="small"
          :disabled="!importUrl.trim() || !importName.trim() || importTask != null"
        >
          Impor dari URL
        </n-button>
      </n-form>
      <div v-if="importTask" class="upload-progress" role="status" aria-live="polite">
        <div class="upload-progress-head">
          <span class="mono upload-progress-label">Mengimpor dari URL… {{ importTask.progress_pct }}%</span>
          <n-button size="tiny" type="error" @click="cancelImportURL">Batalkan</n-button>
        </div>
        <n-progress :percentage="importTask.progress_pct" :height="10" />
      </div>
      <div v-if="uploading" class="upload-progress" role="status" aria-live="polite">
        <div class="upload-progress-head">
          <span class="mono upload-progress-label">Mengunggah {{ uploadName }} ({{ uploadPct }}%)</span>
          <n-button size="tiny" type="error" @click="cancelUpload">Batalkan</n-button>
        </div>
        <n-progress :percentage="uploadPct" :height="10" />
        <div class="upload-progress-sub mono">
          {{ formatSize(uploadLoaded) }} / {{ formatSize(uploadTotal) }} terkirim
        </div>
      </div>
      <n-data-table :columns="fileColumns" :data="files" :row-key="(row: StorageFile) => row.id" size="small" />
      <n-empty v-if="files.length === 0" description="Belum ada berkas terunggah di storage ini" style="padding: 24px 0" />
    </n-card>
  </AppLayout>
</template>
