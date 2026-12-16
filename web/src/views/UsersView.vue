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
  NTag,
  useDialog,
  useMessage,
  type DataTableColumns,
} from 'naive-ui'
import AppLayout from '../layouts/AppLayout.vue'
import { api, type ACLGrant, type ApiUser, type Group } from '../api/client'
import { useAuthStore } from '../stores/auth'
import QRCode from 'qrcode'

const dialog = useDialog()
const message = useMessage()
const auth = useAuthStore()

const users = ref<ApiUser[]>([])
const loading = ref(false)
const error = ref('')
const form = reactive({ username: '', password: '', role: 'viewer' })
const acls = ref<ACLGrant[]>([])
const aclForm = reactive({
  subject_type: 'user',
  subject_id: null as number | null,
  path: '/vms/100',
  role: 'operator',
})
const groups = ref<Group[]>([])
const groupForm = reactive({ name: '' })
const memberForm = reactive({ group_id: null as number | null, user_id: null as number | null })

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
    title: 'MFA',
    key: 'mfa_enabled',
    width: 110,
    render: (row) =>
      h(NTag, { size: 'small', type: row.mfa_enabled ? 'success' : 'default' }, { default: () => (row.mfa_enabled ? 'aktif' : 'nonaktif') }),
  },
  {
    title: 'Aksi',
    key: 'actions',
    width: 330,
    render: (row) =>
      h(NSpace, null, {
        default: () => [
          row.mfa_enabled
            ? h(NButton, { size: 'tiny', type: 'warning', onClick: () => confirmDisableMFA(row) }, { default: () => 'Nonaktifkan MFA' })
            : h(NButton, { size: 'tiny', type: 'primary', onClick: () => void startEnroll(row) }, { default: () => 'Aktifkan MFA' }),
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
    const { acl } = await api.listACL()
    acls.value = acl
    const { groups: gs } = await api.listGroups()
    groups.value = gs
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

async function startEnroll(row: ApiUser) {
  error.value = ''
  try {
    const enroll = await api.enrollMFA(row.id)
    const qrUrl = await QRCode.toDataURL(enroll.otpauth_uri, { width: 220, margin: 1 })
    let code = ''
    dialog.create({
      title: `Aktifkan MFA untuk ${row.username}`,
      showIcon: false,
      content: () =>
        h('div', [
          h('p', { style: 'margin:0 0 8px' }, 'Pindai QR ini dengan aplikasi authenticator (atau ketik secret manual), lalu masukkan kode 6 digitnya:'),
          h('img', { src: qrUrl, alt: 'QR MFA', style: 'display:block;margin:0 auto 8px;background:#fff;padding:8px;border-radius:8px' }),
          h('p', { style: 'margin:0 0 8px;font-size:12px;word-break:break-all' }, `Secret: ${enroll.secret_base32}`),
          h(NInput, {
            placeholder: 'Kode 6 digit dari authenticator',
            onInput: (v: string) => {
              code = v
            },
          }),
        ]),
      positiveText: 'Aktifkan',
      negativeText: 'Batal',
      onPositiveClick: async () => {
        try {
          const resp = await api.confirmMFA(row.id, code.trim())
          dialog.info({
            title: 'MFA aktif — simpan recovery codes ini',
            showIcon: false,
            content: () =>
              h('div', [
                h('p', { style: 'margin:0 0 8px' }, 'Setiap kode hanya bisa dipakai sekali. Simpan di tempat aman — tidak akan ditampilkan lagi:'),
                h('pre', { style: 'font-size:14px;line-height:1.7;margin:0' }, resp.recovery_codes.join('\n')),
              ]),
            positiveText: 'Sudah disimpan',
          })
          message.success(`MFA ${row.username} aktif`)
          await load()
        } catch (e) {
          error.value = e instanceof Error ? e.message : 'Konfirmasi MFA gagal'
          return false
        }
      },
    })
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memulai enrollment MFA'
  }
}

function confirmDisableMFA(row: ApiUser) {
  dialog.warning({
    title: 'Nonaktifkan MFA',
    content: `Nonaktifkan MFA untuk ${row.username}? Login-nya kembali hanya kata sandi.`,
    positiveText: 'Nonaktifkan',
    negativeText: 'Batal',
    onPositiveClick: async () => {
      await api.disableMFA(row.id)
      message.success(`MFA ${row.username} dinonaktifkan`)
      await load()
    },
  })
}

const aclColumns: DataTableColumns<ACLGrant> = [
  { title: 'User', key: 'username', width: 160, render: (row) => row.username || `#${row.subject_id}` },
  { title: 'Path', key: 'path' },
  { title: 'Role pada path', key: 'role', width: 150 },
  {
    title: 'Aksi',
    key: 'actions',
    width: 100,
    render: (row) =>
      h(NButton, { size: 'tiny', type: 'error', onClick: () => confirmDeleteACL(row) }, { default: () => 'Hapus' }),
  },
]

async function createACL() {
  if (aclForm.subject_id == null) return
  error.value = ''
  try {
    await api.createACL({
      subject_type: aclForm.subject_type,
      subject_id: aclForm.subject_id,
      path: aclForm.path.trim(),
      role: aclForm.role,
    })
    message.success('Grant ACL dibuat')
    await load()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal membuat grant ACL'
  }
}

function confirmDeleteACL(row: ACLGrant) {
  dialog.warning({
    title: 'Hapus grant ACL',
    content: `Hapus grant ${row.role} pada ${row.path} untuk ${row.username || row.subject_id}?`,
    positiveText: 'Hapus',
    negativeText: 'Batal',
    onPositiveClick: async () => {
      await api.deleteACL(row.id)
      message.success('Grant ACL terhapus')
      await load()
    },
  })
}

const groupColumns: DataTableColumns<Group> = [
  { title: 'Nama', key: 'name', width: 180 },
  {
    title: 'Anggota',
    key: 'members',
    render: (row) =>
      row.members.length === 0
        ? '—'
        : h(NSpace, null, {
            default: () =>
              row.members.map((m) =>
                h(
                  NTag,
                  {
                    size: 'small',
                    closable: true,
                    onClose: () => void removeMember(row, m),
                  },
                  { default: () => m.username },
                ),
              ),
          }),
  },
  {
    title: 'Aksi',
    key: 'actions',
    width: 120,
    render: (row) =>
      h(NButton, { size: 'tiny', type: 'error', onClick: () => confirmDeleteGroup(row) }, { default: () => 'Hapus group' }),
  },
]

async function createGroup() {
  error.value = ''
  try {
    await api.createGroup(groupForm.name.trim())
    message.success('Group dibuat')
    groupForm.name = ''
    await load()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal membuat group'
  }
}

async function addMember() {
  if (memberForm.group_id == null || memberForm.user_id == null) return
  error.value = ''
  try {
    await api.addGroupMember(memberForm.group_id, memberForm.user_id)
    message.success('Anggota ditambahkan')
    await load()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal menambah anggota'
  }
}

async function removeMember(group: Group, user: ApiUser) {
  try {
    await api.removeGroupMember(group.id, user.id)
    message.success(`${user.username} dikeluarkan dari ${group.name}`)
    await load()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal mengeluarkan anggota'
  }
}

function confirmDeleteGroup(row: Group) {
  dialog.warning({
    title: 'Hapus group',
    content: `Hapus group "${row.name}" beserta semua grant ACL-nya?`,
    positiveText: 'Hapus',
    negativeText: 'Batal',
    onPositiveClick: async () => {
      await api.deleteGroup(row.id)
      message.success('Group terhapus')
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

    <n-card title="ACL Per-Path (grant tambahan di luar role global)" style="margin-top: 16px">
      <n-form inline style="margin-bottom: 12px" @submit.prevent="createACL">
        <n-form-item label="Subject">
          <n-select
            v-model:value="aclForm.subject_type"
            :options="[
              { label: 'user', value: 'user' },
              { label: 'group', value: 'group' },
            ]"
            style="width: 110px"
            @update:value="aclForm.subject_id = null"
          />
        </n-form-item>
        <n-form-item label="Pemilik">
          <n-select
            v-model:value="aclForm.subject_id"
            :options="
              aclForm.subject_type === 'group'
                ? groups.map((g) => ({ label: g.name, value: g.id }))
                : users.map((u) => ({ label: u.username, value: u.id }))
            "
            style="width: 180px"
          />
        </n-form-item>
        <n-form-item label="Path"><n-input v-model:value="aclForm.path" placeholder="/vms/100" style="width: 180px" /></n-form-item>
        <n-form-item label="Role pada path"><n-select v-model:value="aclForm.role" :options="roleOptions" style="width: 220px" /></n-form-item>
        <n-button type="primary" attr-type="submit" :disabled="aclForm.subject_id == null || !aclForm.path.trim()">
          Buat Grant
        </n-button>
      </n-form>
      <n-data-table :columns="aclColumns" :data="acls" :row-key="(row: ACLGrant) => row.id" size="small" />
      <n-text depth="3" style="display: block; margin-top: 10px; font-size: 12px">
        Grant berlaku untuk path itu dan semua turunannya (cth. <code>/vms/100</code> hanya VM 100;
        <code>/vms</code> semua VM; <code>/</code> semua). Privilege yang berlaku adalah milik role pada grant —
        cth. grant <i>operator</i> tidak memberi VM.Delete.
      </n-text>
    </n-card>

    <n-card title="Groups" style="margin-top: 16px">
      <n-form inline style="margin-bottom: 12px" @submit.prevent="createGroup">
        <n-form-item label="Nama group baru"><n-input v-model:value="groupForm.name" placeholder="ops" /></n-form-item>
        <n-button type="primary" attr-type="submit" :disabled="!groupForm.name.trim()">Buat Group</n-button>
      </n-form>
      <n-form inline style="margin-bottom: 12px" @submit.prevent="addMember">
        <n-form-item label="Group">
          <n-select v-model:value="memberForm.group_id" :options="groups.map((g) => ({ label: g.name, value: g.id }))" style="width: 180px" />
        </n-form-item>
        <n-form-item label="User">
          <n-select v-model:value="memberForm.user_id" :options="users.map((u) => ({ label: u.username, value: u.id }))" style="width: 180px" />
        </n-form-item>
        <n-button type="primary" attr-type="submit" :disabled="memberForm.group_id == null || memberForm.user_id == null">
          Tambah Anggota
        </n-button>
      </n-form>
      <n-data-table :columns="groupColumns" :data="groups" :row-key="(row: Group) => row.id" size="small" />
      <n-empty v-if="groups.length === 0" description="Belum ada group" style="padding: 20px 0" />
      <n-text depth="3" style="display: block; margin-top: 10px; font-size: 12px">
        Grant ACL bertipe group berlaku untuk semua anggotanya saat ini. Menghapus group otomatis menghapus grant-nya;
        arsip/VM/user anggota tidak ikut terhapus.
      </n-text>
    </n-card>
  </AppLayout>
</template>
