<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NAlert, NButton, NSpace, NTag, NText } from 'naive-ui'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'

const route = useRoute()
const router = useRouter()
const ctid = String(route.params.ctid)

const termEl = ref<HTMLElement | null>(null)
const status = ref<'connecting' | 'connected' | 'closed' | 'error'>('connecting')
const errorMsg = ref('')

let term: Terminal | null = null
let fit: FitAddon | null = null
let socket: WebSocket | null = null
let resizeHandler: (() => void) | null = null

function sendResize() {
  if (!socket || socket.readyState !== WebSocket.OPEN || !term) return
  socket.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }))
}

onMounted(() => {
  if (!termEl.value) return
  term = new Terminal({ cursorBlink: true, fontSize: 13, theme: { background: '#000000' } })
  fit = new FitAddon()
  term.loadAddon(fit)
  term.open(termEl.value)
  fit.fit()

  const proto = window.location.protocol === 'https:' ? 'wss' : 'ws'
  socket = new WebSocket(`${proto}://${window.location.host}/api/v1/containers/${ctid}/console`)
  socket.binaryType = 'arraybuffer'

  socket.onopen = () => {
    status.value = 'connected'
    sendResize()
  }
  socket.onmessage = (ev) => {
    if (ev.data instanceof ArrayBuffer) {
      term?.write(new Uint8Array(ev.data))
    } else {
      term?.write(String(ev.data))
    }
  }
  socket.onerror = () => {
    status.value = 'error'
    errorMsg.value = 'Koneksi console gagal (container berjalan?).'
  }
  socket.onclose = () => {
    if (status.value === 'connected') status.value = 'closed'
  }

  term.onData((data) => {
    if (socket?.readyState === WebSocket.OPEN) {
      socket.send(new TextEncoder().encode(data))
    }
  })

  resizeHandler = () => {
    fit?.fit()
    sendResize()
  }
  window.addEventListener('resize', resizeHandler)
})

onBeforeUnmount(() => {
  if (resizeHandler) window.removeEventListener('resize', resizeHandler)
  socket?.close()
  socket = null
  term?.dispose()
  term = null
})

const tagType = () =>
  status.value === 'connected' ? 'success' : status.value === 'error' ? 'error' : status.value === 'connecting' ? 'info' : 'default'
</script>

<template>
  <div style="height: 100vh; display: flex; flex-direction: column; background: #000">
    <div style="display: flex; align-items: center; justify-content: space-between; padding: 10px 16px; background: #181818">
      <n-space align="center">
        <n-button size="small" @click="router.push('/containers')">« Kembali ke Containers</n-button>
        <strong>Console CT {{ ctid }}</strong>
        <n-tag :type="tagType()" size="small">{{ status }}</n-tag>
      </n-space>
      <n-text depth="3" style="font-size: 12px">terminal lxc-attach</n-text>
    </div>
    <n-alert v-if="errorMsg" type="error" :title="errorMsg" style="margin: 12px" />
    <div ref="termEl" style="flex: 1; min-height: 0; padding: 6px" />
  </div>
</template>
