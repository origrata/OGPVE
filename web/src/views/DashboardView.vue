<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { NAlert, NButton, NCard, NDescriptions, NDescriptionsItem, NGrid, NGi, NProgress, NSpin, NTag, NText } from 'naive-ui'
import AppLayout from '../layouts/AppLayout.vue'
import { api, type NodeInfo } from '../api/client'

const info = ref<NodeInfo | null>(null)
const loading = ref(false)
const error = ref('')

async function load() {
  loading.value = true
  error.value = ''
  try {
    info.value = await api.nodeInfo()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memuat info node'
    info.value = null
  } finally {
    loading.value = false
  }
}

onMounted(() => void load())

function gib(bytes: number): string {
  return `${(bytes / 1024 ** 3).toFixed(1)} GiB`
}

function pct(used: number, total: number): number {
  return total > 0 ? Math.round((used / total) * 100) : 0
}

function uptime(seconds: number): string {
  const days = Math.floor(seconds / 86400)
  const hours = Math.floor((seconds % 86400) / 3600)
  const mins = Math.floor((seconds % 3600) / 60)
  return days > 0 ? `${days} hari ${hours} jam` : `${hours} jam ${mins} menit`
}
</script>

<template>
  <AppLayout>
    <div style="display: flex; align-items: center; justify-content: space-between; margin-bottom: 16px">
      <n-text strong style="font-size: 18px">Ringkasan node lokal</n-text>
      <n-button size="small" :loading="loading" @click="load">Muat ulang</n-button>
    </div>

    <n-alert v-if="error" type="error" title="Agent node tidak menjawab" style="margin-bottom: 16px">
      {{ error }} — pastikan `ogpve-agent` berjalan di node ini.
    </n-alert>

    <n-spin v-if="loading && !info" />
    <template v-else-if="info">
      <n-grid :cols="3" :x-gap="16" :y-gap="16" responsive="screen">
        <n-gi>
          <n-card title="Node">
            <n-descriptions :column="1" size="small">
              <n-descriptions-item label="Hostname">{{ info.hostname }}</n-descriptions-item>
              <n-descriptions-item label="OS">{{ info.os_name }} {{ info.os_version_id }}</n-descriptions-item>
              <n-descriptions-item label="Kernel">{{ info.kernel_release }}</n-descriptions-item>
              <n-descriptions-item label="Arsitektur">{{ info.architecture }}</n-descriptions-item>
              <n-descriptions-item label="Uptime">{{ uptime(info.uptime_seconds) }}</n-descriptions-item>
            </n-descriptions>
          </n-card>
        </n-gi>

        <n-gi>
          <n-card title="CPU">
            <n-descriptions :column="1" size="small">
              <n-descriptions-item label="Model">{{ info.cpu.model || '-' }}</n-descriptions-item>
              <n-descriptions-item label="Core">{{ info.cpu.logical_cores }}</n-descriptions-item>
            </n-descriptions>
            <n-progress
              type="line"
              :percentage="Math.round(info.cpu.utilization_percent)"
              :height="10"
              style="margin-top: 12px"
            />
            <n-text depth="3" style="font-size: 12px">{{ info.cpu.utilization_percent.toFixed(1) }}% terpakai sesaat</n-text>
          </n-card>
        </n-gi>

        <n-gi>
          <n-card title="KVM">
            <n-tag :type="info.kvm.available ? 'success' : 'error'">
              {{ info.kvm.available ? 'Siap' : 'Tidak tersedia' }}
            </n-tag>
            <n-descriptions :column="1" size="small" style="margin-top: 12px">
              <n-descriptions-item label="Perangkat">{{ info.kvm.device }}</n-descriptions-item>
              <n-descriptions-item label="Virtualisasi CPU">{{ info.kvm.cpu_virtualization || '-' }}</n-descriptions-item>
              <n-descriptions-item label="Detail">{{ info.kvm.detail }}</n-descriptions-item>
            </n-descriptions>
          </n-card>
        </n-gi>

        <n-gi>
          <n-card title="Memori">
            <n-descriptions :column="1" size="small">
              <n-descriptions-item label="Terpakai">{{ gib(info.memory.used_bytes) }} / {{ gib(info.memory.total_bytes) }}</n-descriptions-item>
              <n-descriptions-item label="Tersedia">{{ gib(info.memory.available_bytes) }}</n-descriptions-item>
            </n-descriptions>
            <n-progress type="line" :percentage="pct(info.memory.used_bytes, info.memory.total_bytes)" :height="10" style="margin-top: 12px" />
          </n-card>
        </n-gi>

        <n-gi>
          <n-card title="Disk root">
            <n-descriptions :column="1" size="small">
              <n-descriptions-item label="Path">{{ info.disk.path }}</n-descriptions-item>
              <n-descriptions-item label="Terpakai">{{ gib(info.disk.used_bytes) }} / {{ gib(info.disk.total_bytes) }}</n-descriptions-item>
              <n-descriptions-item label="Bebas">{{ gib(info.disk.free_bytes) }}</n-descriptions-item>
            </n-descriptions>
            <n-progress type="line" :percentage="pct(info.disk.used_bytes, info.disk.total_bytes)" :height="10" style="margin-top: 12px" />
          </n-card>
        </n-gi>

        <n-gi>
          <n-card title="Paket scope CVE">
            <n-descriptions :column="1" size="small">
              <n-descriptions-item label="Terpasang terbaca">{{ info.packages?.length ?? 0 }} paket</n-descriptions-item>
              <n-descriptions-item label="Dikumpulkan">{{ info.collected_at }}</n-descriptions-item>
            </n-descriptions>
            <n-alert v-if="info.warnings?.length" type="warning" style="margin-top: 12px">
              {{ info.warnings.join('; ') }}
            </n-alert>
          </n-card>
        </n-gi>
      </n-grid>
    </template>
  </AppLayout>
</template>
