<script setup lang="ts">
import { computed, h, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import * as echarts from 'echarts'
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
  NTabPane,
  NTabs,
  NTag,
  NText,
  useDialog,
  useMessage,
  type DataTableColumns,
} from 'naive-ui'
import Swal from 'sweetalert2'
import AppLayout from '../layouts/AppLayout.vue'
import AppIcon from '../components/AppIcon.vue'
import { useAuthStore } from '../stores/auth'
import { api, type Backup, type BackupSchedule, type FirewallRule, type MetricPoint, type Storage, type StorageFile, type Task, type VM, type VMCreateInput, type VMDetail, type VMDisk, type VMSnapshot } from '../api/client'

const dialog = useDialog()
const message = useMessage()
const auth = useAuthStore()
const router = useRouter()

const vms = ref<VM[]>([])
const storages = ref<Storage[]>([])
const selected = ref<VMDetail | null>(null)

// Draft boot order panel detail: nilai tersimpan di luar opsi baku (mis.
// warisan) tetap ditampilkan sebagai opsi dinamis, tidak pernah kosong.
const bootOrderDraft = ref('')
const bootSaving = ref(false)
watch(
  () => selected.value?.vm.boot_order,
  (v) => {
    if (v) bootOrderDraft.value = v
  },
  { immediate: true },
)
const detailBootOrderOptions = computed(() =>
  bootOrderDraft.value && !bootOrderOptions.some((o) => o.value === bootOrderDraft.value)
    ? [{ label: bootOrderDraft.value, value: bootOrderDraft.value }, ...bootOrderOptions]
    : bootOrderOptions,
)

async function onBootOrderChange(v: string) {
  if (!selected.value || v === selected.value.vm.boot_order) return
  bootSaving.value = true
  try {
    await api.updateVMConfig(selected.value.vm.vmid, {
      name: selected.value.vm.name,
      cores: selected.value.vm.cores,
      memory_mb: selected.value.vm.memory_mb,
      machine_type: selected.value.vm.machine_type,
      bios: selected.value.vm.bios,
      boot_order: v,
      firewall_enabled: selected.value.vm.firewall_enabled,
    })
    message.success('Boot order disimpan. Berlaku saat VM start berikutnya.')
    selected.value = await api.getVM(selected.value.vm.vmid)
  } catch (e) {
    message.error(e instanceof Error ? e.message : 'Gagal menyimpan boot order')
    if (selected.value) bootOrderDraft.value = selected.value.vm.boot_order
  } finally {
    bootSaving.value = false
  }
}

// Resize disk: perbesar ukuran satu disk (VM harus berhenti).
const showResizeModal = ref(false)
const resizeDiskId = ref<number | null>(null)
const resizeCurrent = ref(0)
const resizeSize = ref(10)
const resizing = ref(false)

function openResizeDisk(d: VMDisk) {
  resizeDiskId.value = d.id
  resizeCurrent.value = d.size_gb
  resizeSize.value = d.size_gb
  resizeTask.value = null
  stopResizePolling()
  showResizeModal.value = true
}

async function submitResizeDisk() {
  if (!selected.value || resizeDiskId.value == null || resizing.value) return
  resizing.value = true
  try {
    const res = await api.resizeDisk(selected.value.vm.vmid, resizeDiskId.value, resizeSize.value)
    if ('type' in res && res.type === 'vm.disk.resize') {
      resizeTask.value = res
      message.success('Resize online berjalan di background')
      startResizePolling(res.id)
      return
    }
    showResizeModal.value = false
    message.success(`Ukuran disk diubah ke ${resizeSize.value} GB`)
    try {
      selected.value = await api.getVM(selected.value.vm.vmid)
    } catch {
      // Resize sudah sukses; gagal muat ulang hanya soal tampilan.
    }
  } catch (e) {
    message.error(e instanceof Error ? e.message : 'Gagal mengubah ukuran disk')
  } finally {
    resizing.value = false
  }
}

// Polling task resize online sampai terminal (pola sama dengan impor URL).
const resizeTask = ref<Task | null>(null)
let resizeTimer: ReturnType<typeof setInterval> | null = null

function stopResizePolling() {
  if (resizeTimer) {
    clearInterval(resizeTimer)
    resizeTimer = null
  }
}

function startResizePolling(taskId: string) {
  stopResizePolling()
  resizeTimer = setInterval(async () => {
    try {
      const t = await api.getTask(taskId)
      resizeTask.value = t
      if (t.status === 'success') {
        stopResizePolling()
        showResizeModal.value = false
        resizeTask.value = null
        message.success(`Ukuran disk diubah ke ${resizeSize.value} GB`)
        if (selected.value) selected.value = await api.getVM(selected.value.vm.vmid)
      } else if (t.status === 'error') {
        stopResizePolling()
        resizeTask.value = null
        message.error(t.error || 'Resize online gagal')
      } else if (t.status === 'cancelled') {
        stopResizePolling()
        resizeTask.value = null
        message.warning('Resize dibatalkan')
      }
    } catch {
      // Polling sesaat gagal; coba lagi interval berikutnya.
    }
  }, 2000)
}

async function cancelResize() {
  if (!resizeTask.value) return
  try {
    await api.cancelTask(resizeTask.value.id)
  } catch {
    // Status akhir tetap terbaca lewat polling.
  }
}

onBeforeUnmount(stopResizePolling)
const qemuCommand = ref('')
const qemuNote = ref('')
const loading = ref(false)
const error = ref('')
const snapshots = ref<VMSnapshot[]>([])
const snapForm = reactive({ name: '', description: '' })
const showClone = ref(false)
const cloneForm = reactive({ name: '', target_storage_id: null as number | null })
const backups = ref<Backup[]>([])
const backupStorageId = ref<number | null>(null)
const restoreFor = ref<string | null>(null)
const restoreForm = reactive({ name: '', target_storage_id: null as number | null })
const schedules = ref<BackupSchedule[]>([])
const scheduleForm = reactive({
  storage_id: null as number | null,
  cron: '0 3 * * *',
  keep: 7,
  enabled: true,
})
const fwRules = ref<FirewallRule[]>([])
const fwForm = reactive({
  direction: 'in',
  action: 'accept',
  protocol: 'tcp',
  source: '',
  dest_port: '',
  comment: '',
})
const metricPoints = ref<MetricPoint[]>([])
const metricLatest = ref<MetricPoint | null>(null)
const guestInfo = ref<Awaited<ReturnType<typeof api.vmGuestInfo>> | null>(null)
const metricMode = ref<'cpu' | 'disk' | 'mem'>('cpu')
const chartEl = ref<HTMLElement | null>(null)
let chart: echarts.ECharts | null = null
let metricsTimer: ReturnType<typeof setInterval> | undefined

const form = reactive({
  name: '',
  cores: 1,
  memory_mb: 1024,
  bios: 'seabios',
  boot_order: 'disk',
  storage_id: null as number | null,
  disk_size_gb: 10,
  disk_format: 'qcow2',
  install_iso_id: null as number | null,
  bridge: 'vmbr0',
  vlan_tag: null as number | null,
  packages: 'qemu-guest-agent',
  firewall_enabled: false,
  ci_user: '',
  ci_password: '',
  ci_sshkeys: '',
  ci_net_mode: 'dhcp' as 'dhcp' | 'static',
  ci_ip: '',
  ci_gw: '',
  ci_dns_servers: '',
  ci_dns_domain: '',
  ci_autoinstall: false,
})

const netModeOptions = [
  { label: 'DHCP', value: 'dhcp' },
  { label: 'Statis', value: 'static' },
]

function resetCloudInitForm() {
  form.ci_user = ''
  form.ci_password = ''
  form.ci_sshkeys = ''
  form.ci_net_mode = 'dhcp'
  form.ci_ip = ''
  form.ci_gw = ''
  form.ci_dns_servers = ''
  form.ci_dns_domain = ''
  form.ci_autoinstall = false
  form.packages = 'qemu-guest-agent'
}

const biosOptions = [
  { label: 'SeaBIOS', value: 'seabios' },
  { label: 'OVMF (UEFI)', value: 'ovmf' },
]
const bootOrderOptions = [
  { label: 'Disk saja', value: 'disk' },
  { label: 'CD-ROM saja', value: 'cdrom' },
  { label: 'CD-ROM lalu Disk', value: 'cdrom;disk' },
  { label: 'Disk lalu CD-ROM', value: 'disk;cdrom' },
  { label: 'Network saja', value: 'network' },
]
const bootOrderTouched = ref(false)
const formatOptions = [
  { label: 'qcow2', value: 'qcow2' },
  { label: 'raw', value: 'raw' },
]
const storageOptions = () => storages.value.map((s) => ({ label: `${s.name} (${s.path})`, value: s.id }))

// Pilihan ISO instalasi: berkas kind=iso pada storage terpilih (tab Disk modal).
const isoFiles = ref<StorageFile[]>([])
const isoOptions = () =>
  isoFiles.value.map((f) => ({ label: `${f.filename} (${fmtSize(f.size_bytes)})`, value: f.id }))

async function loadIsoFiles(storageId: number | null) {
  form.install_iso_id = null
  if (storageId == null) {
    isoFiles.value = []
    return
  }
  try {
    const { files } = await api.listContent(storageId)
    if (storageId !== form.storage_id) return
    isoFiles.value = files.filter((f) => f.kind === 'iso')
  } catch {
    if (storageId === form.storage_id) isoFiles.value = []
  }
}

// Sumber disk pertama: disk baru kosong atau salinan image impor (cloud image).
const diskSource = ref<'new' | 'import'>('new')
const importFileId = ref<number | null>(null)
const importFiles = ref<StorageFile[]>([])
const diskSourceOptions = [
  { label: 'Disk baru', value: 'new' },
  { label: 'Image impor', value: 'import' },
]
const importOptions = () =>
  importFiles.value.map((f) => ({ label: `${f.filename} (${fmtSize(f.size_bytes)})`, value: f.id }))

async function loadImportFiles(storageId: number | null) {
  importFileId.value = null
  if (storageId == null) {
    importFiles.value = []
    return
  }
  try {
    const { files } = await api.listContent(storageId, 'import')
    if (storageId !== form.storage_id) return
    importFiles.value = files
  } catch {
    if (storageId === form.storage_id) importFiles.value = []
  }
}

watch(
  () => form.storage_id,
  (id) => {
    void loadIsoFiles(id)
    void loadImportFiles(id)
  },
)

watch(diskSource, (v) => {
  if (v === 'import') void loadImportFiles(form.storage_id)
})

// Selama pengguna belum menyentuh select boot order, tampilannya mengikuti
// ISO terpilih (CD-ROM lalu Disk bila ISO ada, Disk saja bila tidak).
watch(
  () => form.install_iso_id,
  (id) => {
    if (!bootOrderTouched.value) {
      form.boot_order = id != null ? 'cdrom;disk' : 'disk'
    }
  },
)

// Status semantik: running=hijau, paused=amber, stopped=netral, transisi=info.
function vmStatusType(status: string): 'success' | 'warning' | 'info' | 'default' {
  if (status === 'running') return 'success'
  if (status === 'paused') return 'warning'
  if (status === 'stopped') return 'default'
  return 'info'
}

const showCreateModal = ref(false)
const creating = ref(false)

// Tema gelap SweetAlert2 selaras panel; container diangkat di atas modal Naive.
const swalDark = {
  background: '#111E36',
  color: '#F8FAFC',
  confirmButtonColor: '#2DD4BF',
  cancelButtonColor: '#2E4A75',
  customClass: { container: 'swal-on-top' },
} as const

const columns: DataTableColumns<VM> = [
  { title: 'VMID', key: 'vmid', width: 80 },
  { title: 'Nama', key: 'name' },
  {
    title: 'Template',
    key: 'template',
    width: 110,
    render: (row) =>
      row.template
        ? h(NTag, { size: 'small', type: 'warning' }, { default: () => 'template' })
        : h(NTag, { size: 'small', type: 'default' }, { default: () => 'vm' }),
  },
  {
    title: 'Status',
    key: 'status',
    width: 110,
    render: (row) => h(NTag, { size: 'small', type: vmStatusType(row.status) }, { default: () => row.status }),
  },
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
  showClone.value = false
  try {
    selected.value = await api.getVM(row.vmid)
    const preview = await api.qemuArgs(row.vmid)
    qemuCommand.value = preview.command
    qemuNote.value = preview.note
    const { snapshots: snaps } = await api.listSnapshots(row.vmid)
    snapshots.value = snaps
    const { backups: baks } = await api.listBackups(row.vmid)
    backups.value = baks
    const { schedules: scheds } = await api.listSchedules(row.vmid)
    schedules.value = scheds
    try {
      const fw = await api.listFirewallRules(row.vmid)
      fwRules.value = fw.rules
    } catch {
      fwRules.value = []
    }
    if (scheduleForm.storage_id == null && storages.value.length > 0) {
      scheduleForm.storage_id = storages.value[0].id
    }
    if (backupStorageId.value == null && storages.value.length > 0) {
      backupStorageId.value = storages.value[0].id
    }
    await loadMetrics()
    restartMetricsPolling()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memuat detail VM'
  }
}

async function refreshSnapshots() {
  if (!selected.value) return
  const { snapshots: snaps } = await api.listSnapshots(selected.value.vm.vmid)
  snapshots.value = snaps
}

function taskQueuedMessage(taskType: string) {
  message.success(`${taskType} diantrekan — pantau progres di halaman Tasks`)
  window.setTimeout(() => {
    if (selected.value) void selectVM(selected.value.vm)
  }, 2000)
}

async function createSnapshot() {
  if (!selected.value) return
  error.value = ''
  try {
    await api.createSnapshot(selected.value.vm.vmid, snapForm.name.trim(), snapForm.description.trim())
    snapForm.name = ''
    snapForm.description = ''
    taskQueuedMessage('Snapshot')
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal membuat snapshot'
  }
}

function confirmSnapshotAction(kind: 'rollback' | 'delete', snap: VMSnapshot) {
  if (!selected.value) return
  const vmid = selected.value.vm.vmid
  dialog.warning({
    title: kind === 'rollback' ? 'Rollback snapshot' : 'Hapus snapshot',
    content:
      kind === 'rollback'
        ? `Kembalikan semua disk ke keadaan snapshot "${snap.name}"? Perubahan sesudah snapshot akan hilang.`
        : `Hapus snapshot "${snap.name}" dari semua disk?`,
    positiveText: kind === 'rollback' ? 'Rollback' : 'Hapus',
    negativeText: 'Batal',
    onPositiveClick: async () => {
      try {
        if (kind === 'rollback') await api.rollbackSnapshot(vmid, snap.name)
        else await api.deleteSnapshot(vmid, snap.name)
        taskQueuedMessage(kind === 'rollback' ? 'Rollback snapshot' : 'Hapus snapshot')
      } catch (e) {
        error.value = e instanceof Error ? e.message : 'Gagal menjalankan aksi snapshot'
      }
    },
  })
}

async function submitClone() {
  if (!selected.value) return
  error.value = ''
  try {
    await api.cloneVM(selected.value.vm.vmid, cloneForm.name.trim(), cloneForm.target_storage_id)
    showClone.value = false
    cloneForm.name = ''
    message.success('Clone diantrekan — VM baru muncul di daftar setelah selesai (halaman Tasks)')
    await loadAll()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal membuat clone'
  }
}

async function toggleTemplate() {
  if (!selected.value) return
  const vmid = selected.value.vm.vmid
  const toTemplate = !selected.value.vm.template
  try {
    const updated = toTemplate ? await api.makeTemplate(vmid) : await api.convertToVM(vmid)
    selected.value = updated
    message.success(toTemplate ? 'VM dijadikan template' : 'Template diubah kembali menjadi VM')
    await loadAll()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal mengubah template'
  }
}

function fmtSize(bytes: number): string {
  if (bytes >= 1024 ** 3) return `${(bytes / 1024 ** 3).toFixed(2)} GiB`
  if (bytes >= 1024 ** 2) return `${(bytes / 1024 ** 2).toFixed(1)} MiB`
  return `${bytes} B`
}

async function refreshBackups() {
  if (!selected.value) return
  const { backups: baks } = await api.listBackups(selected.value.vm.vmid)
  backups.value = baks
}

async function createBackup() {
  if (!selected.value || backupStorageId.value == null) return
  error.value = ''
  try {
    await api.createBackup(selected.value.vm.vmid, backupStorageId.value)
    message.success('Backup diantrekan — pantau di halaman Tasks')
    window.setTimeout(() => void refreshBackups(), 2000)
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal membuat backup'
  }
}

async function submitRestore() {
  if (!selected.value || !restoreFor.value) return
  error.value = ''
  try {
    await api.restoreBackup(
      selected.value.vm.vmid,
      restoreFor.value,
      restoreForm.name.trim(),
      restoreForm.target_storage_id,
    )
    restoreFor.value = null
    restoreForm.name = ''
    message.success('Restore diantrekan — VM baru muncul di daftar setelah selesai')
    window.setTimeout(() => void loadAll(), 2500)
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal menjalankan restore'
  }
}

function confirmDeleteBackup(row: Backup) {
  dialog.warning({
    title: 'Hapus backup',
    content: `Hapus arsip backup ${row.id} beserta berkasnya?`,
    positiveText: 'Hapus',
    negativeText: 'Batal',
    onPositiveClick: async () => {
      try {
        await api.deleteBackup(row.id)
        message.success('Arsip backup terhapus')
        await refreshBackups()
      } catch (e) {
        error.value = e instanceof Error ? e.message : 'Gagal menghapus backup'
      }
    },
  })
}

const backupColumns: DataTableColumns<Backup> = [
  { title: 'ID', key: 'id', ellipsis: { tooltip: true } },
  {
    title: 'Status',
    key: 'status',
    width: 100,
    render: (row) =>
      h(NTag, { size: 'small', type: row.status === 'success' ? 'success' : row.status === 'error' ? 'error' : 'info' }, { default: () => row.status }),
  },
  { title: 'Ukuran', key: 'size_bytes', width: 110, render: (row) => fmtSize(row.size_bytes) },
  { title: 'Dibuat', key: 'created_at', width: 170 },
  {
    title: 'Aksi',
    key: 'actions',
    width: 170,
    render: (row) =>
      h(NSpace, null, {
        default: () => [
          row.status === 'success'
            ? h(NButton, { size: 'tiny', onClick: () => { restoreFor.value = row.id; restoreForm.name = '' } }, { default: () => 'Restore' })
            : null,
          h(NButton, { size: 'tiny', type: 'error', onClick: () => confirmDeleteBackup(row) }, { default: () => 'Hapus' }),
        ],
      }),
  },
]

function stopMetricsPolling() {
  if (metricsTimer) {
    clearInterval(metricsTimer)
    metricsTimer = undefined
  }
}

function restartMetricsPolling() {
  stopMetricsPolling()
  const status = selected.value?.vm.status
  if (status === 'running' || status === 'paused') {
    metricsTimer = setInterval(() => void loadMetrics(), 5000)
  }
}

async function loadMetrics() {
  if (!selected.value) return
  try {
    const resp = await api.vmMetrics(selected.value.vm.vmid, 120)
    metricPoints.value = resp.points
    metricLatest.value = resp.latest
    await nextTick()
    renderMetricChart()
  } catch {
    // metrik bersifat best-effort di UI; kegagalan tidak menutupi detail VM
  }
  try {
    guestInfo.value = await api.vmGuestInfo(selected.value.vm.vmid)
  } catch {
    guestInfo.value = null
  }
}

function guestIPs(): string {
  if (!guestInfo.value?.available) return '(guest-agent belum merespons — pasang qemu-guest-agent di guest)'
  const ips = guestInfo.value.interfaces.flatMap((i) => i.ips)
  return ips.length > 0 ? ips.join(', ') : '-'
}

function renderMetricChart() {
  if (!chartEl.value) return
  if (!chart) {
    chart = echarts.init(chartEl.value)
  }
  const points = metricPoints.value
  const times = points.map((p) => p.ts)
  // Palet grafik selaras tema: green=CPU/utama, sky=read, amber=write, violet=mem.
  const cpuColor = '#22C55E'
  const readColor = '#38BDF8'
  const writeColor = '#F59E0B'
  const memColor = '#A78BFA'
  let series: echarts.LineSeriesOption[] = []
  let yName = ''
  if (metricMode.value === 'cpu') {
    yName = '%'
    series = [
      {
        name: 'CPU %',
        type: 'line',
        showSymbol: false,
        data: points.map((p) => p.cpu_percent),
        lineStyle: { width: 2, color: cpuColor },
        itemStyle: { color: cpuColor },
        areaStyle: {
          color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: 'rgba(34, 197, 94, 0.22)' },
            { offset: 1, color: 'rgba(34, 197, 94, 0)' },
          ]),
        },
      },
    ]
  } else if (metricMode.value === 'disk') {
    yName = 'B/s'
    series = [
      {
        name: 'Baca',
        type: 'line',
        showSymbol: false,
        data: points.map((p) => Math.round(p.disk_read_bps)),
        lineStyle: { width: 1.5, color: readColor },
        itemStyle: { color: readColor },
      },
      {
        name: 'Tulis',
        type: 'line',
        showSymbol: false,
        data: points.map((p) => Math.round(p.disk_write_bps)),
        lineStyle: { width: 1.5, color: writeColor },
        itemStyle: { color: writeColor },
      },
    ]
  } else {
    yName = 'byte'
    const useGuest = points.some((p) => p.mem_guest_bytes > 0)
    series = [
      {
        name: useGuest ? 'Memori guest' : 'Memori RSS host',
        type: 'line',
        showSymbol: false,
        data: points.map((p) => (useGuest ? p.mem_guest_bytes : p.mem_rss_bytes)),
        lineStyle: { width: 2, color: memColor },
        itemStyle: { color: memColor },
        areaStyle: {
          color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: 'rgba(167, 139, 250, 0.18)' },
            { offset: 1, color: 'rgba(167, 139, 250, 0)' },
          ]),
        },
      },
    ]
  }
  chart.setOption(
    {
      backgroundColor: 'transparent',
      // Polling 5 dtk: animasi per-setOption membuat grafik berkedip — matikan.
      animation: false,
      tooltip: {
        trigger: 'axis',
        backgroundColor: '#1E293B',
        borderColor: '#334155',
        textStyle: { color: '#E2E8F0', fontSize: 12 },
        axisPointer: { lineStyle: { color: '#475569' } },
      },
      legend:
        series.length > 1
          ? { textStyle: { color: '#94A3B8', fontSize: 11 }, icon: 'roundRect', itemWidth: 12, itemHeight: 3 }
          : undefined,
      grid: { left: 56, right: 16, top: 32, bottom: 36 },
      xAxis: {
        type: 'category',
        data: times,
        axisLabel: { fontSize: 10, color: '#64748B' },
        axisLine: { lineStyle: { color: '#334155' } },
        axisTick: { show: false },
      },
      yAxis: {
        type: 'value',
        name: yName,
        nameTextStyle: { color: '#64748B', fontSize: 10 },
        axisLabel: { fontSize: 10, color: '#64748B' },
        splitLine: { lineStyle: { color: 'rgba(148, 163, 184, 0.08)' } },
      },
      series,
    },
    true,
  )
  chart.resize()
}

onBeforeUnmount(() => {
  stopMetricsPolling()
  chart?.dispose()
  chart = null
})

const metricModeOptions = [
  { label: 'CPU %', value: 'cpu' },
  { label: 'Disk baca/tulis', value: 'disk' },
  { label: 'Memori', value: 'mem' },
]

async function refreshSchedules() {
  if (!selected.value) return
  const { schedules: list } = await api.listSchedules(selected.value.vm.vmid)
  schedules.value = list
}

async function createSchedule() {
  if (!selected.value || scheduleForm.storage_id == null) return
  error.value = ''
  try {
    await api.createSchedule(selected.value.vm.vmid, {
      storage_id: scheduleForm.storage_id,
      cron: scheduleForm.cron.trim(),
      keep: scheduleForm.keep,
      enabled: scheduleForm.enabled,
    })
    message.success('Jadwal backup dibuat')
    await refreshSchedules()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal membuat jadwal'
  }
}

async function toggleSchedule(row: BackupSchedule) {
  if (!selected.value) return
  try {
    await api.updateSchedule(selected.value.vm.vmid, row.id, {
      storage_id: row.storage_id,
      cron: row.cron,
      keep: row.keep,
      enabled: !row.enabled,
    })
    await refreshSchedules()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal mengubah jadwal'
  }
}

function confirmDeleteSchedule(row: BackupSchedule) {
  if (!selected.value) return
  const vmid = selected.value.vm.vmid
  dialog.warning({
    title: 'Hapus jadwal backup',
    content: `Hapus jadwal "${row.cron}"? Arsip backup yang sudah ada tidak ikut terhapus.`,
    positiveText: 'Hapus',
    negativeText: 'Batal',
    onPositiveClick: async () => {
      await api.deleteSchedule(vmid, row.id)
      message.success('Jadwal terhapus')
      await refreshSchedules()
    },
  })
}

const scheduleColumns: DataTableColumns<BackupSchedule> = [
  { title: 'Cron', key: 'cron', width: 160 },
  { title: 'Keep', key: 'keep', width: 70 },
  {
    title: 'Aktif',
    key: 'enabled',
    width: 90,
    render: (row) =>
      h(NTag, { size: 'small', type: row.enabled ? 'success' : 'default' }, { default: () => (row.enabled ? 'ya' : 'tidak') }),
  },
  { title: 'Terakhir jalan', key: 'last_run_at', width: 180, render: (row) => row.last_run_at ?? '-' },
  { title: 'Berikutnya', key: 'next_run_at', width: 180, render: (row) => row.next_run_at ?? '-' },
  {
    title: 'Aksi',
    key: 'actions',
    width: 180,
    render: (row) =>
      h(NSpace, null, {
        default: () => [
          h(NButton, { size: 'tiny', onClick: () => toggleSchedule(row) }, { default: () => (row.enabled ? 'Nonaktifkan' : 'Aktifkan') }),
          h(NButton, { size: 'tiny', type: 'error', onClick: () => confirmDeleteSchedule(row) }, { default: () => 'Hapus' }),
        ],
      }),
  },
]

async function refreshFirewallRules() {
  if (!selected.value) return
  const { rules } = await api.listFirewallRules(selected.value.vm.vmid)
  fwRules.value = rules
}

async function onFirewallToggle(enabled: boolean) {
  if (!selected.value) return
  error.value = ''
  try {
    const resp = await api.setFirewall(selected.value.vm.vmid, enabled)
    selected.value.vm.firewall_enabled = resp.firewall_enabled
    if (resp.warning) {
      message.warning(`Firewall ${enabled ? 'diaktifkan' : 'dinonaktifkan'} di konfigurasi; penerapan tertunda: ${resp.warning}`)
    } else {
      message.success(enabled ? 'Firewall diaktifkan (penerapan diantrekan)' : 'Firewall dinonaktifkan (pembersihan diantrekan)')
    }
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal mengubah firewall'
    if (selected.value) selected.value.vm.firewall_enabled = !enabled
  }
}

async function createFirewallRule() {
  if (!selected.value) return
  error.value = ''
  try {
    await api.createFirewallRule(selected.value.vm.vmid, {
      direction: fwForm.direction,
      action: fwForm.action,
      protocol: fwForm.protocol,
      source: fwForm.source.trim() || undefined,
      dest_port: fwForm.dest_port.trim() || undefined,
      comment: fwForm.comment.trim() || undefined,
    })
    message.success('Aturan firewall dibuat — toggle firewall untuk menerapkan ulang pada VM berjalan')
    fwForm.source = ''
    fwForm.dest_port = ''
    fwForm.comment = ''
    await refreshFirewallRules()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal membuat aturan firewall'
  }
}

function confirmDeleteRule(row: FirewallRule) {
  if (!selected.value) return
  const vmid = selected.value.vm.vmid
  dialog.warning({
    title: 'Hapus aturan firewall',
    content: `Hapus aturan ${row.direction} ${row.action} ${row.protocol} ${row.dest_port || '(semua port)'}?`,
    positiveText: 'Hapus',
    negativeText: 'Batal',
    onPositiveClick: async () => {
      await api.deleteFirewallRule(vmid, row.id)
      message.success('Aturan terhapus')
      await refreshFirewallRules()
    },
  })
}

const fwColumns: DataTableColumns<FirewallRule> = [
  { title: 'Arah', key: 'direction', width: 70 },
  { title: 'Aksi', key: 'action', width: 90 },
  { title: 'Proto', key: 'protocol', width: 80 },
  { title: 'Source/Dest', key: 'source', width: 150, render: (row) => row.source || '-' },
  { title: 'Port', key: 'dest_port', width: 90, render: (row) => row.dest_port || '-' },
  { title: 'Komentar', key: 'comment', ellipsis: { tooltip: true } },
  {
    title: 'Aksi',
    key: 'actions',
    width: 90,
    render: (row) =>
      h(NButton, { size: 'tiny', type: 'error', onClick: () => confirmDeleteRule(row) }, { default: () => 'Hapus' }),
  },
]

const fwDirectionOptions = [
  { label: 'Masuk (in)', value: 'in' },
  { label: 'Keluar (out)', value: 'out' },
]
const fwActionOptions = [
  { label: 'Accept', value: 'accept' },
  { label: 'Drop', value: 'drop' },
]
const fwProtocolOptions = [
  { label: 'tcp', value: 'tcp' },
  { label: 'udp', value: 'udp' },
  { label: 'icmp', value: 'icmp' },
  { label: 'semua', value: 'all' },
]

const snapshotColumns: DataTableColumns<VMSnapshot> = [
  { title: 'Nama', key: 'name', width: 180 },
  { title: 'Deskripsi', key: 'description', ellipsis: { tooltip: true } },
  { title: 'Dibuat', key: 'created_at', width: 180 },
  {
    title: 'Aksi',
    key: 'actions',
    width: 180,
    render: (row) =>
      h(NSpace, null, {
        default: () => [
          h(NButton, { size: 'tiny', onClick: () => confirmSnapshotAction('rollback', row) }, { default: () => 'Rollback' }),
          h(NButton, { size: 'tiny', type: 'error', onClick: () => confirmSnapshotAction('delete', row) }, { default: () => 'Hapus' }),
        ],
      }),
  },
]

function isValidIPv4(s: string): boolean {
  const parts = s.split('.')
  return parts.length === 4 && parts.every((p) => /^\d{1,3}$/.test(p) && Number(p) <= 255)
}

function isValidCidr(s: string): boolean {
  const [ip, prefix] = s.split('/')
  if (ip === undefined || prefix === undefined || !isValidIPv4(ip) || !/^\d+$/.test(prefix)) return false
  const n = Number(prefix)
  return n >= 0 && n <= 32
}

function buildCloudInit(): VMCreateInput['cloudinit'] {
  const ipconfig =
    form.ci_net_mode === 'static'
      ? `ip=${form.ci_ip.trim()}${form.ci_gw.trim() ? `,gw=${form.ci_gw.trim()}` : ''}`
      : 'dhcp'
  const packagesJoined = form.packages.split(/[\n,]/).map((s) => s.trim()).filter(Boolean).join('\n')
  const anyFilled =
    form.ci_user.trim() ||
    form.ci_password ||
    form.ci_sshkeys.trim() ||
    form.ci_net_mode === 'static' ||
    form.ci_dns_servers.trim() ||
    form.ci_dns_domain.trim() ||
    form.ci_autoinstall ||
    packagesJoined
  if (!anyFilled) return undefined
  return {
    user: form.ci_user.trim(),
    password: form.ci_password,
    sshkeys: form.ci_sshkeys.trim(),
    ipconfig,
    nameserver: form.ci_dns_servers.trim(),
    dns_domain: form.ci_dns_domain.trim(),
    packages: packagesJoined,
    autoinstall: form.ci_autoinstall,
  }
}

async function createVM() {
  if (!form.name.trim() || creating.value) return
  if (form.storage_id == null) {
    await Swal.fire({
      ...swalDark,
      icon: 'error',
      title: 'Storage belum dipilih',
      text: 'Pilih storage untuk disk pertama di tab Disk.',
      confirmButtonText: 'Mengerti',
    })
    return
  }
  if (diskSource.value === 'import' && importFileId.value == null) {
    await Swal.fire({
      ...swalDark,
      icon: 'error',
      title: 'Image impor belum dipilih',
      text: 'Pilih image cloud pada tab Disk, atau unggah dulu lewat halaman Storage.',
      confirmButtonText: 'Mengerti',
    })
    return
  }
  if (form.ci_net_mode === 'static' && !isValidCidr(form.ci_ip.trim())) {
    await Swal.fire({
      ...swalDark,
      icon: 'error',
      title: 'IP statis belum lengkap',
      text: 'Isi IP dan prefix yang valid pada tab Jaringan & Cloud-Init, misalnya 10.0.0.5/24.',
      confirmButtonText: 'Mengerti',
    })
    return
  }
  if (form.ci_net_mode === 'static' && form.ci_gw.trim() && !isValidIPv4(form.ci_gw.trim())) {
    await Swal.fire({
      ...swalDark,
      icon: 'error',
      title: 'Gateway tidak valid',
      text: 'Gateway harus alamat IPv4 yang valid, misalnya 10.0.0.1 — atau kosongkan untuk tanpa gateway.',
      confirmButtonText: 'Mengerti',
    })
    return
  }
  if (form.ci_dns_domain.trim() && !/^[A-Za-z0-9.-]+$/.test(form.ci_dns_domain.trim())) {
    await Swal.fire({
      ...swalDark,
      icon: 'error',
      title: 'Domain DNS tidak valid',
      text: 'Domain DNS hanya boleh huruf, angka, titik, dan tanda hubung, misalnya example.local.',
      confirmButtonText: 'Mengerti',
    })
    return
  }
  if (form.ci_password && !form.ci_user.trim()) {
    await Swal.fire({
      ...swalDark,
      icon: 'error',
      title: 'User cloud-init wajib diisi',
      text: 'Kata sandi dipasang pada user cloud-init. Isi user terlebih dahulu pada tab Jaringan & Cloud-Init.',
      confirmButtonText: 'Mengerti',
    })
    return
  }
  creating.value = true
  error.value = ''
  try {
    const disks: VMCreateInput['disks'] = [
      diskSource.value === 'import'
        ? { storage_id: form.storage_id, bus: 'virtio', size_gb: 0, format: '', source_file_id: importFileId.value! }
        : { storage_id: form.storage_id, bus: 'virtio', size_gb: form.disk_size_gb, format: form.disk_format },
    ]
    let hasIso = false
    if (form.install_iso_id != null) {
      const iso = isoFiles.value.find((f) => f.id === form.install_iso_id)
      if (iso) {
        // CD-ROM instalasi: ISO terunggah ditautkan readonly di ide2, boot dari CD dulu.
        disks.push({
          storage_id: iso.storage_id,
          bus: 'ide',
          size_gb: 1,
          format: 'raw',
          readonly: true,
          source_file_id: iso.id,
        })
        hasIso = true
      }
    }
    // Default mengikuti ISO; pilihan manual pengguna selalu menang.
    const bootOrder = bootOrderTouched.value ? form.boot_order : hasIso ? 'cdrom;disk' : 'disk'
    const detail = await api.createVM({
      name: form.name.trim(),
      cores: form.cores,
      memory_mb: form.memory_mb,
      bios: form.bios,
      boot_order: bootOrder,
      disks,
      nics: [{ bridge: form.bridge || 'vmbr0', ...(form.vlan_tag != null ? { vlan_tag: form.vlan_tag } : {}) }],
      cloudinit: buildCloudInit(),
      firewall_enabled: form.firewall_enabled,
    })
    showCreateModal.value = false
    form.name = ''
    form.vlan_tag = null
    resetCloudInitForm()
    // ISO sudah dikonsumsi VM pertama: bersihkan supaya modal berikutnya
    // tidak menampilkan ISO terpilih dengan boot order "Disk saja".
    form.install_iso_id = null
    importFileId.value = null
    diskSource.value = 'new'
    form.boot_order = 'disk'
    bootOrderTouched.value = false
    selected.value = detail
    const preview = await api.qemuArgs(detail.vm.vmid)
    qemuCommand.value = preview.command
    qemuNote.value = preview.note
    await loadAll()
    await Swal.fire({
      ...swalDark,
      icon: 'success',
      title: `VM ${detail.vm.vmid} berhasil dibuat`,
      text: `"${detail.vm.name}" dalam keadaan stopped. Klik Start pada panel detail untuk menjalankannya.`,
      confirmButtonText: 'Siap',
    })
  } catch (e) {
    await Swal.fire({
      ...swalDark,
      icon: 'error',
      title: 'VM gagal dibuat',
      text: e instanceof Error ? e.message : 'Gagal membuat VM',
      confirmButtonText: 'Coba lagi',
    })
  } finally {
    creating.value = false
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

    <div class="page-toolbar">
      <span class="toolbar-note">{{ vms.length }} VM terdaftar</span>
      <n-space>
        <n-button size="small" :loading="loading" @click="loadAll">
          <template #icon><AppIcon name="refresh" :size="15" /></template>
          Muat ulang
        </n-button>
        <n-button size="small" type="primary" @click="showCreateModal = true">
          <template #icon><AppIcon name="plus" :size="15" /></template>
          Buat VM
        </n-button>
      </n-space>
    </div>

    <n-modal
      v-model:show="showCreateModal"
      preset="card"
      title="Buat VM"
      :style="{ width: 'min(720px, calc(100vw - 2rem))' }"
      :mask-closable="!creating"
      :closable="!creating"
    >
      <n-form label-placement="top">
        <n-tabs type="line" animated>
          <n-tab-pane name="umum" tab="Umum">
            <div class="vm-form-grid">
              <n-form-item label="Nama" class="span-2">
                <n-input v-model:value="form.name" placeholder="vm-debian-1" />
              </n-form-item>
              <n-form-item label="CPU (core)">
                <n-input-number v-model:value="form.cores" :min="1" :max="128" style="width: 100%" />
              </n-form-item>
              <n-form-item label="RAM (MB)">
                <n-input-number v-model:value="form.memory_mb" :min="128" :step="256" style="width: 100%" />
              </n-form-item>
              <n-form-item label="BIOS">
                <n-select v-model:value="form.bios" :options="biosOptions" />
              </n-form-item>
              <n-form-item label="Boot order">
                <n-select
                  v-model:value="form.boot_order"
                  :options="bootOrderOptions"
                  @update:value="bootOrderTouched = true"
                />
              </n-form-item>
            </div>
            <p class="vm-form-note">VM baru dibuat dalam keadaan stopped. Klik Start setelah dibuat untuk menjalankannya.</p>
          </n-tab-pane>

          <n-tab-pane name="disk" tab="Disk">
            <div class="vm-form-grid">
              <n-form-item label="Storage disk" class="span-2">
                <n-select v-model:value="form.storage_id" :options="storageOptions()" />
              </n-form-item>
              <n-form-item label="Sumber disk" class="span-2">
                <n-select v-model:value="diskSource" :options="diskSourceOptions" />
              </n-form-item>
              <n-form-item v-if="diskSource === 'import'" label="Image impor (cloud image)" class="span-2">
                <n-select
                  v-model:value="importFileId"
                  :options="importOptions()"
                  placeholder="Pilih image cloud terunggah"
                />
              </n-form-item>
              <p v-if="diskSource === 'import' && importFiles.length === 0" class="vm-form-note span-2">
                Belum ada image impor di storage ini — unggah lewat halaman Storage (tombol Impor image), lalu muat ulang modal ini.
              </p>
              <n-form-item label="ISO instalasi (opsional)" class="span-2">
                <n-select
                  v-model:value="form.install_iso_id"
                  :options="isoOptions()"
                  clearable
                  placeholder="Tidak ada ISO, disk kosong"
                />
              </n-form-item>
              <template v-if="diskSource === 'new'">
                <n-form-item label="Ukuran disk (GB)">
                  <n-input-number v-model:value="form.disk_size_gb" :min="1" style="width: 100%" />
                </n-form-item>
                <n-form-item label="Format disk">
                  <n-select v-model:value="form.disk_format" :options="formatOptions" />
                </n-form-item>
              </template>
            </div>
            <p class="vm-form-note">Disk dibuat sebagai berkas di storage terpilih. Pilih ISO bila ingin boot installer langsung dari CD-ROM (boot order otomatis CD-ROM lalu disk); ISO diambil dari halaman Storage. Menambah disk atau NIC lain tersedia lewat API per-VM.</p>
          </n-tab-pane>

          <n-tab-pane name="jaringan" tab="Jaringan &amp; Cloud-Init">
            <div class="vm-form-grid">
              <n-form-item label="User cloud-init" class="span-2">
                <n-input v-model:value="form.ci_user" placeholder="ubuntu" />
              </n-form-item>
              <n-form-item label="Kata sandi" class="span-2">
                <n-input
                  v-model:value="form.ci_password"
                  type="password"
                  show-password-on="click"
                  placeholder="Kosongkan bila tanpa sandi"
                />
              </n-form-item>
              <p class="vm-form-note span-2">
                Kata sandi disimpan di database dan disuntikkan ke cloud-init saat VM pertama boot.
              </p>
              <n-form-item label="Autoinstall" class="span-2">
                <n-switch v-model:value="form.ci_autoinstall" />
                <span style="margin-left: 8px">Install otomatis dari seed ini saat boot dari ISO installer (butuh user terisi). Tetap perlu jawab "yes" satu kali pada prompt "Continue with autoinstall?" di console. Setelah install selesai, ubah Boot order ke "Disk saja" agar tidak mengulang installer; guided memasang ke disk terbesar.</span>
              </n-form-item>
              <n-form-item label="Kunci publik SSH" class="span-2">
                <n-input
                  v-model:value="form.ci_sshkeys"
                  type="textarea"
                  :rows="3"
                  placeholder="ssh-ed25519 AAAA... (satu kunci per baris)"
                />
              </n-form-item>
              <n-form-item label="Bridge">
                <n-input v-model:value="form.bridge" placeholder="vmbr0" />
              </n-form-item>
              <n-form-item label="VLAN Tag">
                <n-input-number v-model:value="form.vlan_tag" :min="1" :max="4094" placeholder="kosong = tanpa tag" style="width: 100%" />
              </n-form-item>
              <p class="vm-form-note span-2">
                VLAN tag memerlukan bridge VLAN-aware (vlan_filtering=1); start VM gagal dengan pesan jelas bila bridge belum VLAN-aware.
              </p>
              <n-form-item label="Firewall">
                <n-switch v-model:value="form.firewall_enabled" />
              </n-form-item>
              <n-form-item label="Mode jaringan">
                <n-select v-model:value="form.ci_net_mode" :options="netModeOptions" />
              </n-form-item>
              <template v-if="form.ci_net_mode === 'static'">
                <n-form-item label="IP + prefix">
                  <n-input v-model:value="form.ci_ip" placeholder="10.0.0.5/24" />
                </n-form-item>
                <n-form-item label="Gateway">
                  <n-input v-model:value="form.ci_gw" placeholder="10.0.0.1" />
                </n-form-item>
              </template>
              <n-form-item label="Server DNS" class="span-2">
                <n-input v-model:value="form.ci_dns_servers" placeholder="1.1.1.1, 8.8.8.8" />
              </n-form-item>
              <n-form-item label="Domain DNS" class="span-2">
                <n-input v-model:value="form.ci_dns_domain" placeholder="example.local" />
              </n-form-item>
              <n-form-item label="Paket cloud-init (pisah koma atau baris)" class="span-2">
                <n-input
                  v-model:value="form.packages"
                  type="textarea"
                  :rows="2"
                  placeholder="qemu-guest-agent"
                />
              </n-form-item>
            </div>
            <p class="vm-form-note">Paket dipasang saat VM pertama kali dinyalakan lewat cloud-init.</p>
          </n-tab-pane>
        </n-tabs>
      </n-form>
      <template #footer>
        <n-space justify="end">
          <n-button :disabled="creating" @click="showCreateModal = false">Batal</n-button>
          <n-button type="primary" :loading="creating" :disabled="!form.name.trim() || (diskSource === 'import' && importFileId == null)" @click="createVM">
            Buat VM
          </n-button>
        </n-space>
      </template>
    </n-modal>

    <n-modal v-model:show="showResizeModal" preset="card" title="Ubah ukuran disk" style="width: 420px">
      <n-form>
        <n-form-item label="Ukuran baru (GB)">
          <n-input-number v-model:value="resizeSize" :min="resizeCurrent" :max="4096" style="width: 100%" />
        </n-form-item>
        <p v-if="selected && selected.vm.status === 'stopped'" class="vm-form-note">
          Ukuran sekarang {{ resizeCurrent }} GB. VM harus berhenti; setelah start, filesystem di dalam guest perlu
          diperbesar manual (mis. <span class="mono">growpart</span> + <span class="mono">resize2fs</span>).
        </p>
        <p v-else class="vm-form-note">
          Ukuran sekarang {{ resizeCurrent }} GB. VM berjalan: ukuran host diubah online tanpa restart; filesystem
          di dalam guest perlu diperbesar manual setelah ini (mis. <span class="mono">growpart</span> +
          <span class="mono">resize2fs</span>).
        </p>
        <div v-if="resizeTask" style="margin-top: 12px">
          <div style="display: flex; justify-content: space-between; align-items: center">
            <span>Resize online… {{ resizeTask.progress_pct }}%</span>
            <n-button size="tiny" type="error" @click="cancelResize">Batalkan</n-button>
          </div>
          <n-progress :percentage="resizeTask.progress_pct" :height="10" style="margin-top: 6px" />
        </div>
      </n-form>
      <template #footer>
        <n-space justify="end">
          <n-button :disabled="resizing" @click="showResizeModal = false">Batal</n-button>
          <n-button type="primary" :loading="resizing" :disabled="resizeSize <= resizeCurrent" @click="submitResizeDisk">Simpan</n-button>
        </n-space>
      </template>
    </n-modal>

    <n-card :content-style="{ padding: 0 }" style="margin-bottom: 16px">
      <n-data-table
        :columns="columns"
        :data="vms"
        :row-key="(row: VM) => row.vmid"
        :loading="loading"
        :row-props="(row: VM) => ({ style: 'cursor: pointer', onClick: () => selectVM(row) })"
        size="small"
      >
        <template #empty>
          <n-empty description="Belum ada VM" style="padding: 24px 0" />
        </template>
      </n-data-table>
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
          <n-button size="small" :disabled="selected.vm.status !== 'stopped'" @click="showClone = !showClone">
            Clone
          </n-button>
          <n-button
            size="small"
            :disabled="selected.vm.status !== 'stopped'"
            @click="toggleTemplate"
          >
            {{ selected.vm.template ? 'Ubah jadi VM' : 'Jadikan Template' }}
          </n-button>
          <n-button size="small" type="error" @click="confirmDeleteVM">Hapus VM</n-button>
        </n-space>
      </template>
      <n-form v-if="showClone" inline style="margin-bottom: 16px" @submit.prevent="submitClone">
        <n-form-item label="Nama clone"><n-input v-model:value="cloneForm.name" placeholder="vm-klon-1" /></n-form-item>
        <n-form-item label="Storage tujuan">
          <n-select v-model:value="cloneForm.target_storage_id" :options="storageOptions()" clearable placeholder="storage asal" style="width: 240px" />
        </n-form-item>
        <n-button type="primary" attr-type="submit" :disabled="!cloneForm.name.trim()">Buat Clone</n-button>
      </n-form>
      <n-descriptions :column="3" size="small" style="margin-bottom: 16px">
        <n-descriptions-item label="Status">{{ selected.vm.status }}</n-descriptions-item>
        <n-descriptions-item label="CPU / RAM">{{ selected.vm.cores }} core · {{ selected.vm.memory_mb }} MB</n-descriptions-item>
        <n-descriptions-item label="Machine / BIOS">{{ selected.vm.machine_type }} / {{ selected.vm.bios }}</n-descriptions-item>
        <n-descriptions-item label="Boot">
          <n-select
            v-model:value="bootOrderDraft"
            :options="detailBootOrderOptions"
            size="small"
            style="width: 190px"
            :loading="bootSaving"
            @update:value="onBootOrderChange"
          />
        </n-descriptions-item>
        <n-descriptions-item label="Disk">
          <div v-for="d in selected.disks" :key="d.id" style="display: flex; align-items: center; gap: 8px">
            <span>{{ d.bus === 'ide' && d.readonly ? `CD-ROM ${d.filename}` : `${d.bus}${d.position} ${d.size_gb}G ${d.format}` }}</span>
            <n-button
              v-if="!d.readonly && auth.user?.role === 'administrator'"
              size="tiny"
              @click="openResizeDisk(d)"
            >
              Ubah ukuran
            </n-button>
          </div>
          <span v-if="selected.disks.length === 0">-</span>
        </n-descriptions-item>
        <n-descriptions-item label="NIC">{{ selected.nics.map((n) => `${n.bridge}${n.vlan_tag ? ` · VLAN ${n.vlan_tag}` : ''}`).join(', ') || '-' }}</n-descriptions-item>
        <n-descriptions-item label="Jenis">{{ selected.vm.template ? 'Template (tidak bisa di-start; clone untuk menjalankannya)' : 'VM biasa' }}</n-descriptions-item>
        <n-descriptions-item label="IP guest">{{ guestIPs() }}</n-descriptions-item>
        <n-descriptions-item label="Hostname guest">
          {{ guestInfo?.available ? guestInfo.hostname || '-' : '(guest-agent belum merespons)' }}
        </n-descriptions-item>
        <n-descriptions-item label="OS guest">{{ guestInfo?.available ? guestInfo.os_name || '-' : '(guest-agent belum merespons)' }}</n-descriptions-item>
      </n-descriptions>
      <n-text strong style="display: block; margin-bottom: 6px">Pratinjau perintah QEMU (M4)</n-text>
      <pre class="qemu-cmd">{{ qemuCommand }}</pre>
      <n-text depth="3" style="font-size: 12px">{{ qemuNote }}</n-text>
    </n-card>

    <n-card v-if="selected" title="Metrik VM" style="margin-top: 16px">
      <template #header-extra>
        <n-space align="center">
          <n-select v-model:value="metricMode" :options="metricModeOptions" size="small" style="width: 170px" @update:value="renderMetricChart" />
          <n-button size="small" @click="loadMetrics">Muat ulang</n-button>
        </n-space>
      </template>
      <n-descriptions v-if="metricLatest" :column="4" size="small" style="margin-bottom: 12px">
        <n-descriptions-item label="CPU">{{ metricLatest.cpu_percent.toFixed(1) }}%</n-descriptions-item>
        <n-descriptions-item label="Disk b/t">{{ fmtSize(metricLatest.disk_read_bps) }}/s · {{ fmtSize(metricLatest.disk_write_bps) }}/s</n-descriptions-item>
        <n-descriptions-item label="Memori">
          {{ metricLatest.mem_guest_bytes > 0 ? fmtSize(metricLatest.mem_guest_bytes) + ' (guest)' : fmtSize(metricLatest.mem_rss_bytes) + ' RSS' }}
        </n-descriptions-item>
        <n-descriptions-item label="Sampel terakhir">{{ metricLatest.ts }}</n-descriptions-item>
      </n-descriptions>
      <div ref="chartEl" style="height: 260px" />
      <n-empty v-if="metricPoints.length === 0" description="Belum ada sampel metrik — start VM untuk mulai mengumpulkan" style="padding: 16px 0" />
      <n-text depth="3" style="display: block; margin-top: 8px; font-size: 12px">
        Agent mengumpulkan tiap 10 detik (CPU dari /proc, disk dari QMP blockstats, memori dari balloon/RSS). Retensi 7 hari.
      </n-text>
    </n-card>

    <n-card v-if="selected" title="Snapshot (qcow2)" style="margin-top: 16px">
      <template #header-extra>
        <n-button size="small" @click="refreshSnapshots">Muat ulang</n-button>
      </template>
      <n-form inline style="margin-bottom: 12px" @submit.prevent="createSnapshot">
        <n-form-item label="Nama"><n-input v-model:value="snapForm.name" placeholder="base" /></n-form-item>
        <n-form-item label="Deskripsi"><n-input v-model:value="snapForm.description" placeholder="(opsional)" style="width: 200px" /></n-form-item>
        <n-button
          type="primary"
          attr-type="submit"
          :disabled="!snapForm.name.trim() || selected.vm.status === 'paused'"
        >
          Buat Snapshot
        </n-button>
      </n-form>
      <n-data-table :columns="snapshotColumns" :data="snapshots" :row-key="(row: VMSnapshot) => row.id" size="small" />
      <n-empty v-if="snapshots.length === 0" description="Belum ada snapshot pada VM ini" style="padding: 20px 0" />
      <n-text depth="3" style="display: block; margin-top: 10px; font-size: 12px">
        Snapshot internal qcow2: saat VM running dibuat live via QMP (guest filesystem dibekukan bila guest-agent tersedia;
        tanpa guest-agent snapshot hanya konsisten di level block). Rollback & hapus snapshot tetap membutuhkan VM stopped.
        Semua aksi berjalan sebagai task (halaman Tasks).
      </n-text>
    </n-card>

    <n-card v-if="selected" title="Backup & Restore (VM stopped)" style="margin-top: 16px">
      <template #header-extra>
        <n-button size="small" @click="refreshBackups">Muat ulang</n-button>
      </template>
      <n-form inline style="margin-bottom: 12px" @submit.prevent="createBackup">
        <n-form-item label="Storage tujuan">
          <n-select v-model:value="backupStorageId" :options="storageOptions()" style="width: 260px" />
        </n-form-item>
        <n-button
          type="primary"
          attr-type="submit"
          :disabled="backupStorageId == null || selected.vm.status !== 'stopped'"
        >
          Buat Backup
        </n-button>
      </n-form>

      <n-form v-if="restoreFor" inline style="margin-bottom: 12px" @submit.prevent="submitRestore">
        <n-alert type="info" style="margin-bottom: 10px">
          Restore arsip: {{ restoreFor }}
        </n-alert>
        <n-form-item label="Nama VM baru"><n-input v-model:value="restoreForm.name" placeholder="vm-restore-1" /></n-form-item>
        <n-form-item label="Storage tujuan">
          <n-select v-model:value="restoreForm.target_storage_id" :options="storageOptions()" clearable placeholder="storage backup" style="width: 240px" />
        </n-form-item>
        <n-button type="primary" attr-type="submit" :disabled="!restoreForm.name.trim()">Jalankan Restore</n-button>
        <n-button @click="restoreFor = null">Batal</n-button>
      </n-form>

      <n-data-table :columns="backupColumns" :data="backups" :row-key="(row: Backup) => row.id" size="small" />
      <n-empty v-if="backups.length === 0" description="Belum ada backup untuk VM ini" style="padding: 20px 0" />
      <n-text depth="3" style="display: block; margin-top: 10px; font-size: 12px">
        Backup v1: arsip penuh (metadata.json + disk qcow2) saat VM stopped.
      </n-text>

      <n-text strong style="display: block; margin: 20px 0 10px">Jadwal Backup</n-text>
      <n-form inline style="margin-bottom: 12px" @submit.prevent="createSchedule">
        <n-form-item label="Storage">
          <n-select v-model:value="scheduleForm.storage_id" :options="storageOptions()" style="width: 240px" />
        </n-form-item>
        <n-form-item label="Cron">
          <n-input v-model:value="scheduleForm.cron" placeholder="0 3 * * *" style="width: 150px" />
        </n-form-item>
        <n-form-item label="Keep">
          <n-input-number v-model:value="scheduleForm.keep" :min="0" style="width: 90px" />
        </n-form-item>
        <n-form-item label="Aktif"><n-switch v-model:value="scheduleForm.enabled" /></n-form-item>
        <n-button type="primary" attr-type="submit" :disabled="scheduleForm.storage_id == null || !scheduleForm.cron.trim()">
          Buat Jadwal
        </n-button>
      </n-form>
      <n-data-table :columns="scheduleColumns" :data="schedules" :row-key="(row: BackupSchedule) => row.id" size="small" />
      <n-empty v-if="schedules.length === 0" description="Belum ada jadwal backup pada VM ini" style="padding: 16px 0" />
      <n-text depth="3" style="display: block; margin-top: 10px; font-size: 12px">
        Format cron 5 kolom (menit jam tgl bulan hari-minggu), cth. <code>0 3 * * *</code> = tiap hari 03:00.
        Keep = jumlah arsip sukses jadwal ini yang dipertahankan (arsip lebih tua dihapus otomatis; 0 = semua).
        Backup terjadwal hanya jalan saat VM stopped — bila VM hidup pada waktunya, jadwal dilewati dan dijadwalkan ulang periode berikutnya.
      </n-text>
    </n-card>

    <n-card v-if="selected" title="Firewall (iptables per-tap)" style="margin-top: 16px">
      <template #header-extra>
        <n-space align="center">
          <n-text depth="3">Aktif:</n-text>
          <n-switch :value="!!selected.vm.firewall_enabled" @update:value="(v: boolean) => onFirewallToggle(v)" />
          <n-button size="small" @click="refreshFirewallRules">Muat ulang</n-button>
        </n-space>
      </template>
      <n-form inline style="margin-bottom: 12px" @submit.prevent="createFirewallRule">
        <n-form-item label="Arah"><n-select v-model:value="fwForm.direction" :options="fwDirectionOptions" style="width: 120px" /></n-form-item>
        <n-form-item label="Aksi"><n-select v-model:value="fwForm.action" :options="fwActionOptions" style="width: 110px" /></n-form-item>
        <n-form-item label="Protokol"><n-select v-model:value="fwForm.protocol" :options="fwProtocolOptions" style="width: 110px" /></n-form-item>
        <n-form-item label="Source/Dest"><n-input v-model:value="fwForm.source" placeholder="10.0.0.0/24 (kosong = semua)" style="width: 170px" /></n-form-item>
        <n-form-item label="Port tujuan"><n-input v-model:value="fwForm.dest_port" placeholder="22 / 8000-8010" style="width: 140px" /></n-form-item>
        <n-form-item label="Komentar"><n-input v-model:value="fwForm.comment" placeholder="(opsional)" style="width: 150px" /></n-form-item>
        <n-button type="primary" attr-type="submit">Tambah Aturan</n-button>
      </n-form>
      <n-data-table :columns="fwColumns" :data="fwRules" :row-key="(row: FirewallRule) => row.id" size="small" />
      <n-empty v-if="fwRules.length === 0" description="Belum ada aturan firewall" style="padding: 20px 0" />
      <n-text depth="3" style="display: block; margin-top: 10px; font-size: 12px">
        Bila firewall aktif, inbound ke VM yang tidak cocok aturan accept akan di-drop (outbound tetap lolos kecuali ada aturan drop).
        Aturan diterapkan agent pada tap VM saat start / saat toggle; mode jaringan user-mode atau bridge-helper tidak bisa menerapkan per-tap
        (agent mencatat peringatan di log task). Ubah aturan pada VM berjalan memerlukan toggle off/on untuk menerapkan ulang.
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

/* Grid kolom form di dalam modal Buat VM */
.vm-form-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 14px 16px;
  padding-top: 6px;
}
.vm-form-grid .span-2 { grid-column: span 2; }
.vm-form-grid :deep(.n-form-item) { margin-bottom: 0; }
.vm-form-note {
  margin: 14px 0 0;
  font-size: 12px;
  color: var(--color-muted-foreground);
}
@media (max-width: 560px) {
  .vm-form-grid { grid-template-columns: 1fr; }
  .vm-form-grid .span-2 { grid-column: span 1; }
}
.toolbar-note {
  font-size: 12.5px;
  color: var(--color-muted-foreground);
}

.qemu-cmd {
  margin: 0 0 8px;
  padding: 12px;
  overflow-x: auto;
  background: var(--color-surface-sunken);
  border: 1px solid var(--color-border-subtle);
  border-radius: var(--radius-md);
  font-family: var(--font-mono);
  font-size: 12px;
  line-height: 1.6;
  white-space: pre-wrap;
  word-break: break-all;
  color: var(--color-foreground-secondary);
}
</style>
