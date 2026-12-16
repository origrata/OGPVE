<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { NAlert, NButton, NCard, NForm, NFormItem, NInput, NFlex, useMessage } from 'naive-ui'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()
const router = useRouter()
const message = useMessage()

const form = reactive({ username: '', password: '' })
const loading = ref(false)
const error = ref('')

async function onSubmit() {
  error.value = ''
  loading.value = true
  try {
    await auth.login(form.username.trim(), form.password)
    message.success(`Selamat datang, ${auth.user?.username ?? ''}`)
    void router.push('/')
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Login gagal'
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <n-flex align="center" justify="center" style="height: 100vh">
    <n-card style="width: 380px" title="OGPVE" :bordered="true">
      <template #header-extra>
        <n-text depth="3">login</n-text>
      </template>
      <n-alert v-if="error" type="error" :title="error" style="margin-bottom: 16px" />
      <n-form @submit.prevent="onSubmit">
        <n-form-item label="Username">
          <n-input v-model:value="form.username" placeholder="admin" autocomplete="username" />
        </n-form-item>
        <n-form-item label="Kata sandi">
          <n-input
            v-model:value="form.password"
            type="password"
            show-password-on="click"
            placeholder="••••••••"
            autocomplete="current-password"
            @keyup.enter="onSubmit"
          />
        </n-form-item>
        <n-button type="primary" block :loading="loading" attr-type="submit" @click="onSubmit">Masuk</n-button>
      </n-form>
      <n-text depth="3" style="display: block; margin-top: 16px; font-size: 12px">
        Lupa sandi admin? Restart API dengan env OGPVE_ADMIN_PASSWORD hanya membuat admin bila belum ada user;
        pada instalasi kosong, sandi acak dicetak sekali di log startup.
      </n-text>
    </n-card>
  </n-flex>
</template>
