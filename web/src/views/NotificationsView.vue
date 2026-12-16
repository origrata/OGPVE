<script setup lang="ts">
import { h, onMounted, reactive, ref } from 'vue'
import {
  NAlert,
  NButton,
  NCard,
  NDataTable,
  NEmpty,
  NForm,
  NFormItem,
  NInput,
  NSpace,
  NSwitch,
  NTag,
  NText,
  useDialog,
  useMessage,
  type DataTableColumns,
} from 'naive-ui'
import AppLayout from '../layouts/AppLayout.vue'
import { api, type NotificationDelivery, type NotificationHook } from '../api/client'
import { useAuthStore } from '../stores/auth'

const dialog = useDialog()
const message = useMessage()
const auth = useAuthStore()

const hooks = ref<NotificationHook[]>([])
const deliveries = ref<NotificationDelivery[]>([])
const loading = ref(false)
const error = ref('')
const form = reactive({ name: '', url: '', events: '*', secret: '', enabled: true })

const canManage = () => auth.user?.role !== 'viewer'

const hookColumns: DataTableColumns<NotificationHook> = [
  { title: 'Nama', key: 'name', width: 160 },
  { title: 'URL', key: 'url', ellipsis: { tooltip: true } },
  { title: 'Event', key: 'events', width: 200 },
  {
    title: 'Secret',
    key: 'has_secret',
    width: 90,
    render: (row) =>
      h(NTag, { size: 'small', type: row.has_secret ? 'info' : 'default' }, { default: () => (row.has_secret ? 'HMAC' : '-') }),
  },
  {
    title: 'Aktif',
    key: 'enabled',
    width: 90,
    render: (row) =>
      h(NSwitch, {
        value: row.enabled,
        disabled: !canManage(),
        onUpdateValue: (v: boolean) => void toggleHook(row, v),
      }),
  },
  {
    title: 'Aksi',
    key: 'actions',
    width: 100,
    render: (row) =>
      canManage()
        ? h(NButton, { size: 'tiny', type: 'error', onClick: () => confirmDelete(row) }, { default: () => 'Hapus' })
        : '-',
  },
]

const deliveryColumns: DataTableColumns<NotificationDelivery> = [
  { title: 'Waktu', key: 'created_at', width: 180 },
  { title: 'Hook', key: 'hook_name', width: 150 },
  { title: 'Event', key: 'event', width: 160 },
  {
    title: 'HTTP',
    key: 'status_code',
    width: 80,
    render: (row) =>
      h(NTag, { size: 'small', type: row.status_code >= 200 && row.status_code < 300 ? 'success' : 'error' }, { default: () => row.status_code || 'gagal' }),
  },
  { title: 'Error', key: 'error', ellipsis: { tooltip: true }, render: (row) => row.error || '-' },
]

async function load() {
  loading.value = true
  error.value = ''
  try {
    const [h, d] = await Promise.all([api.listHooks(), api.listDeliveries(100)])
    hooks.value = h.hooks
    deliveries.value = d.deliveries
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memuat notifikasi'
  } finally {
    loading.value = false
  }
}

async function createHook() {
  error.value = ''
  try {
    await api.createHook({
      name: form.name.trim(),
      url: form.url.trim(),
      events: form.events.trim() || '*',
      secret: form.secret.trim() || undefined,
      enabled: form.enabled,
    })
    message.success('Hook dibuat')
    form.name = ''
    form.url = ''
    form.secret = ''
    await load()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal membuat hook'
  }
}

async function toggleHook(row: NotificationHook, enabled: boolean) {
  error.value = ''
  try {
    // Secret tidak dikirim -> backend mempertahankan secret lama.
    await api.updateHook(row.id, {
      name: row.name,
      url: row.url,
      events: row.events,
      enabled,
    })
    row.enabled = enabled
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal mengubah hook'
    await load()
  }
}

function confirmDelete(row: NotificationHook) {
  dialog.warning({
    title: 'Hapus hook',
    content: `Hapus hook "${row.name}" (${row.url})?`,
    positiveText: 'Hapus',
    negativeText: 'Batal',
    onPositiveClick: async () => {
      await api.deleteHook(row.id)
      message.success('Hook terhapus')
      await load()
    },
  })
}

onMounted(() => void load())
</script>

<template>
  <AppLayout>
    <n-alert v-if="error" type="error" :title="error" style="margin-bottom: 16px" />

    <n-card v-if="canManage()" title="Buat Webhook" style="margin-bottom: 16px">
      <n-form inline @submit.prevent="createHook">
        <n-form-item label="Nama"><n-input v-model:value="form.name" placeholder="ops-chat" /></n-form-item>
        <n-form-item label="URL"><n-input v-model:value="form.url" placeholder="https://hooks.example.com/ogpve" style="width: 300px" /></n-form-item>
        <n-form-item label="Event"><n-input v-model:value="form.events" placeholder="task.failed, backup.completed" style="width: 240px" /></n-form-item>
        <n-form-item label="Secret (HMAC, opsional)"><n-input v-model:value="form.secret" type="password" show-password-on="click" placeholder="(kosong = tanpa tanda tangan)" /></n-form-item>
        <n-form-item label="Aktif"><n-switch v-model:value="form.enabled" /></n-form-item>
        <n-button type="primary" attr-type="submit" :disabled="!form.name.trim() || !form.url.trim()">Buat Hook</n-button>
      </n-form>
      <n-text depth="3" style="font-size: 12px">
        Event yang didukung: <code>task.completed</code>, <code>task.failed</code>, <code>backup.completed</code>,
        <code>backup.failed</code>, atau <code>*</code> (semua). Header tanda tangan: <code>X-Ogpve-Signature: sha256=…</code>
      </n-text>
    </n-card>

    <n-card title="Webhook Terdaftar" style="margin-bottom: 16px">
      <template #header-extra>
        <n-button size="small" :loading="loading" @click="load">Muat ulang</n-button>
      </template>
      <n-data-table :columns="hookColumns" :data="hooks" :row-key="(row: NotificationHook) => row.id" size="small" />
      <n-empty v-if="!loading && hooks.length === 0" description="Belum ada webhook" style="padding: 20px 0" />
    </n-card>

    <n-card title="Riwayat Pengiriman">
      <n-data-table :columns="deliveryColumns" :data="deliveries" :row-key="(row: NotificationDelivery) => row.id" size="small" />
      <n-empty v-if="deliveries.length === 0" description="Belum ada pengiriman" style="padding: 20px 0" />
    </n-card>
  </AppLayout>
</template>
