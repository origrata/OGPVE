<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { NAlert, NButton, NCard, NForm, NFormItem, NInput, NFlex, NText, useMessage } from 'naive-ui'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()
const router = useRouter()
const message = useMessage()

const form = reactive({ username: '', password: '' })
const mfaCode = ref('')
const step = ref<'password' | 'mfa'>('password')
const loading = ref(false)
const error = ref('')

async function onSubmitPassword() {
  error.value = ''
  loading.value = true
  try {
    const result = await auth.login(form.username.trim(), form.password)
    if (result === 'mfa') {
      step.value = 'mfa'
      return
    }
    message.success(`Selamat datang, ${auth.user?.username ?? ''}`)
    void router.push('/')
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Login gagal'
  } finally {
    loading.value = false
  }
}

async function onSubmitMFA() {
  error.value = ''
  loading.value = true
  try {
    await auth.verifyMFA(mfaCode.value.trim())
    message.success(`Selamat datang, ${auth.user?.username ?? ''}`)
    void router.push('/')
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Verifikasi MFA gagal'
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

      <n-form v-if="step === 'password'" @submit.prevent="onSubmitPassword">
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
            @keyup.enter="onSubmitPassword"
          />
        </n-form-item>
        <n-button type="primary" block :loading="loading" attr-type="submit" @click="onSubmitPassword">Masuk</n-button>
      </n-form>

      <n-form v-else @submit.prevent="onSubmitMFA">
        <n-alert type="info" title="Akun ini memakai MFA — masukkan kode authenticator atau recovery code" style="margin-bottom: 16px" />
        <n-form-item label="Kode MFA">
          <n-input
            v-model:value="mfaCode"
            placeholder="123456"
            autocomplete="one-time-code"
            @keyup.enter="onSubmitMFA"
          />
        </n-form-item>
        <n-button type="primary" block :loading="loading" attr-type="submit" @click="onSubmitMFA">Verifikasi</n-button>
        <n-button text style="margin-top: 10px" @click="step = 'password'">Kembali ke sandi</n-button>
      </n-form>

      <n-text depth="3" style="display: block; margin-top: 16px; font-size: 12px">
        Lupa sandi admin? Restart API dengan env OGPVE_ADMIN_PASSWORD hanya membuat admin bila belum ada user;
        pada instalasi kosong, sandi acak dicetak sekali di log startup.
      </n-text>
    </n-card>
  </n-flex>
</template>
