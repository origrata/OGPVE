<script setup lang="ts">
import { h, onMounted, ref } from 'vue'
import { NAlert, NButton, NCard, NDataTable, NEmpty, NTag, type DataTableColumns } from 'naive-ui'
import AppLayout from '../layouts/AppLayout.vue'
import { api, type AuditEntry } from '../api/client'

const entries = ref<AuditEntry[]>([])
const loading = ref(false)
const error = ref('')

const columns: DataTableColumns<AuditEntry> = [
  { title: 'Waktu (UTC)', key: 'created_at', width: 180 },
  { title: 'User', key: 'username', width: 140 },
  { title: 'Aksi', key: 'action', ellipsis: { tooltip: true } },
  { title: 'Target', key: 'target', ellipsis: { tooltip: true } },
  {
    title: 'Hasil',
    key: 'result',
    width: 100,
    render: (row) =>
      h(NTag, { size: 'small', type: row.result === 'success' ? 'success' : 'error' }, { default: () => row.result }),
  },
  { title: 'IP', key: 'ip', width: 140 },
]

async function load() {
  loading.value = true
  error.value = ''
  try {
    const { audit } = await api.listAudit(200)
    entries.value = audit
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memuat audit log'
  } finally {
    loading.value = false
  }
}

onMounted(() => void load())
</script>

<template>
  <AppLayout>
    <n-alert v-if="error" type="error" :title="error" style="margin-bottom: 16px" />
    <n-card title="Audit Log">
      <template #header-extra>
        <n-button size="small" :loading="loading" @click="load">Muat ulang</n-button>
      </template>
      <n-data-table :columns="columns" :data="entries" :row-key="(row: AuditEntry) => row.id" :loading="loading" size="small" />
      <n-empty v-if="!loading && entries.length === 0" description="Belum ada entri audit" style="padding: 24px 0" />
    </n-card>
  </AppLayout>
</template>
