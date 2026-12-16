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
import { api, type Container, type Storage } from '../api/client'

const dialog = useDialog()
const message = useMessage()
const router = useRouter()

const containers = ref<Container[]>([])
const storages = ref<Storage[]>([])
const selected = ref<Container | null>(null)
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
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memuat detail container'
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
    </n-card>
  </AppLayout>
</template>
