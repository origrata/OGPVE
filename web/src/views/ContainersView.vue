<script setup lang="ts">
import { computed, h, onMounted, reactive, ref, watch } from 'vue'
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
  NModal,
  NSelect,
  NSpace,
  NSwitch,
  NTabPane,
  NTabs,
  NTag,
  NText,
  useDialog,
  useMessage,
  type DataTableColumns,
} from 'naive-ui'
import Swal from 'sweetalert2'
import AppIcon from '../components/AppIcon.vue'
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
  runtime: 'lxc',
  distro: 'ubuntu',
  release: '',
  cores: 1,
  memory_mb: 512,
  storage_id: null as number | null,
  bridge: '',
  unprivileged: true,
  docker_image: '',
  docker_command: '',
  docker_env: '',
  docker_ports: '',
  docker_restart: 'no',
  docker_volumes: '',
})

// Tema gelap SweetAlert2 selaras panel; container diangkat di atas modal Naive (pola Buat VM).
const swalDark = {
  background: '#111E36',
  color: '#F8FAFC',
  confirmButtonColor: '#2DD4BF',
  cancelButtonColor: '#2E4A75',
  customClass: { container: 'swal-on-top' },
} as const

const showCreateModal = ref(false)
const creating = ref(false)
const activeTab = ref<string>('umum')

watch(
  () => form.runtime,
  (rt) => {
    activeTab.value = rt
  },
)

function openCreate() {
  activeTab.value = 'umum'
  showCreateModal.value = true
}

const dockerAvailable = ref(false)
const dockerVersion = ref('')

const runtimeOptions = computed(() => [
  { label: 'LXC', value: 'lxc' },
  { label: dockerAvailable.value ? `Docker (${dockerVersion.value || 'terdeteksi'})` : 'Docker (tidak terdeteksi di node)', value: 'docker', disabled: !dockerAvailable.value },
])

const restartPolicyOptions = [
  { label: 'no (tidak restart otomatis)', value: 'no' },
  { label: 'always', value: 'always' },
  { label: 'unless-stopped', value: 'unless-stopped' },
  { label: 'on-failure', value: 'on-failure' },
]

const distroOptions = [
  { label: 'Ubuntu', value: 'ubuntu' },
  { label: 'Debian', value: 'debian' },
  { label: 'Alpine', value: 'alpine' },
]

const columns: DataTableColumns<Container> = [
  { title: 'CTID', key: 'ctid', width: 80 },
  { title: 'Nama', key: 'name' },
  {
    title: 'Runtime',
    key: 'runtime',
    width: 100,
    render: (row) =>
      h(NTag, { size: 'small', type: row.runtime === 'docker' ? 'info' : 'default' }, { default: () => (row.runtime === 'docker' ? 'Docker' : 'LXC') }),
  },
  {
    title: 'Distro',
    key: 'distro',
    width: 160,
    render: (row) => (row.runtime === 'docker' ? row.docker_image || '-' : `${row.distro}${row.release ? ' ' + row.release : ''}`),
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
    try {
      const { nodes } = await api.listNodes()
      const info = nodes[0]?.info_json ? JSON.parse(nodes[0].info_json) : null
      dockerAvailable.value = !!info?.docker_available
      dockerVersion.value = info?.docker_version ?? ''
    } catch {
      dockerAvailable.value = false
    }
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memuat data'
  } finally {
    loading.value = false
  }
}

async function selectContainer(row: Container) {
  error.value = ''
  logsText.value = ''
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

const logsText = ref('')
const logsLoading = ref(false)

async function loadLogs() {
  if (!selected.value) return
  logsLoading.value = true
  try {
    const { logs } = await api.containerLogs(selected.value.ctid)
    logsText.value = logs || '(log kosong)'
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memuat log container'
  } finally {
    logsLoading.value = false
  }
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
  if (creating.value) return
  if (form.runtime === 'docker' && !form.docker_image.trim()) {
    await Swal.fire({
      ...swalDark,
      icon: 'error',
      title: 'Image belum diisi',
      text: 'Isi image pada tab Docker.',
      confirmButtonText: 'Mengerti',
    })
    return
  }
  error.value = ''
  creating.value = true
  try {
    const base = {
      name: form.name.trim(),
      cores: form.cores,
      memory_mb: form.memory_mb,
    }
    const task =
      form.runtime === 'docker'
        ? await api.createContainer({
            ...base,
            distro: form.distro,
            unprivileged: form.unprivileged,
            runtime: 'docker',
            docker_image: form.docker_image.trim(),
            docker_command: form.docker_command.trim() || undefined,
            docker_env: form.docker_env.trim() || undefined,
            docker_ports: form.docker_ports.trim() || undefined,
            docker_restart: form.docker_restart,
            docker_volumes: form.docker_volumes.trim() || undefined,
          })
        : await api.createContainer({
            ...base,
            distro: form.distro,
            release: form.release.trim() || undefined,
            storage_id: form.storage_id,
            bridge: form.bridge.trim() || undefined,
            unprivileged: form.unprivileged,
          })
    message.success(`Pembuatan container diantrekan (${task.type}) — pantau di Tasks lalu muat ulang`)
    showCreateModal.value = false
    form.name = ''
    form.docker_image = ''
    form.docker_command = ''
    form.docker_env = ''
    form.docker_ports = ''
    form.docker_volumes = ''
    form.release = ''
    form.bridge = ''
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal membuat container'
    // Error API di atas modal (pola Buat VM) — n-alert halaman tersembunyi mask.
    await Swal.fire({
      ...swalDark,
      icon: 'error',
      title: 'Gagal membuat container',
      text: error.value,
      confirmButtonText: 'Coba lagi',
    })
  } finally {
    creating.value = false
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

    <n-modal
      v-model:show="showCreateModal"
      preset="card"
      title="Buat Container"
      :style="{ width: 'min(720px, calc(100vw - 2rem))' }"
      :mask-closable="!creating"
      :closable="!creating"
    >
      <n-form label-placement="top">
        <n-tabs v-model:value="activeTab" type="line" animated>
          <n-tab-pane name="umum" tab="Umum">
            <div class="ct-form-grid">
              <n-form-item label="Nama" class="span-2">
                <n-input v-model:value="form.name" placeholder="ct-alpine-1" />
              </n-form-item>
              <n-form-item label="Runtime">
                <n-select v-model:value="form.runtime" :options="runtimeOptions" style="width: 100%" />
              </n-form-item>
              <n-form-item label="CPU (core)">
                <n-input-number v-model:value="form.cores" :min="1" :max="64" style="width: 100%" />
              </n-form-item>
              <n-form-item label="RAM (MB)">
                <n-input-number v-model:value="form.memory_mb" :min="0" :step="256" style="width: 100%" />
              </n-form-item>
            </div>
          </n-tab-pane>
          <n-tab-pane v-if="form.runtime === 'lxc'" name="lxc" tab="LXC">
            <div class="ct-form-grid">
              <n-form-item label="Distro">
                <n-select v-model:value="form.distro" :options="distroOptions" style="width: 100%" />
              </n-form-item>
              <n-form-item label="Rilis">
                <n-input v-model:value="form.release" placeholder="(default distro)" style="width: 100%" />
              </n-form-item>
              <n-form-item label="Storage rootfs" class="span-2">
                <n-select
                  v-model:value="form.storage_id"
                  :options="storages.map((s) => ({ label: `${s.name} (${s.path})`, value: s.id }))"
                  clearable
                  placeholder="lokasi bawaan LXC"
                  style="width: 100%"
                />
              </n-form-item>
              <n-form-item label="Bridge">
                <n-input v-model:value="form.bridge" placeholder="(kosong = tanpa jaringan)" style="width: 100%" />
              </n-form-item>
              <n-form-item label="Unprivileged">
                <n-switch v-model:value="form.unprivileged" />
              </n-form-item>
            </div>
            <n-text depth="3" style="font-size: 12px">
              Pembuatan mengunduh image template distro dari images.linuxcontainers.org lalu mengaturnya sebagai task.
              Unprivileged adalah mode default yang aman (ADR-0001).
            </n-text>
          </n-tab-pane>
          <n-tab-pane v-if="form.runtime === 'docker'" name="docker" tab="Docker">
            <div class="ct-form-grid">
              <n-form-item label="Image" class="span-2">
                <n-input v-model:value="form.docker_image" placeholder="busybox:latest" style="width: 100%" />
              </n-form-item>
              <n-form-item label="Command" class="span-2">
                <n-input v-model:value="form.docker_command" placeholder='["sleep","infinity"] (JSON array)' style="width: 100%" />
              </n-form-item>
              <n-form-item label="Restart">
                <n-select v-model:value="form.docker_restart" :options="restartPolicyOptions" style="width: 100%" />
              </n-form-item>
              <n-form-item label="Env">
                <n-input v-model:value="form.docker_env" type="textarea" :rows="2" placeholder="KEY=VALUE (satu per baris)" style="width: 100%" />
              </n-form-item>
              <n-form-item label="Ports" class="span-2">
                <n-input v-model:value="form.docker_ports" type="textarea" :rows="2" placeholder="8080:80 (host:container per baris)" style="width: 100%" />
              </n-form-item>
              <n-form-item label="Volume (bind mount)" class="span-2">
                <n-input v-model:value="form.docker_volumes" type="textarea" :rows="2" placeholder="/home/origrata/data:/data:ro (satu per baris; path host & container absolut)" style="width: 100%" />
              </n-form-item>
            </div>
            <n-text depth="3" style="font-size: 12px">
              Container dibuat dari image Docker di node terpilih (pull otomatis saat pembuatan). Jaringan memakai bridge default Docker dengan port publishing di atas. Rootfs container bersifat sementara (hilang saat destroy) — data persisten hanya lewat bind mount di kolom Volume.
            </n-text>
          </n-tab-pane>
        </n-tabs>
      </n-form>
      <template #footer>
        <n-space justify="end">
          <n-button :disabled="creating" @click="showCreateModal = false">Batal</n-button>
          <n-button
            type="primary"
            :loading="creating"
            :disabled="!form.name.trim() || (form.runtime === 'docker' && !form.docker_image.trim())"
            @click="createContainer"
          >
            Buat Container
          </n-button>
        </n-space>
      </template>
    </n-modal>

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
          <n-button v-if="selected.runtime !== 'docker'" size="small" :disabled="selected.status !== 'stopped'" @click="cloneOpen = !cloneOpen">Clone</n-button>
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
        <n-descriptions-item v-if="selected.runtime === 'docker'" label="Volume">{{ selected.docker_volumes || '-' }}</n-descriptions-item>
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

    <n-card v-if="selected && selected.runtime === 'docker'" title="Log Container" style="margin-top: 16px">
      <template #header-extra>
        <n-button size="small" :loading="logsLoading" @click="loadLogs">Muat log</n-button>
      </template>
      <pre v-if="logsText" style="white-space: pre-wrap; max-height: 320px; overflow: auto; font-size: 12px; margin: 0">{{ logsText }}</pre>
      <n-empty v-else description="Belum ada log dimuat" />
    </n-card>

    <n-card v-if="selected && selected.runtime !== 'docker'" title="Snapshot Container" style="margin-top: 16px">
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

<style scoped>
.page-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 16px;
  flex-wrap: wrap;
}
.toolbar-note {
  font-size: 12.5px;
  color: var(--color-muted-foreground);
}

/* Grid kolom form di dalam modal Buat Container */
.ct-form-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 14px 16px;
  padding-top: 6px;
}
.ct-form-grid .span-2 { grid-column: span 2; }
.ct-form-grid :deep(.n-form-item) { margin-bottom: 0; }
@media (max-width: 560px) {
  .ct-form-grid { grid-template-columns: 1fr; }
  .ct-form-grid .span-2 { grid-column: span 1; }
}
</style>
