<script setup lang="ts">
import { h, onMounted, ref } from 'vue'
import {
  NAlert,
  NButton,
  NCard,
  NDataTable,
  NEmpty,
  NTag,
  NText,
  type DataTableColumns,
} from 'naive-ui'
import AppLayout from '../layouts/AppLayout.vue'
import AppIcon from '../components/AppIcon.vue'
import { api, type BridgeInfo } from '../api/client'

const bridges = ref<BridgeInfo[]>([])
const loading = ref(false)
const error = ref('')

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
]

async function loadAll() {
  loading.value = true
  error.value = ''
  try {
    const res = await api.networks()
    bridges.value = res.bridges ?? []
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memuat networks'
  } finally {
    loading.value = false
  }
}

onMounted(() => void loadAll())
</script>

<template>
  <AppLayout>
    <n-alert v-if="error" type="error" :title="error" style="margin-bottom: 16px" />

    <div class="page-toolbar">
      <span class="toolbar-note">{{ bridges.length }} bridge terdaftar</span>
      <n-space>
        <n-button size="small" :loading="loading" @click="loadAll">
          <template #icon><AppIcon name="refresh" :size="15" /></template>
          Muat ulang
        </n-button>
      </n-space>
    </div>

    <n-card title="Bridges">
      <n-data-table
        :columns="columns"
        :data="bridges"
        :row-key="(row: BridgeInfo) => row.name"
        :loading="loading"
        size="small"
      />
      <n-empty
        v-if="!loading && bridges.length === 0"
        description="Belum ada bridge di host ini — installer node membuat vmbr0; di host dev (mode user/NAT) wajar kosong."
        style="padding: 24px 0"
      />
      <n-text depth="3" style="display: block; margin-top: 12px; font-size: 12px">
        Read-only — manajemen bridge/trunk (netplan) di luar OGPVE; VLAN tag NIC diatur di halaman VMs (tab Jaringan).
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
</style>
