<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NAlert, NButton, NSpace, NTag } from 'naive-ui'
import RFB from '@novnc/novnc'

const route = useRoute()
const router = useRouter()
const vmid = String(route.params.vmid)

const screenRef = ref<HTMLElement | null>(null)
const status = ref<'connecting' | 'connected' | 'disconnected' | 'error'>('connecting')
const errorMsg = ref('')
let rfb: RFB | null = null

onMounted(() => {
  if (!screenRef.value) return
  const proto = window.location.protocol === 'https:' ? 'wss' : 'ws'
  const url = `${proto}://${window.location.host}/api/v1/vms/${vmid}/console`
  try {
    rfb = new RFB(screenRef.value, url, { credentials: { password: '' } })
    rfb.scaleViewport = true
    rfb.resizeSession = true
    rfb.addEventListener('connect', () => {
      status.value = 'connected'
    })
    rfb.addEventListener('disconnect', (e: Event) => {
      status.value = 'disconnected'
      const detail = (e as CustomEvent).detail
      if (detail?.clean === false) {
        errorMsg.value = 'Koneksi console terputus tidak bersih (VM mungkin berhenti).'
      }
    })
    rfb.addEventListener('securityfailure', () => {
      status.value = 'error'
      errorMsg.value = 'Autentikasi VNC gagal.'
    })
  } catch (e) {
    status.value = 'error'
    errorMsg.value = e instanceof Error ? e.message : 'Gagal membuat koneksi console'
  }
})

onBeforeUnmount(() => {
  rfb?.disconnect()
  rfb = null
})

const tagType = () => {
  switch (status.value) {
    case 'connected':
      return 'success' as const
    case 'connecting':
      return 'info' as const
    case 'error':
      return 'error' as const
    default:
      return 'default' as const
  }
}
</script>

<template>
  <div style="height: 100vh; display: flex; flex-direction: column; background: #000">
    <div style="display: flex; align-items: center; justify-content: space-between; padding: 10px 16px; background: #181818">
      <n-space align="center">
        <n-button size="small" @click="router.push('/vms')">« Kembali ke VM</n-button>
        <strong>Console VM {{ vmid }}</strong>
        <n-tag :type="tagType()" size="small">{{ status }}</n-tag>
      </n-space>
      <n-text depth="3" style="font-size: 12px">noVNC — klik di layar untuk fokus keyboard</n-text>
    </div>
    <n-alert v-if="errorMsg" type="error" :title="errorMsg" style="margin: 12px" />
    <div ref="screenRef" style="flex: 1; min-height: 0" />
  </div>
</template>
