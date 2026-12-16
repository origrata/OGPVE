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
  NSelect,
  NText,
  useDialog,
  useMessage,
  type DataTableColumns,
} from 'naive-ui'
import AppLayout from '../layouts/AppLayout.vue'
import { api, type APIToken } from '../api/client'
import { useAuthStore } from '../stores/auth'

const dialog = useDialog()
const message = useMessage()
const auth = useAuthStore()

const tokens = ref<APIToken[]>([])
const loading = ref(false)
const error = ref('')
const form = reactive({ name: '', expires: 0 })

const expiryOptions = [
  { label: 'Tanpa kedaluwarsa', value: 0 },
  { label: '30 hari', value: 30 },
  { label: '90 hari', value: 90 },
  { label: '1 tahun', value: 365 },
]

const columns: DataTableColumns<APIToken> = [
  { title: 'Nama', key: 'name' },
  { title: 'Dibuat', key: 'created_at', width: 180 },
  {
    title: 'Terakhir dipakai',
    key: 'last_used_at',
    width: 180,
    render: (row) => row.last_used_at ?? '-',
  },
  {
    title: 'Kedaluwarsa',
    key: 'expires_at',
    width: 180,
    render: (row) => row.expires_at ?? '(tidak pernah)',
  },
  {
    title: 'Aksi',
    key: 'actions',
    width: 110,
    render: (row) =>
      h(NButton, { size: 'tiny', type: 'error', onClick: () => confirmRevoke(row) }, { default: () => 'Cabut' }),
  },
]

async function load() {
  if (!auth.user) return
  loading.value = true
  error.value = ''
  try {
    const { tokens: list } = await api.listTokens(auth.user.id)
    tokens.value = list
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memuat token'
  } finally {
    loading.value = false
  }
}

async function createToken() {
  if (!auth.user) return
  error.value = ''
  try {
    const created = await api.createToken(auth.user.id, form.name.trim(), form.expires || undefined)
    dialog.info({
      title: 'Token dibuat — simpan sekarang',
      showIcon: false,
      content: () =>
        h('div', [
          h('p', { style: 'margin:0 0 8px' }, 'Token ini hanya ditampilkan sekali. Perlakukan seperti kata sandi:'),
          h(
            'pre',
            {
              style:
                'background:#111;padding:10px;border-radius:6px;word-break:break-all;white-space:pre-wrap;margin:0',
            },
            created.token,
          ),
          h(
            'p',
            { style: 'margin:8px 0 0;font-size:12px' },
            'Pakai sebagai header: Authorization: Bearer <token>',
          ),
        ]),
      positiveText: 'Sudah disimpan',
    })
    form.name = ''
    await load()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal membuat token'
  }
}

function confirmRevoke(row: APIToken) {
  if (!auth.user) return
  const userId = auth.user.id
  dialog.warning({
    title: 'Cabut token API',
    content: `Cabut token "${row.name}"? Otomasi yang memakainya langsung berhenti bisa akses.`,
    positiveText: 'Cabut',
    negativeText: 'Batal',
    onPositiveClick: async () => {
      await api.deleteToken(userId, row.id)
      message.success('Token telah dicabut')
      await load()
    },
  })
}

onMounted(() => void load())
</script>

<template>
  <AppLayout>
    <n-alert v-if="error" type="error" :title="error" style="margin-bottom: 16px" />

    <n-card title="Buat Token API Baru" style="margin-bottom: 16px">
      <n-form inline @submit.prevent="createToken">
        <n-form-item label="Nama"><n-input v-model:value="form.name" placeholder="ci-runner" /></n-form-item>
        <n-form-item label="Kedaluwarsa">
          <n-select v-model:value="form.expires" :options="expiryOptions" style="width: 190px" />
        </n-form-item>
        <n-button type="primary" attr-type="submit" :disabled="!form.name.trim()">Buat Token</n-button>
      </n-form>
      <n-text depth="3" style="font-size: 12px">
        Token tunduk pada role akun Anda (RBAC yang sama seperti sesi browser), hanya hash-nya yang disimpan server.
        Administrator juga bisa membuat token untuk user lain lewat API.
      </n-text>
    </n-card>

    <n-card title="Token Saya">
      <template #header-extra>
        <n-button size="small" :loading="loading" @click="load">Muat ulang</n-button>
      </template>
      <n-data-table :columns="columns" :data="tokens" :row-key="(row: APIToken) => row.id" :loading="loading" size="small" />
    </n-card>
  </AppLayout>
</template>
