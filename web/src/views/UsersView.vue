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
  NSpace,
  useDialog,
  useMessage,
  type DataTableColumns,
} from 'naive-ui'
import AppLayout from '../layouts/AppLayout.vue'
import { api, type ApiUser } from '../api/client'
import { useAuthStore } from '../stores/auth'

const dialog = useDialog()
const message = useMessage()
const auth = useAuthStore()

const users = ref<ApiUser[]>([])
const loading = ref(false)
const error = ref('')
const form = reactive({ username: '', password: '', role: 'viewer' })

const roleOptions = [
  { label: 'viewer (baca saja)', value: 'viewer' },
  { label: 'operator (operasi VM/storage)', value: 'operator' },
  { label: 'administrator (semua)', value: 'administrator' },
]

const columns: DataTableColumns<ApiUser> = [
  { title: 'ID', key: 'id', width: 70 },
  { title: 'Username', key: 'username' },
  {
    title: 'Role',
    key: 'role',
    width: 220,
    render: (row) =>
      h(NSelect, {
        value: row.role,
        options: roleOptions,
        size: 'small',
        disabled: auth.user?.id === row.id,
        onUpdateValue: (v: string) => void changeRole(row, v),
      }),
  },
  {
    title: 'Aksi',
    key: 'actions',
    width: 160,
    render: (row) =>
      h(NSpace, null, {
        default: () => [
          h(NButton, { size: 'tiny', onClick: () => resetPassword(row) }, { default: () => 'Reset sandi' }),
          h(
            NButton,
            {
              size: 'tiny',
              type: 'error',
              disabled: auth.user?.id === row.id,
              onClick: () => confirmDelete(row),
            },
            { default: () => 'Hapus' },
          ),
        ],
      }),
  },
]

async function load() {
  loading.value = true
  error.value = ''
  try {
    const { users: list } = await api.listUsers()
    users.value = list
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memuat user'
  } finally {
    loading.value = false
  }
}

async function createUser() {
  error.value = ''
  try {
    await api.createUser({
      username: form.username.trim(),
      password: form.password,
      role: form.role,
    })
    message.success('User dibuat')
    form.username = ''
    form.password = ''
    await load()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal membuat user'
  }
}

async function changeRole(row: ApiUser, role: string) {
  error.value = ''
  try {
    const updated = await api.updateUser(row.id, { role })
    row.role = updated.role
    message.success(`Role ${row.username} -> ${role}`)
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal mengubah role'
    await load()
  }
}

function resetPassword(row: ApiUser) {
  let newPassword = ''
  dialog.warning({
    title: `Reset sandi ${row.username}`,
    content: () =>
      h(NInput, {
        type: 'password',
        showPasswordOn: 'click',
        placeholder: 'Sandi baru (min. 8 karakter)',
        onInput: (v: string) => {
          newPassword = v
        },
      }),
    positiveText: 'Simpan',
    negativeText: 'Batal',
    onPositiveClick: async () => {
      if (newPassword.length < 8) {
        error.value = 'Sandi minimal 8 karakter'
        return false
      }
      await api.updateUser(row.id, { password: newPassword })
      message.success('Sandi diubah')
    },
  })
}

function confirmDelete(row: ApiUser) {
  dialog.warning({
    title: 'Hapus user',
    content: `Hapus user ${row.username}? Sesi aktifnya ikut berakhir.`,
    positiveText: 'Hapus',
    negativeText: 'Batal',
    onPositiveClick: async () => {
      await api.deleteUser(row.id)
      message.success('User terhapus')
      await load()
    },
  })
}

onMounted(() => void load())
</script>

<template>
  <AppLayout>
    <n-alert v-if="error" type="error" :title="error" style="margin-bottom: 16px" />

    <n-card title="Buat User" style="margin-bottom: 16px">
      <n-form inline @submit.prevent="createUser">
        <n-form-item label="Username"><n-input v-model:value="form.username" placeholder="nama.user" /></n-form-item>
        <n-form-item label="Kata sandi"><n-input v-model:value="form.password" type="password" show-password-on="click" placeholder="min. 8 karakter" /></n-form-item>
        <n-form-item label="Role"><n-select v-model:value="form.role" :options="roleOptions" style="width: 240px" /></n-form-item>
        <n-button type="primary" attr-type="submit" :disabled="!form.username.trim() || form.password.length < 8">
          Buat User
        </n-button>
      </n-form>
    </n-card>

    <n-card title="Semua User">
      <n-data-table :columns="columns" :data="users" :row-key="(row: ApiUser) => row.id" :loading="loading" size="small" />
    </n-card>
  </AppLayout>
</template>
