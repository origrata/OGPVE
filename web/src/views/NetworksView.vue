<script setup lang="ts">
import { computed, h, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import {
  NAlert,
  NButton,
  NCard,
  NDataTable,
  NEmpty,
  NForm,
  NFormItem,
  NInput,
  NModal,
  NSelect,
  NSwitch,
  NTag,
  NText,
  useMessage,
  type DataTableColumns,
} from 'naive-ui'
import AppLayout from '../layouts/AppLayout.vue'
import AppIcon from '../components/AppIcon.vue'
import { useAuthStore } from '../stores/auth'
import { api, type BridgeInfo, type InterfaceInfo } from '../api/client'

const message = useMessage()
const auth = useAuthStore()

const bridges = ref<BridgeInfo[]>([])
const interfaces = ref<InterfaceInfo[]>([])
const backend = ref('')
const loading = ref(false)
const error = ref('')
const taskError = ref('')

const canModify = computed(() => auth.user?.role === 'administrator')
const nmSupported = computed(() => backend.value === 'networkmanager')
const canConfigure = computed(() => canModify.value && nmSupported.value)

const columns: DataTableColumns<BridgeInfo> = [
  {
    title: 'Bridge',
    key: 'name',
    render: (row) => h('span', { class: 'mono' }, row.name),
  },
  {
    title: 'VLAN-aware',
    key: 'vlan_filtering',
    width: 110,
    render: (row) =>
      h(
        NTag,
        { size: 'small', type: row.vlan_filtering ? 'success' : 'default' },
        { default: () => (row.vlan_filtering ? 'Ya' : 'Tidak') },
      ),
  },
  {
    title: 'Port',
    key: 'ports',
    render: (row) =>
      row.ports && row.ports.length ? row.ports.map((p) => p.name).join(', ') : '-',
  },
  {
    title: 'VLAN',
    key: 'vlans',
    render: (row) => {
      if (!row.ports || row.ports.length === 0) return '-'
      const parts: string[] = []
      for (const p of row.ports) {
        for (const v of p.vlans ?? []) {
          const flags = [v.pvid ? 'pvid' : '', v.untagged ? 'untagged' : ''].filter(Boolean).join(', ')
          parts.push(`${p.name}: vid ${v.vid}${flags ? ` (${flags})` : ''}`)
        }
      }
      return parts.length ? parts.join(' · ') : '— (tanpa entri VLAN)'
    },
  },
  {
    title: 'VM',
    key: 'vms',
    render: (row) =>
      row.vms && row.vms.length ? row.vms.map((v) => `${v.vmid} · ${v.name}`).join(', ') : '-',
  },
  {
    title: 'Aksi',
    key: 'actions',
    width: 90,
    render: (row) => {
      if (!canConfigure.value) return '-'
      return h(
        NButton,
        {
          size: 'small',
          tertiary: true,
          type: 'error',
          onClick: () => requestDelete(row),
        },
        { default: () => 'Hapus' },
      )
    },
  },
]

const ifaceColumns: DataTableColumns<InterfaceInfo> = [
  {
    title: 'Interface',
    key: 'name',
    render: (row) => h('span', { class: 'mono' }, row.name),
  },
  {
    title: 'Jenis',
    key: 'type',
    width: 110,
    render: (row) => {
      const labels: Record<string, string> = {
        ethernet: 'Ethernet',
        wireless: 'Wi-Fi',
        bridge: 'Bridge',
        other: 'Lainnya',
      }
      return h(
        NTag,
        { size: 'small', type: row.type === 'wireless' ? 'info' : row.type === 'bridge' ? 'success' : 'default' },
        { default: () => labels[row.type] ?? row.type },
      )
    },
  },
  { title: 'MAC', key: 'mac', render: (row) => row.mac || '-' },
  { title: 'State', key: 'operstate', render: (row) => row.operstate || '-' },
  {
    title: 'IPv4',
    key: 'ipv4',
    render: (row) => (row.ipv4 && row.ipv4.length ? row.ipv4.join(', ') : '-'),
  },
  {
    title: 'Wi-Fi / Profil NM',
    key: 'ssid',
    render: (row) => row.ssid || row.connection || '-',
  },
  {
    title: 'Port bridge',
    key: 'bridge_port_of',
    render: (row) => row.bridge_port_of || '-',
  },
]

async function loadAll() {
  loading.value = true
  error.value = ''
  try {
    const res = await api.networks()
    bridges.value = res.bridges ?? []
    interfaces.value = res.interfaces ?? []
    backend.value = res.backend ?? ''
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memuat networks'
  } finally {
    loading.value = false
  }
}

onMounted(() => void loadAll())

// --- Buat bridge: form → konfirmasi → task (pola polling sama dengan resize disk) ---
const showCreateModal = ref(false)
const createStage = ref<'form' | 'confirm'>('form')
const submitting = ref(false)
const form = reactive({
  name: 'vmbr1',
  port: null as string | null,
  vlan_aware: false,
})

const portOptions = computed(() =>
  interfaces.value
    .filter((i) => i.type === 'ethernet' || i.type === 'wireless')
    .map((i) => ({
      label:
        `${i.name} · ${i.type === 'wireless' ? 'Wi-Fi' : 'Ethernet'}` +
        (i.ssid ? ` · ${i.ssid}` : '') +
        ` · ${i.operstate || '-'}` +
        (i.bridge_port_of ? ` · sudah port ${i.bridge_port_of}` : ''),
      value: i.name,
      disabled: !!i.bridge_port_of,
    })),
)

const selectedPort = computed(() => interfaces.value.find((i) => i.name === form.port) ?? null)

function defaultBridgeName(): string {
  const used = new Set(bridges.value.map((b) => b.name))
  if (!used.has('vmbr1')) return 'vmbr1'
  if (!used.has('vmbr0')) return 'vmbr0'
  return ''
}

function openCreate() {
  form.name = defaultBridgeName()
  form.port = null
  form.vlan_aware = false
  createStage.value = 'form'
  showCreateModal.value = true
}

function goConfirmCreate() {
  if (!/^vmbr\d+$/.test(form.name.trim())) {
    message.error('Nama bridge harus berbentuk vmbr<angka> (mis. vmbr1)')
    return
  }
  if (!form.port) {
    message.error('Pilih port/interface uplink dulu')
    return
  }
  createStage.value = 'confirm'
}

let pollTimer: ReturnType<typeof setInterval> | null = null
let pollCount = 0

function stopPolling() {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

async function describeTaskError(taskId: string, fallback: string): Promise<string> {
  try {
    const { logs } = await api.taskLogs(taskId)
    const errors = logs.filter((l) => l.level === 'error')
    if (errors.length) return errors[errors.length - 1].message
  } catch {
    // Abaikan: fallback ke error task.
  }
  return fallback
}

function startPolling(taskId: string, successText: string) {
  stopPolling()
  pollCount = 0
  pollTimer = setInterval(async () => {
    pollCount++
    try {
      const t = await api.getTask(taskId)
      if (t.status === 'success') {
        stopPolling()
        message.success(successText)
        void loadAll()
      } else if (t.status === 'error') {
        stopPolling()
        taskError.value = await describeTaskError(taskId, t.error || 'Task bridge gagal')
        message.error('Task bridge gagal — lihat detail di bawah / halaman Tasks')
        void loadAll()
      } else if (t.status === 'cancelled') {
        stopPolling()
        message.warning('Task bridge dibatalkan')
        void loadAll()
      } else if (pollCount > 45) {
        stopPolling()
        message.warning('Task masih berjalan — pantau di halaman Tasks, lalu Muat ulang')
      }
    } catch {
      // Polling sesaat gagal; coba lagi interval berikutnya.
    }
  }, 2000)
}

onBeforeUnmount(stopPolling)

async function confirmCreate() {
  submitting.value = true
  try {
    const task = await api.createNetworkBridge({
      name: form.name.trim(),
      port: form.port ?? '',
      vlan_aware: form.vlan_aware,
    })
    showCreateModal.value = false
    message.info(`Membuat bridge ${form.name}… (task ${task.id})`)
    startPolling(task.id, `Bridge ${form.name} berhasil dibuat`)
  } catch (e) {
    message.error(e instanceof Error ? e.message : 'Gagal membuat bridge')
  } finally {
    submitting.value = false
  }
}

// --- Hapus bridge ---
const showDeleteModal = ref(false)
const deleteTarget = ref('')

function requestDelete(row: BridgeInfo) {
  if (row.vms && row.vms.length > 0) {
    message.error(`Bridge ${row.name} masih dipakai VM: ${row.vms.map((v) => `${v.vmid} · ${v.name}`).join(', ')}`)
    return
  }
  deleteTarget.value = row.name
  showDeleteModal.value = true
}

async function confirmDelete() {
  submitting.value = true
  try {
    const task = await api.deleteNetworkBridge(deleteTarget.value)
    showDeleteModal.value = false
    message.info(`Menghapus bridge ${deleteTarget.value}… (task ${task.id})`)
    startPolling(task.id, `Bridge ${deleteTarget.value} berhasil dihapus`)
  } catch (e) {
    message.error(e instanceof Error ? e.message : 'Gagal menghapus bridge')
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <AppLayout>
    <n-alert v-if="error" type="error" :title="error" style="margin-bottom: 16px" />
    <n-alert
      v-if="backend && backend !== 'networkmanager'"
      type="warning"
      title="Backend jaringan bukan NetworkManager"
      style="margin-bottom: 16px"
    >
      Terdeteksi backend <b>{{ backend }}</b> — daftar interface tetap ditampilkan, tetapi konfigurasi bridge dari UI
      baru didukung di host NetworkManager.
    </n-alert>
    <n-alert
      v-if="taskError"
      type="error"
      title="Task bridge terakhir gagal"
      closable
      style="margin-bottom: 16px"
      @close="taskError = ''"
    >
      {{ taskError }}
    </n-alert>

    <div class="page-toolbar">
      <span class="toolbar-note">{{ bridges.length }} bridge terdaftar · {{ interfaces.length }} interface</span>
      <n-space>
        <n-button
          v-if="canModify"
          size="small"
          type="primary"
          :disabled="!nmSupported"
          @click="openCreate"
        >
          Buat Bridge
        </n-button>
        <n-button size="small" :loading="loading" @click="loadAll">
          <template #icon><AppIcon name="refresh" :size="15" /></template>
          Muat ulang
        </n-button>
      </n-space>
    </div>

    <n-card title="Bridges" style="margin-bottom: 16px">
      <n-data-table
        :columns="columns"
        :data="bridges"
        :row-key="(row: BridgeInfo) => row.name"
        :loading="loading"
        size="small"
      />
      <n-empty
        v-if="!loading && bridges.length === 0"
        description="Belum ada bridge di host ini — klik Buat Bridge untuk membuatnya dari interface yang tersedia."
        style="padding: 24px 0"
      />
      <n-text depth="3" style="display: block; margin-top: 12px; font-size: 12px">
        Buat/Hapus berjalan sebagai task agent (NetworkManager) dan bisa rollback otomatis bila gagal. VLAN tag NIC
        diatur di halaman VMs (tab Jaringan).
      </n-text>
    </n-card>

    <n-card title="Interfaces Host">
      <n-data-table
        :columns="ifaceColumns"
        :data="interfaces"
        :row-key="(row: InterfaceInfo) => row.name"
        :loading="loading"
        size="small"
      />
      <n-empty
        v-if="!loading && interfaces.length === 0"
        description="Tidak ada interface terdeteksi dari agent."
        style="padding: 24px 0"
      />
    </n-card>

    <n-modal
      v-model:show="showCreateModal"
      preset="card"
      :title="createStage === 'form' ? 'Buat Bridge' : 'Konfirmasi Buat Bridge'"
      :style="{ width: 'min(520px, calc(100vw - 2rem))' }"
      :mask-closable="!submitting"
      :closable="!submitting"
    >
      <template v-if="createStage === 'form'">
        <n-form label-placement="top">
          <n-form-item label="Nama bridge">
            <n-input v-model:value="form.name" placeholder="vmbr1" />
          </n-form-item>
          <n-form-item label="Port / interface uplink">
            <n-select
              v-model:value="form.port"
              :options="portOptions"
              placeholder="Pilih interface Ethernet/Wi-Fi…"
              style="width: 100%"
            />
          </n-form-item>
          <n-form-item label="VLAN-aware">
            <n-switch v-model:value="form.vlan_aware" />
            <n-text depth="3" style="margin-left: 10px; font-size: 12px">
              Aktifkan bila bridge harus meneruskan VLAN tag per-NIC VM (802.1Q).
            </n-text>
          </n-form-item>
        </n-form>
        <n-text depth="3" style="font-size: 12px">
          Alamat IPv4 bridge diambil via DHCP dari jaringan port tersebut. Untuk Wi-Fi, profil NM yang sedang
          terhubung dipakai ulang (tidak ada password baru yang diminta).
        </n-text>
        <div class="modal-actions">
          <n-button :disabled="submitting" @click="showCreateModal = false">Batal</n-button>
          <n-button type="primary" :disabled="submitting" @click="goConfirmCreate">Lanjut</n-button>
        </div>
      </template>
      <template v-else>
        <div class="confirm-lines">
          <div>Nama bridge: <b class="mono">{{ form.name }}</b></div>
          <div>
            Port: <b class="mono">{{ form.port }}</b>
            <span v-if="selectedPort?.ssid"> · SSID {{ selectedPort.ssid }}</span>
          </div>
          <div>VLAN-aware: {{ form.vlan_aware ? 'Ya' : 'Tidak' }}</div>
          <div>IPv4 bridge: DHCP</div>
        </div>
        <n-alert v-if="selectedPort?.type === 'wireless'" type="warning" style="margin-top: 12px">
          Wi-Fi membutuhkan mode 4-address (WDS) yang didukung driver dan access point. Task akan menguji DHCP
          untuk MAC VM dan otomatis rollback bila access point menolaknya.
        </n-alert>
        <n-alert v-if="selectedPort && (selectedPort.ipv4?.length ?? 0) > 0" type="warning" style="margin-top: 12px">
          Interface ini sedang memegang alamat host ({{ selectedPort.ipv4?.join(', ') }}). Alamat host akan pindah
          ke bridge; koneksi panel dapat terputus sesaat.
        </n-alert>
        <div class="modal-actions">
          <n-button :disabled="submitting" @click="createStage = 'form'">Kembali</n-button>
          <n-button type="primary" :loading="submitting" :disabled="submitting" @click="confirmCreate">
            Buat Bridge
          </n-button>
        </div>
      </template>
    </n-modal>

    <n-modal
      v-model:show="showDeleteModal"
      preset="card"
      title="Hapus Bridge"
      :style="{ width: 'min(440px, calc(100vw - 2rem))' }"
      :mask-closable="!submitting"
      :closable="!submitting"
    >
      <n-text>
        Hapus bridge <b class="mono">{{ deleteTarget }}</b>? Port-portnya dikembalikan menjadi interface standalone
        (profil NetworkManager aslinya diaktifkan lagi bila ada).
      </n-text>
      <div class="modal-actions">
        <n-button :disabled="submitting" @click="showDeleteModal = false">Batal</n-button>
        <n-button type="error" :loading="submitting" :disabled="submitting" @click="confirmDelete">
          Hapus Bridge
        </n-button>
      </div>
    </n-modal>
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
.modal-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 20px;
}
.confirm-lines {
  display: flex;
  flex-direction: column;
  gap: 6px;
  font-size: 13.5px;
}
</style>
