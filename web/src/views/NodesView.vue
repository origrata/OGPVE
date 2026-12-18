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
import AppIcon from '../components/AppIcon.vue'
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
    width: 360,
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
    <n-alert v-if="error" type="error" :show-icon="false" style="margin-bottom: 16px">
      {{ error }}
    </n-alert>

    <n-card title="Daftarkan node" size="small" style="margin-bottom: 16px">
      <template #header-extra>
        <span class="form-hint">Agent biasanya mendaftarkan diri sendiri lewat heartbeat. Form ini untuk node yang tidak bisa self-register.</span>
      </template>
      <n-form class="register-form" @submit.prevent="createNode">
        <n-form-item label="Hostname">
          <n-input v-model:value="createForm.hostname" placeholder="node-1" />
        </n-form-item>
        <n-form-item label="Agent URL">
          <n-input v-model:value="createForm.agent_url" placeholder="http://node-1:8081" />
        </n-form-item>
        <n-form-item label=" " label-style="width: 1px">
          <n-button type="primary" attr-type="submit">
            <template #icon><AppIcon name="plus" :size="15" /></template>
            Daftarkan Node
          </n-button>
        </n-form-item>
      </n-form>
    </n-card>

    <n-card :bordered="true" :content-style="{ padding: 0 }">
      <template #header-extra>
        <span class="count-chip mono">{{ nodes.length }} node</span>
      </template>
      <n-data-table :columns="columns" :data="nodes" :loading="loading" :row-key="(row: Node) => row.id" />
    </n-card>
  </AppLayout>
</template>

<style scoped>
.register-form {
  display: grid;
  grid-template-columns: minmax(160px, 1fr) minmax(220px, 1.4fr) auto;
  gap: 12px;
  align-items: end;
}
.register-form :deep(.n-form-item) { margin-bottom: 0; }
.form-hint {
  font-size: 12px;
  color: var(--color-muted-foreground);
}
.count-chip {
  padding: 3px 10px;
  border: 1px solid var(--color-border-subtle);
  border-radius: 999px;
  background: rgba(148, 163, 184, 0.08);
  font-size: 11px;
  color: var(--color-muted-foreground);
}
@media (max-width: 760px) {
  .register-form { grid-template-columns: 1fr; }
}
</style>
