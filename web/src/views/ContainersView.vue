<script setup lang="ts">
import { h, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  NAlert,
  NButton,
  NCard,
  NDataTable,
  NDescriptions,
  NDescriptionsItem,
  NEmpty,
  NForm,
  NFormItem,
  NInput,
  NInputNumber,
  NSelect,
  NSpace,
  NSwitch,
  NTag,
  NText,
  useDialog,
  useMessage,
  type DataTableColumns,
} from 'naive-ui'
import AppLayout from '../layouts/AppLayout.vue'
import { api, type Container, type CTSnapshot, type Storage } from '../api/client'

const dialog = useDialog()
const message = useMessage()
const router = useRouter()

const containers = ref<Container[]>([])
const storages = ref<Storage[]>([])
const selected = ref<Container | null>(null)
const ctSnaps = ref<CTSnapshot[]>([])
const snapForm = reactive({ name: '', description: '' })
const cloneOpen = ref(false)
const cloneForm = reactive({ name: '', storage_id: null as number | null })
const loading = ref(false)
const error = ref('')

const form = reactive({
  name: '',
  distro: 'ubuntu',
  release: '',
  cores: 1,
  memory_mb: 512,
  storage_id: null as number | null,
  bridge: '',
  unprivileged: true,
})

const distroOptions = [
  { label: 'Ubuntu', value: 'ubuntu' },
  { label: 'Debian', value: 'debian' },
  { label: 'Alpine', value: 'alpine' },
]

const columns: DataTableColumns<Container> = [
  { title: 'CTID', key: 'ctid', width: 80 },
  { title: 'Nama', key: 'name' },
  {
    title: 'Distro',
    key: 'distro',
    width: 130,
    render: (row) => `${row.distro}${row.release ? ' ' + row.release : ''}`,
  },
  {
    title: 'Status',
    key: 'status',
    width: 110,
    render: (row) =>
      h(NTag, { size: 'small', type: row.status === 'running' ? 'success' : row.status === 'frozen' ? 'warning' : 'default' }, { default: () => row.status }),
  },
  { title: 'CPU', key: 'cores', width: 70 },
  { title: 'RAM (MB)', key: 'memory_mb', width: 110 },
  { title: 'Mode', key: 'unprivileged', width: 130, render: (row) => (row.unprivileged ? 'unprivileged' : 'privileged') },
]

async function loadAll() {
  loading.value = true
  error.value = ''
  try {
    const [ctRes, stRes] = await Promise.all([api.listContainers(), api.listStorages()])
    containers.value = ctRes.containers
    storages.value = stRes.storages
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memuat data'
  } finally {
    loading.value = false
  }
}

async function selectContainer(row: Container) {
  error.value = ''
  try {
    selected.value = await api.getContainer(row.ctid)
    cloneOpen.value = false
    try {
      const { snapshots } = await api.listCTSnapshots(row.ctid)
      ctSnaps.value = snapshots
    } catch {
      ctSnaps.value = []
    }
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memuat detail container'
  }
}

async function refreshSnapshots() {
  if (!selected.value) return
  const { snapshots } = await api.listCTSnapshots(selected.value.ctid)
  ctSnaps.value = snapshots
}

async function createCTSnapshot() {
  if (!selected.value) return
  error.value = ''
  try {
    const task = await api.createCTSnapshot(
      selected.value.ctid,
      snapForm.name.trim(),
      snapForm.description.trim() || undefined,
    )
    message.success(`Snapshot diantrekan (${task.type}) — muat ulang daftar setelah selesai`)
    snapForm.name = ''
    snapForm.description = ''
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal membuat snapshot'
  }
}

function confirmRollbackSnap(row: CTSnapshot) {
  if (!selected.value) return
  const ctid = selected.value.ctid
  dialog.warning({
    title: 'Rollback snapshot',
    content: `Kembalikan rootfs container ${ctid} ke snapshot "${row.name}"? Perubahan sesudah snapshot akan hilang.`,
    positiveText: 'Rollback',
    negativeText: 'Batal',
    onPositiveClick: async () => {
      const task = await api.rollbackCTSnapshot(ctid, row.name)
      message.success(`Rollback diantrekan (${task.type})`)
    },
  })
}

function confirmDeleteSnap(row: CTSnapshot) {
  if (!selected.value) return
  const ctid = selected.value.ctid
  dialog.warning({
    title: 'Hapus snapshot',
    content: `Hapus snapshot "${row.name}" dari container ${ctid}?`,
    positiveText: 'Hapus',
    negativeText: 'Batal',
    onPositiveClick: async () => {
      const task = await api.deleteCTSnapshot(ctid, row.name)
      message.success(`Penghapusan snapshot diantrekan (${task.type})`)
      window.setTimeout(() => void refreshSnapshots(), 1500)
    },
  })
}

const snapColumns: DataTableColumns<CTSnapshot> = [
  { title: 'Nama', key: 'name', width: 180 },
  { title: 'Snap LXC', key: 'lxc_name', width: 100 },
  { title: 'Deskripsi', key: 'description', ellipsis: { tooltip: true } },
  { title: 'Dibuat', key: 'created_at', width: 180 },
  {
    title: 'Aksi',
    key: 'actions',
    width: 170,
    render: (row) =>
      h(NSpace, null, {
        default: () => [
          h(
            NButton,
            {
              size: 'tiny',
              disabled: selected.value?.status !== 'stopped',
              onClick: () => confirmRollbackSnap(row),
            },
            { default: () => 'Rollback' },
          ),
          h(NButton, { size: 'tiny', type: 'error', onClick: () => confirmDeleteSnap(row) }, { default: () => 'Hapus' }),
        ],
      }),
  },
]

async function cloneContainer() {
  if (!selected.value) return
  error.value = ''
  try {
    const task = await api.cloneContainer(
      selected.value.ctid,
      cloneForm.name.trim(),
      cloneForm.storage_id ?? undefined,
    )
    message.success(`Clone diantrekan (${task.type}) — muat ulang daftar setelah selesai`)
    cloneOpen.value = false
    cloneForm.name = ''
    window.setTimeout(() => void loadAll(), 2500)
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal meng-clone container'
  }
}

async function createContainer() {
  error.value = ''
  try {
    const task = await api.createContainer({
      name: form.name.trim(),
      distro: form.distro,
      release: form.release.trim() || undefined,
      cores: form.cores,
      memory_mb: form.memory_mb,
      storage_id: form.storage_id,
      bridge: form.bridge.trim() || undefined,
      unprivileged: form.unprivileged,
    })
    message.success(`Pembuatan container diantrekan (${task.type}) — pantau di Tasks lalu muat ulang`)
    form.name = ''
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal membuat container'
  }
}

type CTAction = 'start' | 'stop' | 'shutdown' | 'freeze' | 'unfreeze'

function confirmAction(action: CTAction, label: string) {
  if (!selected.value) return
  const ctid = selected.value.ctid
  const run = async () => {
    try {
      const task = await api.containerAction(ctid, action)
      message.success(`Aksi ${label} diantrekan (${task.type})`)
      window.setTimeout(() => void selectContainer({ ctid } as Container), 1500)
    } catch (e) {
      error.value = e instanceof Error ? e.message : 'Gagal menjalankan aksi'
    }
  }
  if (action === 'start' || action === 'unfreeze') {
    void run()
    return
  }
  dialog.warning({
    title: label,
    content: `Jalankan aksi ${label.toLowerCase()} pada container ${ctid}?`,
    positiveText: 'Jalankan',
    negativeText: 'Batal',
    onPositiveClick: run,
  })
}

function confirmDestroy() {
  if (!selected.value) return
  const target = selected.value
  dialog.warning({
    title: 'Hapus container',
    content: `Hancurkan container ${target.ctid} (${target.name}) beserta rootfs-nya? (container berjalan akan dihentikan dulu)`,
    positiveText: 'Hapus',
    negativeText: 'Batal',
    onPositiveClick: async () => {
      try {
        await api.destroyContainer(target.ctid)
        message.success('Penghancuran container diantrekan')
        selected.value = null
        window.setTimeout(() => void loadAll(), 2000)
      } catch (e) {
        error.value = e instanceof Error ? e.message : 'Gagal menghancurkan container'
      }
    },
  })
}

onMounted(() => void loadAll())
</script>

<template>
  <AppLayout>
    <n-alert v-if="error" type="error" :title="error" style="margin-bottom: 16px" />

    <n-card title="Buat Container (LXC)" style="margin-bottom: 16px">
      <n-form inline @submit.prevent="createContainer">
        <n-form-item label="Nama"><n-input v-model:value="form.name" placeholder="ct-alpine-1" /></n-form-item>
        <n-form-item label="Distro"><n-select v-model:value="form.distro" :options="distroOptions" style="width: 130px" /></n-form-item>
        <n-form-item label="Rilis">
          <n-input v-model:value="form.release" placeholder="(default distro)" style="width: 140px" />
        </n-form-item>
        <n-form-item label="CPU"><n-input-number v-model:value="form.cores" :min="1" :max="64" style="width: 90px" /></n-form-item>
        <n-form-item label="RAM MB"><n-input-number v-model:value="form.memory_mb" :min="0" :step="256" style="width: 120px" /></n-form-item>
        <n-form-item label="Storage rootfs">
          <n-select
            v-model:value="form.storage_id"
            :options="storages.map((s) => ({ label: `${s.name} (${s.path})`, value: s.id }))"
            clearable
            placeholder="lokasi bawaan LXC"
            style="width: 230px"
          />
        </n-form-item>
        <n-form-item label="Bridge"><n-input v-model:value="form.bridge" placeholder="(kosong = tanpa jaringan)" style="width: 150px" /></n-form-item>
        <n-form-item label="Unprivileged"><n-switch v-model:value="form.unprivileged" /></n-form-item>
        <n-button type="primary" attr-type="submit" :disabled="!form.name.trim()">Buat Container</n-button>
      </n-form>
      <n-text depth="3" style="font-size: 12px">
        Pembuatan mengunduh image template distro dari images.linuxcontainers.org lalu mengaturnya sebagai task.
        Unprivileged adalah mode default yang aman (ADR-0001).
      </n-text>
    </n-card>

    <n-card title="Containers" style="margin-bottom: 16px">
      <n-data-table
        :columns="columns"
        :data="containers"
        :row-key="(row: Container) => row.ctid"
        :loading="loading"
        :row-props="(row: Container) => ({ style: 'cursor: pointer', onClick: () => selectContainer(row) })"
        size="small"
      />
      <n-empty v-if="!loading && containers.length === 0" description="Belum ada container" style="padding: 24px 0" />
    </n-card>

    <n-card v-if="selected" :title="`CT ${selected.ctid} — ${selected.name}`">
      <template #header-extra>
        <n-space>
          <n-button size="small" type="primary" :disabled="selected.status !== 'stopped'" @click="confirmAction('start', 'Start')">Start</n-button>
          <n-button size="small" :disabled="selected.status !== 'running'" @click="router.push(`/containers/${selected.ctid}/console`)">Console</n-button>
          <n-button size="small" :disabled="selected.status !== 'running'" @click="confirmAction('shutdown', 'Shutdown')">Shutdown</n-button>
          <n-button size="small" :disabled="selected.status !== 'running'" @click="confirmAction('freeze', 'Freeze')">Freeze</n-button>
          <n-button size="small" :disabled="selected.status !== 'frozen'" @click="confirmAction('unfreeze', 'Unfreeze')">Unfreeze</n-button>
          <n-button size="small" type="warning" :disabled="selected.status === 'stopped'" @click="confirmAction('stop', 'Stop paksa')">Stop</n-button>
          <n-button size="small" :disabled="selected.status !== 'stopped'" @click="cloneOpen = !cloneOpen">Clone</n-button>
          <n-button size="small" type="error" @click="confirmDestroy">Hapus</n-button>
        </n-space>
      </template>
      <n-descriptions :column="3" size="small">
        <n-descriptions-item label="Status">{{ selected.status }}</n-descriptions-item>
        <n-descriptions-item label="Distro">{{ selected.distro }} {{ selected.release }} ({{ selected.arch }})</n-descriptions-item>
        <n-descriptions-item label="Mode">{{ selected.unprivileged ? 'unprivileged' : 'privileged' }}</n-descriptions-item>
        <n-descriptions-item label="CPU / RAM">{{ selected.cores }} core · {{ selected.memory_mb || '∞' }} MB</n-descriptions-item>
        <n-descriptions-item label="Bridge">{{ selected.bridge || '-' }}</n-descriptions-item>
        <n-descriptions-item label="Storage">{{ selected.storage_id ?? '-' }}</n-descriptions-item>
      </n-descriptions>
      <n-form v-if="cloneOpen" inline style="margin-top: 16px" @submit.prevent="cloneContainer">
        <n-form-item label="Nama clone"><n-input v-model:value="cloneForm.name" placeholder="ct-clone-1" /></n-form-item>
        <n-form-item label="Storage tujuan">
          <n-select
            v-model:value="cloneForm.storage_id"
            :options="storages.map((s) => ({ label: `${s.name} (${s.path})`, value: s.id }))"
            clearable
            placeholder="storage asal"
            style="width: 230px"
          />
        </n-form-item>
        <n-button type="primary" attr-type="submit" :disabled="!cloneForm.name.trim()">Jalankan Clone</n-button>
        <n-button @click="cloneOpen = false">Batal</n-button>
      </n-form>
    </n-card>

    <n-card v-if="selected" title="Snapshot Container" style="margin-top: 16px">
      <template #header-extra>
        <n-button size="small" @click="refreshSnapshots">Muat ulang</n-button>
      </template>
      <n-form inline style="margin-bottom: 12px" @submit.prevent="createCTSnapshot">
        <n-form-item label="Nama"><n-input v-model:value="snapForm.name" placeholder="sebelum-upgrade" /></n-form-item>
        <n-form-item label="Deskripsi"><n-input v-model:value="snapForm.description" placeholder="(opsional)" /></n-form-item>
        <n-button type="primary" attr-type="submit" :disabled="!snapForm.name.trim() || selected.status !== 'stopped'">
          Buat Snapshot
        </n-button>
      </n-form>
      <n-data-table :columns="snapColumns" :data="ctSnaps" :row-key="(row: CTSnapshot) => row.id" size="small" />
      <n-empty v-if="ctSnaps.length === 0" description="Belum ada snapshot untuk container ini" style="padding: 20px 0" />
      <n-text depth="3" style="display: block; margin-top: 10px; font-size: 12px">
        Snapshot container v1 hanya saat container stopped (salinan penuh rootfs via lxc-snapshot).
        Rollback in-place memulihkan rootfs; snapshot LXC lain bisa ikut hilang — daftar di atas diselaraskan otomatis sesudah rollback.
      </n-text>
    </n-card>
  </AppLayout>
</template>
