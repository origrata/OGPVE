<script setup lang="ts">
import { h, onMounted, reactive, ref } from 'vue'
import {
  NAlert,
  NButton,
  NCard,
  NDataTable,
  NEmpty,
  NForm,
  NFormItem,
  NInput,
  NSpace,
  NTag,
  NText,
  useDialog,
  useMessage,
  type DataTableColumns,
} from 'naive-ui'
import AppLayout from '../layouts/AppLayout.vue'
import { api, uploadISO, type Storage, type StorageFile } from '../api/client'

const dialog = useDialog()
const message = useMessage()

const storages = ref<Storage[]>([])
const files = ref<StorageFile[]>([])
const selectedId = ref<number | null>(null)
const loading = ref(false)
const uploading = ref(false)
const error = ref('')
const fileInput = ref<HTMLInputElement | null>(null)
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

function pickFile() {
  fileInput.value?.click()
}

async function onFileChosen(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || selectedId.value == null) return
  uploading.value = true
  error.value = ''
  try {
    await uploadISO(selectedId.value, file)
    message.success(`${file.name} terunggah`)
    await loadFiles(selectedId.value)
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Upload gagal'
  } finally {
    uploading.value = false
  }
}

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

    <n-card v-if="selectedId != null" title="Konten ISO storage terpilih">
      <template #header-extra>
        <n-space>
          <input ref="fileInput" type="file" accept=".iso" style="display: none" @change="onFileChosen" />
          <n-button size="small" type="primary" :loading="uploading" :disabled="uploading" @click="pickFile">
            {{ uploading ? 'Mengunggah…' : 'Upload ISO' }}
          </n-button>
          <n-button size="small" @click="() => selectedId != null && loadFiles(selectedId)">Muat ulang</n-button>
        </n-space>
      </template>
      <n-data-table :columns="fileColumns" :data="files" :row-key="(row: StorageFile) => row.id" size="small" />
      <n-empty v-if="files.length === 0" description="Belum ada ISO terunggah di storage ini" style="padding: 24px 0" />
    </n-card>
  </AppLayout>
</template>
