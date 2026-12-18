<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { NAlert, NButton, NSpin } from 'naive-ui'
import AppLayout from '../layouts/AppLayout.vue'
import AppIcon, { type IconName } from '../components/AppIcon.vue'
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
  return days > 0 ? `${days}h ${hours}j` : `${hours}j ${mins}m`
}

// Ambang operasional: <70 aman, 70–89 waspada, >=90 kritis.
function level(p: number): 'ok' | 'warn' | 'crit' {
  if (p >= 90) return 'crit'
  if (p >= 70) return 'warn'
  return 'ok'
}
const levelLabel: Record<'ok' | 'warn' | 'crit', string> = {
  ok: 'aman',
  warn: 'waspada',
  crit: 'kritis',
}

interface Kpi {
  icon: IconName
  label: string
  value: string
  percent: number | null
  sub: string
}

const kpis = computed<Kpi[]>(() => {
  const n = info.value
  if (!n) return []
  const memP = pct(n.memory.used_bytes, n.memory.total_bytes)
  const diskP = pct(n.disk.used_bytes, n.disk.total_bytes)
  return [
    {
      icon: 'cpu',
      label: 'CPU',
      value: `${n.cpu.utilization_percent.toFixed(1)}%`,
      percent: Math.round(n.cpu.utilization_percent),
      sub: `${n.cpu.model || 'model tidak diketahui'}, ${n.cpu.logical_cores} core`,
    },
    {
      icon: 'memory',
      label: 'Memori',
      value: gib(n.memory.used_bytes),
      percent: memP,
      sub: `dari ${gib(n.memory.total_bytes)}, tersedia ${gib(n.memory.available_bytes)}`,
    },
    {
      icon: 'disk',
      label: 'Disk root',
      value: gib(n.disk.used_bytes),
      percent: diskP,
      sub: `${n.disk.path}, bebas ${gib(n.disk.free_bytes)}`,
    },
    {
      icon: 'activity',
      label: 'Uptime',
      value: uptime(n.uptime_seconds),
      percent: null,
      sub: `${n.os_name ?? 'OS'} ${n.os_version_id ?? ''}`.trim(),
    },
  ]
})
</script>

<template>
  <AppLayout>
    <div class="page-toolbar">
      <n-button size="small" :loading="loading" @click="load">
        <template #icon><AppIcon name="refresh" :size="15" /></template>
        Muat ulang
      </n-button>
    </div>

    <n-alert v-if="error" type="error" title="Agent node tidak menjawab" style="margin-bottom: 16px">
      {{ error }} — pastikan <code>ogpve-agent</code> berjalan di node ini.
    </n-alert>

    <n-spin v-if="loading && !info" />
    <template v-else-if="info">
      <section class="kpi-strip card" aria-label="Ringkasan sumber daya">
        <div v-for="(k, i) in kpis" :key="k.label" class="kpi-cell" :class="{ divided: i > 0 }">
          <div class="kpi-head">
            <span class="kpi-icon"><AppIcon :name="k.icon" :size="16" /></span>
            <span class="kpi-label">{{ k.label }}</span>
            <span v-if="k.percent !== null" class="kpi-pill" :class="`pill-${level(k.percent)}`">
              {{ levelLabel[level(k.percent)] }}
            </span>
          </div>
          <div class="kpi-value mono">{{ k.value }}</div>
          <div v-if="k.percent !== null" class="kpi-bar" role="img" :aria-label="`${k.label}: ${k.percent}% terpakai`">
            <span class="kpi-bar-fill" :class="`fill-${level(k.percent)}`" :style="{ width: `${k.percent}%` }" />
          </div>
          <div class="kpi-sub">{{ k.sub }}</div>
        </div>
      </section>

      <section class="detail-grid">
        <div class="card card-pad detail-card">
          <h2 class="detail-title">Node</h2>
          <dl class="detail-list">
            <div><dt>Hostname</dt><dd class="mono">{{ info.hostname }}</dd></div>
            <div><dt>OS</dt><dd>{{ info.os_name }} {{ info.os_version_id }}</dd></div>
            <div><dt>Kernel</dt><dd class="mono">{{ info.kernel_release }}</dd></div>
            <div><dt>Arsitektur</dt><dd class="mono">{{ info.architecture }}</dd></div>
          </dl>
        </div>

        <div class="card card-pad detail-card">
          <h2 class="detail-title">KVM</h2>
          <p class="kvm-status" :class="info.kvm.available ? 'pill-ok' : 'pill-crit'">
            {{ info.kvm.available ? 'Siap' : 'Tidak tersedia' }}
          </p>
          <dl class="detail-list">
            <div><dt>Perangkat</dt><dd class="mono">{{ info.kvm.device }}</dd></div>
            <div><dt>Virtualisasi CPU</dt><dd>{{ info.kvm.cpu_virtualization || '-' }}</dd></div>
            <div><dt>Detail</dt><dd>{{ info.kvm.detail }}</dd></div>
          </dl>
        </div>

        <div class="card card-pad detail-card">
          <h2 class="detail-title">Paket scope CVE</h2>
          <dl class="detail-list">
            <div><dt>Terpasang terbaca</dt><dd class="mono">{{ info.packages?.length ?? 0 }} paket</dd></div>
            <div><dt>Dikumpulkan</dt><dd class="mono">{{ info.collected_at }}</dd></div>
          </dl>
          <n-alert v-if="info.warnings?.length" type="warning" style="margin-top: 12px">
            {{ info.warnings.join('; ') }}
          </n-alert>
        </div>
      </section>
    </template>
  </AppLayout>
</template>

<style scoped>
.page-toolbar {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 12px;
  margin-bottom: 16px;
  flex-wrap: wrap;
}

/* ── KPI strip: satu kartu, sel dipisah divider (bukan kartu-kartu identik) ── */
.kpi-strip {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  margin-bottom: 14px;
  overflow: hidden;
}
.kpi-cell { padding: 18px 20px; min-width: 0; }
.kpi-cell.divided { border-left: 1px solid var(--color-border-subtle); }
@media (max-width: 900px) {
  .kpi-strip { grid-template-columns: 1fr 1fr; }
  .kpi-cell:nth-child(odd) { border-left: none; }
  .kpi-cell:nth-child(n + 3) { border-top: 1px solid var(--color-border-subtle); }
}
@media (max-width: 540px) {
  .kpi-strip { grid-template-columns: 1fr; }
  .kpi-cell.divided { border-left: none; border-top: 1px solid var(--color-border-subtle); }
}
.kpi-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 10px;
}
.kpi-icon {
  display: grid;
  place-items: center;
  width: 28px;
  height: 28px;
  border-radius: var(--radius-sm);
  background: rgba(45, 212, 191, 0.1);
  border: 1px solid rgba(45, 212, 191, 0.25);
  color: #5EEAD4;
}
.kpi-label {
  font-size: 13px;
  font-weight: 600;
  color: var(--color-muted-foreground);
}
.kpi-pill {
  margin-left: auto;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
}
.pill-ok { color: var(--color-success-text); background: var(--color-success-soft); }
.pill-warn { color: var(--color-warning-text); background: var(--color-warning-soft); }
.pill-crit { color: var(--color-danger-text); background: var(--color-danger-soft); }

.kpi-value {
  font-size: 26px;
  font-weight: 600;
  letter-spacing: -0.02em;
  color: var(--color-foreground);
  line-height: 1.2;
}
.kpi-bar {
  height: 6px;
  margin: 10px 0 8px;
  border-radius: 999px;
  background: var(--color-muted);
  overflow: hidden;
}
.kpi-bar-fill {
  display: block;
  height: 100%;
  border-radius: 999px;
  transition: width 300ms ease;
}
.fill-ok { background: var(--color-success); }
.fill-warn { background: var(--color-warning); }
.fill-crit { background: var(--color-danger); }
.kpi-sub {
  font-size: 12px;
  color: var(--color-muted-foreground);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

/* ── Detail cards ── */
.detail-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(280px, 1fr));
  gap: 14px;
}
.detail-card { min-width: 0; }
.detail-title {
  margin-bottom: 14px;
  font-size: 14px;
  font-weight: 600;
}
.detail-list {
  margin: 0;
  display: grid;
  gap: 9px;
}
.detail-list > div {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 16px;
}
.detail-list dt {
  flex-shrink: 0;
  font-size: 12px;
  color: var(--color-muted-foreground);
}
.detail-list dd {
  margin: 0;
  font-size: 13px;
  color: var(--color-foreground-secondary);
  text-align: right;
  overflow-wrap: anywhere;
}
.kvm-status {
  display: inline-block;
  margin: 0 0 14px;
  padding: 3px 10px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 600;
}
</style>