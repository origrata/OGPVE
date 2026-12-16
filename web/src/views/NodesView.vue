<script setup lang="ts">
import { h, onMounted, reactive, ref } from 'vue'
import {
  NAlert,
  NButton,
  NCard,
  NDataTable,
  NForm,
  NFormItem,
  NInput,
  NSpace,
  NTag,
  useDialog,
  useMessage,
  type DataTableColumns,
} from 'naive-ui'
import AppLayout from '../layouts/AppLayout.vue'
import { api, type Node } from '../api/client'

const dialog = useDialog()
const message = useMessage()

const nodes = ref<Node[]>([])
const loading = ref(false)
const error = ref('')
const createForm = reactive({ hostname: '', agent_url: '' })

const columns: DataTableColumns<Node> = [
  { title: 'Hostname', key: 'hostname', width: 160 },
  {
    title: 'Agent URL',
    key: 'agent_url',
    ellipsis: { tooltip: true },
  },
  {
    title: 'Status',
    key: 'online',
    width: 100,
    render: (row) => (row.online ? h(NTag, { size: 'small', type: 'success' }, { default: () => 'online' }) : h(NTag, { size: 'small', type: 'default' }, { default: () => 'offline' })),
  },
  {
    title: 'Enabled',
    key: 'enabled',
    width: 100,
    render: (row) => h(NTag, { size: 'small', type: row.enabled ? 'success' : 'default' }, { default: () => (row.enabled ? 'aktif' : 'nonaktif') }),
  },
  {
    title: 'Aksi',
    key: 'actions',
    width: 300,
    render: (row) =>
      h(NSpace, null, {
        default: () => [
          h(NButton, { size: 'tiny', onClick: () => void refreshNode(row.hostname) }, { default: () => 'Refresh' }),
          h(NButton, { size: 'tiny', onClick: () => void inventoryRefresh(row.hostname) }, { default: () => 'Inventaris' }),
          h(NButton, { size: 'tiny', onClick: () => void toggleEnabled(row) }, { default: () => (row.enabled ? 'Nonaktifkan' : 'Aktifkan') }),
          h(NButton, { size: 'tiny', type: 'error', onClick: () => confirmDelete(row) }, { default: () => 'Hapus' }),
        ],
      }),
  },
]

async function load() {
  loading.value = true
  error.value = ''
  try {
    const { nodes: list } = await api.listNodes()
    nodes.value = list
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memuat node'
  } finally {
    loading.value = false
  }
}

async function createNode() {
  error.value = ''
  if (!createForm.hostname.trim() || !createForm.agent_url.trim()) {
    error.value = 'hostname dan agent_url wajib diisi'
    return
  }
  try {
    await api.createNode({ hostname: createForm.hostname.trim(), agent_url: createForm.agent_url.trim() })
    message.success('Node dibuat')
    createForm.hostname = ''
    createForm.agent_url = ''
    await load()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal membuat node'
  }
}

async function refreshNode(hostname: string) {
  try {
    await api.refreshNode(hostname)
    message.success(`Node ${hostname} di-refresh`)
    await load()
  } catch (e) {
    message.error(e instanceof Error ? e.message : `Node ${hostname} tidak dapat di-refresh`)
  }
}

async function inventoryRefresh(hostname: string) {
  try {
    await api.refreshNodeInventory(hostname)
    message.success(`Inventaris node ${hostname} diantrekan`)
  } catch (e) {
    message.error(e instanceof Error ? e.message : `Node ${hostname} tidak dapat dipantau`)
  }
}

async function toggleEnabled(row: Node) {
  error.value = ''
  try {
    await api.updateNode(row.hostname, { enabled: !row.enabled })
    message.success(`Node ${row.hostname} ${row.enabled ? 'dinonaktifkan' : 'diaktifkan'}`)
    await load()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal mengubah status node'
  }
}

function confirmDelete(row: Node) {
  dialog.warning({
    title: `Hapus node ${row.hostname}`,
    content: `Hapus registrasi node ${row.hostname}?`,
    positiveText: 'Hapus',
    negativeText: 'Batal',
    onPositiveClick: async () => {
      try {
        await api.deleteNode(row.hostname)
        message.success('Node terhapus')
        await load()
      } catch (e) {
        message.error(e instanceof Error ? e.message : 'Gagal menghapus node')
      }
    },
  })
}

onMounted(() => {
  void load()
})
</script>

<template>
  <AppLayout>
    <n-card :bordered="true">
      <n-form :show-label="false" @submit:prevent="createNode">
        <n-space>
          <n-form-item label="Hostname" style="width: 180px">
            <n-input v-model:value="createForm.hostname" placeholder="node-1" />
          </n-form-item>
          <n-form-item label="Agent URL" style="width: 260px">
            <n-input v-model:value="createForm.agent_url" placeholder="http://localhost:8080" />
          </n-form-item>
          <n-form-item label="">
            <n-button type="primary" @click="createNode">Daftarkan Node</n-button>
          </n-form-item>
        </n-space>
      </n-form>
    </n-card>

    <n-alert v-if="error" type="error" :show-icon="false" style="margin-top: 16px">
      {{ error }}
    </n-alert>

    <n-card :bordered="true" style="margin-top: 16px">
      <n-data-table :columns="columns" :data="nodes" :loading="loading" />
    </n-card>
  </AppLayout>
</template>
