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
  NTag,
  NText,
  useDialog,
  useMessage,
  type DataTableColumns,
} from 'naive-ui'
import AppLayout from '../layouts/AppLayout.vue'
import { api, type Storage, type VM, type VMDetail } from '../api/client'

const dialog = useDialog()
const message = useMessage()
const router = useRouter()

const vms = ref<VM[]>([])
const storages = ref<Storage[]>([])
const selected = ref<VMDetail | null>(null)
const qemuCommand = ref('')
const qemuNote = ref('')
const loading = ref(false)
const error = ref('')

const form = reactive({
  name: '',
  cores: 1,
  memory_mb: 1024,
  bios: 'seabios',
  storage_id: null as number | null,
  disk_size_gb: 10,
  disk_format: 'qcow2',
  bridge: 'vmbr0',
})

const biosOptions = [
  { label: 'SeaBIOS', value: 'seabios' },
  { label: 'OVMF (UEFI)', value: 'ovmf' },
]
const formatOptions = [
  { label: 'qcow2', value: 'qcow2' },
  { label: 'raw', value: 'raw' },
]
const storageOptions = () => storages.value.map((s) => ({ label: `${s.name} (${s.path})`, value: s.id }))

const columns: DataTableColumns<VM> = [
  { title: 'VMID', key: 'vmid', width: 80 },
  { title: 'Nama', key: 'name' },
  { title: 'Status', key: 'status', width: 110, render: (row) => h(NTag, { size: 'small' }, { default: () => row.status }) },
  { title: 'CPU', key: 'cores', width: 70 },
  { title: 'RAM (MB)', key: 'memory_mb', width: 110 },
  { title: 'BIOS', key: 'bios', width: 100 },
]

async function loadAll() {
  loading.value = true
  error.value = ''
  try {
    const [vmRes, stRes] = await Promise.all([api.listVMs(), api.listStorages()])
    vms.value = vmRes.vms
    storages.value = stRes.storages
    if (form.storage_id == null && stRes.storages.length > 0) {
      form.storage_id = stRes.storages[0].id
    }
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memuat data'
  } finally {
    loading.value = false
  }
}

async function selectVM(row: VM) {
  error.value = ''
  try {
    selected.value = await api.getVM(row.vmid)
    const preview = await api.qemuArgs(row.vmid)
    qemuCommand.value = preview.command
    qemuNote.value = preview.note
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memuat detail VM'
  }
}

async function createVM() {
  if (form.storage_id == null) {
    error.value = 'Pilih storage untuk disk pertama'
    return
  }
  error.value = ''
  try {
    const detail = await api.createVM({
      name: form.name.trim(),
      cores: form.cores,
      memory_mb: form.memory_mb,
      bios: form.bios,
      boot_order: 'disk',
      disks: [{ storage_id: form.storage_id, bus: 'virtio', size_gb: form.disk_size_gb, format: form.disk_format }],
      nics: [{ bridge: form.bridge || 'vmbr0' }],
    })
    message.success(`VM ${detail.vm.vmid} (${detail.vm.name}) dibuat — tekan Start untuk menjalankannya`)
    form.name = ''
    selected.value = detail
    const preview = await api.qemuArgs(detail.vm.vmid)
    qemuCommand.value = preview.command
    qemuNote.value = preview.note
    await loadAll()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal membuat VM'
  }
}

type VMAction = 'start' | 'stop' | 'shutdown' | 'reset' | 'suspend' | 'resume'

async function runAction(action: VMAction) {
  if (!selected.value) return
  const vmid = selected.value.vm.vmid
  error.value = ''
  try {
    const task = await api.vmAction(vmid, action)
    message.success(`Aksi ${action} diantrekan (${task.type}) — pantau di halaman Tasks`)
    window.setTimeout(() => {
      void selectVM({ vmid } as VM)
    }, 1500)
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal menjalankan aksi'
  }
}

function confirmAction(action: VMAction, label: string) {
  if (action === 'start' || action === 'resume') {
    void runAction(action)
    return
  }
  dialog.warning({
    title: label,
    content: `Jalankan aksi ${label.toLowerCase()} pada VM ${selected.value?.vm.vmid}?`,
    positiveText: 'Jalankan',
    negativeText: 'Batal',
    onPositiveClick: () => runAction(action),
  })
}

function confirmDeleteVM() {
  if (!selected.value) return
  const target = selected.value
  dialog.warning({
    title: 'Hapus VM',
    content: `Hapus VM ${target.vm.vmid} (${target.vm.name}) beserta berkas disknya?`,
    positiveText: 'Hapus',
    negativeText: 'Batal',
    onPositiveClick: async () => {
      await api.deleteVM(target.vm.vmid)
      message.success('VM terhapus')
      selected.value = null
      qemuCommand.value = ''
      await loadAll()
    },
  })
}

onMounted(() => void loadAll())
</script>

<template>
  <AppLayout>
    <n-alert v-if="error" type="error" :title="error" style="margin-bottom: 16px" />

    <n-card title="Buat VM" style="margin-bottom: 16px">
      <n-form inline @submit.prevent="createVM">
        <n-form-item label="Nama"><n-input v-model:value="form.name" placeholder="vm-debian-1" /></n-form-item>
        <n-form-item label="CPU"><n-input-number v-model:value="form.cores" :min="1" :max="128" style="width: 90px" /></n-form-item>
        <n-form-item label="RAM MB"><n-input-number v-model:value="form.memory_mb" :min="128" :step="256" style="width: 130px" /></n-form-item>
        <n-form-item label="BIOS"><n-select v-model:value="form.bios" :options="biosOptions" style="width: 140px" /></n-form-item>
        <n-form-item label="Storage disk"><n-select v-model:value="form.storage_id" :options="storageOptions()" style="width: 240px" /></n-form-item>
        <n-form-item label="Disk GB"><n-input-number v-model:value="form.disk_size_gb" :min="1" style="width: 100px" /></n-form-item>
        <n-form-item label="Format"><n-select v-model:value="form.disk_format" :options="formatOptions" style="width: 110px" /></n-form-item>
        <n-form-item label="Bridge"><n-input v-model:value="form.bridge" style="width: 110px" /></n-form-item>
        <n-button type="primary" attr-type="submit" :disabled="!form.name.trim()">Buat VM</n-button>
      </n-form>
      <n-text depth="3" style="font-size: 12px">
        Disk dibuat sebagai berkas di storage terpilih; menambah disk/NIC lain tersedia lewat API (endpoint per-VM).
      </n-text>
    </n-card>

    <n-card title="Virtual Machines" style="margin-bottom: 16px">
      <n-data-table
        :columns="columns"
        :data="vms"
        :row-key="(row: VM) => row.vmid"
        :loading="loading"
        :row-props="(row: VM) => ({ style: 'cursor: pointer', onClick: () => selectVM(row) })"
        size="small"
      />
      <n-empty v-if="!loading && vms.length === 0" description="Belum ada VM" style="padding: 24px 0" />
    </n-card>

    <n-card v-if="selected" :title="`VM ${selected.vm.vmid} — ${selected.vm.name}`">
      <template #header-extra>
        <n-space>
          <n-button size="small" type="primary" :disabled="selected.vm.status !== 'stopped'" @click="confirmAction('start', 'Start')">
            Start
          </n-button>
          <n-button
            size="small"
            :disabled="selected.vm.status !== 'running' && selected.vm.status !== 'paused'"
            @click="router.push(`/vms/${selected.vm.vmid}/console`)"
          >
            Console
          </n-button>
          <n-button size="small" :disabled="selected.vm.status !== 'running'" @click="confirmAction('shutdown', 'Shutdown')">
            Shutdown
          </n-button>
          <n-button size="small" :disabled="selected.vm.status !== 'running'" @click="confirmAction('reset', 'Reset')">
            Reset
          </n-button>
          <n-button size="small" :disabled="selected.vm.status !== 'running'" @click="confirmAction('suspend', 'Suspend')">
            Suspend
          </n-button>
          <n-button size="small" :disabled="selected.vm.status !== 'paused'" @click="confirmAction('resume', 'Resume')">
            Resume
          </n-button>
          <n-button size="small" type="warning" :disabled="selected.vm.status === 'stopped'" @click="confirmAction('stop', 'Stop paksa')">
            Stop
          </n-button>
          <n-button size="small" type="error" @click="confirmDeleteVM">Hapus VM</n-button>
        </n-space>
      </template>
      <n-descriptions :column="3" size="small" style="margin-bottom: 16px">
        <n-descriptions-item label="Status">{{ selected.vm.status }}</n-descriptions-item>
        <n-descriptions-item label="CPU / RAM">{{ selected.vm.cores }} core · {{ selected.vm.memory_mb }} MB</n-descriptions-item>
        <n-descriptions-item label="Machine / BIOS">{{ selected.vm.machine_type }} / {{ selected.vm.bios }}</n-descriptions-item>
        <n-descriptions-item label="Boot">{{ selected.vm.boot_order }}</n-descriptions-item>
        <n-descriptions-item label="Disk">{{ selected.disks.map((d) => `${d.bus}${d.position} ${d.size_gb}G ${d.format}`).join(', ') || '-' }}</n-descriptions-item>
        <n-descriptions-item label="NIC">{{ selected.nics.map((n) => `${n.bridge}`).join(', ') || '-' }}</n-descriptions-item>
      </n-descriptions>
      <n-text strong style="display: block; margin-bottom: 6px">Pratinjau perintah QEMU (M4)</n-text>
      <pre class="qemu-cmd">{{ qemuCommand }}</pre>
      <n-text depth="3" style="font-size: 12px">{{ qemuNote }}</n-text>
    </n-card>
  </AppLayout>
</template>

<style scoped>
.qemu-cmd {
  margin: 0 0 8px;
  padding: 12px;
  overflow-x: auto;
  background: rgba(0, 0, 0, 0.35);
  border-radius: 6px;
  font-size: 12px;
  white-space: pre-wrap;
  word-break: break-all;
}
</style>
