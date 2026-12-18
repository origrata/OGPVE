<script setup lang="ts">
import { h, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  NAlert,
  NButton,
  NCard,
  NDataTable,
  NEmpty,
  NProgress,
  NSpace,
  NTag,
  type DataTableColumns,
} from 'naive-ui'
import AppLayout from '../layouts/AppLayout.vue'
import AppIcon from '../components/AppIcon.vue'
import { api, type Task, type TaskLog } from '../api/client'

const tasks = ref<Task[]>([])
const loading = ref(false)
const error = ref('')
const selected = ref<Task | null>(null)
const logs = ref<TaskLog[]>([])
const logEl = ref<HTMLElement | null>(null)
let timer: ReturnType<typeof setInterval> | undefined

// Log task mengalir saat berjalan — follow bottom agar baris terbaru terlihat.
watch(logs, () => {
  void nextTick(() => {
    if (logEl.value) logEl.value.scrollTop = logEl.value.scrollHeight
  })
})

const statusType: Record<Task['status'], 'default' | 'info' | 'success' | 'error' | 'warning'> = {
  queued: 'default',
  running: 'info',
  success: 'success',
  error: 'error',
  cancelled: 'warning',
}

const columns: DataTableColumns<Task> = [
  { title: 'ID', key: 'id', ellipsis: { tooltip: true } },
  { title: 'Tipe', key: 'type', width: 200 },
  {
    title: 'Status',
    key: 'status',
    width: 110,
    render: (row) => h(NTag, { type: statusType[row.status], size: 'small' }, { default: () => row.status }),
  },
  {
    title: 'Progres',
    key: 'progress_pct',
    width: 120,
    render: (row) => h(NProgress, { percentage: row.progress_pct, showIndicator: false, height: 8 }),
  },
  { title: 'Dibuat', key: 'created_at', width: 170 },
  {
    title: 'Aksi',
    key: 'actions',
    width: 170,
    render: (row) =>
      h(NSpace, null, {
        default: () => [
          h(NButton, { size: 'tiny', onClick: () => selectTask(row) }, { default: () => 'Log' }),
          ...(row.status === 'queued' || row.status === 'running'
            ? [h(NButton, { size: 'tiny', type: 'error', onClick: () => void cancelTask(row) }, { default: () => 'Batalkan' })]
            : []),
        ],
      }),
  },
]

async function loadTasks(keepSelection = true) {
  try {
    const { tasks: list } = await api.listTasks()
    tasks.value = list
    error.value = ''
    if (selected.value && keepSelection) {
      const fresh = list.find((t) => t.id === selected.value?.id)
      if (fresh) {
        selected.value = fresh
        await loadLogs(fresh.id)
      }
    }
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal memuat daftar task'
  }
}

async function loadLogs(id: string) {
  try {
    const { logs: entries } = await api.taskLogs(id)
    logs.value = entries
  } catch {
    logs.value = []
  }
}

async function selectTask(task: Task) {
  selected.value = task
  await loadLogs(task.id)
}

async function enqueueInventory() {
  loading.value = true
  try {
    const task = await api.enqueueInventoryRefresh()
    selected.value = task
    await loadTasks()
    await loadLogs(task.id)
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal membuat task'
  } finally {
    loading.value = false
  }
}

async function cancelTask(task: Task) {
  try {
    await api.cancelTask(task.id)
    await loadTasks()
    if (selected.value?.id === task.id) await selectTask(task)
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Gagal membatalkan task'
  }
}

onMounted(() => {
  void loadTasks(false)
  timer = setInterval(() => void loadTasks(), 1500)
})
onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
})
</script>

<template>
  <AppLayout>
    <div class="page-toolbar">
      <span class="toolbar-meta mono">antrean task · auto-refresh 1,5 dtk</span>
      <n-space>
        <n-button size="small" :loading="loading" @click="enqueueInventory">
          <template #icon><AppIcon name="refresh" :size="15" /></template>
          Refresh inventaris node
        </n-button>
        <n-button size="small" @click="() => loadTasks(false)">Muat ulang</n-button>
      </n-space>
    </div>

    <n-alert v-if="error" type="error" :title="error" style="margin-bottom: 16px" />

    <div class="tasks-layout">
      <n-card :content-style="{ padding: 0 }" class="tasks-table-card">
        <n-data-table
          :columns="columns"
          :data="tasks"
          :row-key="(row: Task) => row.id"
          :loading="loading && tasks.length === 0"
          :row-props="(row: Task) => ({ style: 'cursor: pointer', onClick: () => selectTask(row) })"
          size="small"
        >
          <template #empty>
            <n-empty description="Belum ada task" style="padding: 24px 0" />
          </template>
        </n-data-table>
      </n-card>

      <n-card v-if="selected" class="tasks-log-card" :content-style="{ padding: '16px' }">
        <template #header>
          <div class="log-head">
            <span class="log-head-id mono">task {{ selected.id.slice(0, 8) }}</span>
            <n-tag :type="statusType[selected.status]" size="small">{{ selected.status }}</n-tag>
          </div>
        </template>
        <n-alert v-if="selected.error" type="error" :title="selected.error" style="margin-bottom: 12px" />
        <n-progress :percentage="selected.progress_pct" style="margin-bottom: 12px" />
        <pre ref="logEl" class="task-log mono">{{ logs.map((l) => `[${l.ts}] ${l.level.toUpperCase()} ${l.message}`).join('\n') || '(belum ada log)' }}</pre>
      </n-card>

      <n-card v-else class="tasks-log-card" :content-style="{ padding: '24px' }">
        <div class="log-placeholder">
          <AppIcon name="terminal" :size="28" />
          <p>Pilih task di sebelah kiri untuk melihat lognya.</p>
        </div>
      </n-card>
    </div>
  </AppLayout>
</template>

<style scoped>
.page-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 16px;
  flex-wrap: wrap;
}
.toolbar-meta {
  font-size: 11px;
  letter-spacing: 0.08em;
  text-transform: uppercase;
  color: var(--color-muted-foreground);
}

/* Master-detail: tabel kiri, log kanan (menumpuk di layar sempit). */
.tasks-layout {
  display: grid;
  grid-template-columns: minmax(0, 1.6fr) minmax(320px, 1fr);
  gap: 16px;
  align-items: start;
}
@media (max-width: 1100px) {
  .tasks-layout { grid-template-columns: 1fr; }
}

.tasks-log-card { position: sticky; top: 0; }
@media (max-width: 1100px) {
  .tasks-log-card { position: static; }
}
.log-head {
  display: flex;
  align-items: center;
  gap: 10px;
}
.log-head-id {
  font-size: 12px;
  color: var(--color-muted-foreground);
}

.log-placeholder {
  display: grid;
  justify-items: center;
  gap: 10px;
  padding: 32px 0;
  color: var(--color-muted-foreground);
  text-align: center;
}
.log-placeholder p { margin: 0; font-size: 13px; }

.task-log {
  margin: 0;
  padding: 12px;
  min-height: 180px;
  max-height: 420px;
  overflow: auto;
  background: var(--color-surface-sunken);
  border: 1px solid var(--color-border-subtle);
  border-radius: var(--radius-md);
  font-size: 12px;
  line-height: 1.6;
  white-space: pre-wrap;
  word-break: break-word;
  color: var(--color-foreground-secondary);
}
</style>
