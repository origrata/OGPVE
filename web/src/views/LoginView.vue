<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { NAlert, NButton, NForm, NFormItem, NInput, useMessage } from 'naive-ui'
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
  <div class="login-page">
    <div class="login-card">
      <div class="login-brand">
        <svg class="brand-mark" width="44" height="44" viewBox="0 0 30 30" aria-hidden="true">
          <rect x="1.5" y="1.5" width="27" height="27" rx="7" fill="none" style="stroke: var(--color-accent)" stroke-width="2" />
          <rect x="9" y="9" width="12" height="12" rx="3.5" style="fill: var(--color-accent)" />
        </svg>
        <h1 class="brand-name">OGPVE</h1>
        <p class="brand-sub mono">control plane · virtualisasi KVM &amp; LXC</p>
      </div>

      <div class="login-panel">
        <n-alert v-if="error" type="error" :title="error" style="margin-bottom: 16px" />

        <n-form v-if="step === 'password'" @submit.prevent="onSubmitPassword">
          <n-form-item label="Username" path="username">
            <n-input
              v-model:value="form.username"
              placeholder="admin"
              :input-props="{ autocomplete: 'username', name: 'username' }"
            />
          </n-form-item>
          <n-form-item label="Kata sandi" path="password">
            <n-input
              v-model:value="form.password"
              type="password"
              show-password-on="click"
              placeholder="••••••••"
              :input-props="{ autocomplete: 'current-password', name: 'password' }"
            />
          </n-form-item>
          <n-button type="primary" block :loading="loading" attr-type="submit">
            Masuk
          </n-button>
        </n-form>

        <n-form v-else @submit.prevent="onSubmitMFA">
          <n-alert type="info" title="Akun ini memakai MFA — masukkan kode authenticator atau recovery code" style="margin-bottom: 16px" />
          <n-form-item label="Kode MFA" path="mfa">
            <n-input
              v-model:value="mfaCode"
              placeholder="123456"
              :input-props="{ autocomplete: 'one-time-code', name: 'mfa-code' }"
            />
          </n-form-item>
          <n-button type="primary" block :loading="loading" attr-type="submit">
            Verifikasi
          </n-button>
          <n-button text style="margin-top: 10px" @click="step = 'password'">Kembali ke sandi</n-button>
        </n-form>

        <p class="login-hint">
          Lupa sandi admin? Restart API dengan env <code>OGPVE_ADMIN_PASSWORD</code> hanya membuat admin
          bila belum ada user; pada instalasi kosong, sandi acak dicetak sekali di log startup.
        </p>
      </div>
    </div>
  </div>
</template>

<style scoped>
.login-page {
  display: grid;
  place-items: center;
  min-height: 100svh;
  padding: 24px;
  background:
    radial-gradient(900px 480px at 75% -10%, rgba(34, 197, 94, 0.09), transparent 65%),
    radial-gradient(700px 420px at 10% 110%, rgba(56, 189, 248, 0.05), transparent 60%),
    var(--color-background);
}
/* Grid halus ala console — aksen infra, bukan dekorasi berat. */
.login-page::before {
  content: '';
  position: fixed;
  inset: 0;
  pointer-events: none;
  background-image:
    linear-gradient(rgba(148, 163, 184, 0.045) 1px, transparent 1px),
    linear-gradient(90deg, rgba(148, 163, 184, 0.045) 1px, transparent 1px);
  background-size: 36px 36px;
  mask-image: radial-gradient(ellipse 90% 80% at 50% 40%, black 30%, transparent 75%);
}

.login-card {
  position: relative;
  width: min(400px, 100%);
}

.login-brand {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 6px;
  margin-bottom: 22px;
  text-align: center;
}
.brand-name {
  margin-top: 6px;
  font-size: 26px;
  font-weight: 700;
  letter-spacing: 0.04em;
}
.brand-sub {
  margin: 0;
  font-size: 11px;
  letter-spacing: 0.12em;
  text-transform: uppercase;
  color: var(--color-muted-foreground);
}

.login-panel {
  padding: 28px;
  background: var(--color-surface);
  border: 1px solid var(--color-border);
  border-radius: var(--radius-xl);
  box-shadow: var(--shadow-lg);
}

.login-hint {
  margin-top: 18px;
  padding-top: 14px;
  border-top: 1px solid var(--color-border-subtle);
  font-size: 12px;
  line-height: 1.5;
  color: var(--color-muted-foreground);
}
.login-hint code {
  font-size: 11px;
  color: var(--color-foreground-secondary);
}
</style>