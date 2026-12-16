<script setup lang="ts">
import { h, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  NAlert,
  NButton,
  NCard,
  NDataTable,
  NEmpty,
  NProgress,
  NSpace,
  NTag,
  NText,
  type DataTableColumns,
} from 'naive-ui'
import AppLayout from '../layouts/AppLayout.vue'
import { api, type Task, type TaskLog } from '../api/client'

const tasks = ref<Task[]>([])
const loading = ref(false)
const error = ref('')
const selected = ref<Task | null>(null)
const logs = ref<TaskLog[]>([])
let timer: ReturnType<typeof setInterval> | undefined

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
    <div style="display: flex; align-items: center; justify-content: space-between; margin-bottom: 16px">
      <n-text strong style="font-size: 18px">Tasks</n-text>
      <n-space>
        <n-button size="small" :loading="loading" @click="enqueueInventory">Refresh inventaris node</n-button>
        <n-button size="small" @click="() => loadTasks(false)">Muat ulang</n-button>
      </n-space>
    </div>

    <n-alert v-if="error" type="error" :title="error" style="margin-bottom: 16px" />

    <n-card style="margin-bottom: 16px">
      <n-data-table
        :columns="columns"
        :data="tasks"
        :row-key="(row: Task) => row.id"
        :loading="loading && tasks.length === 0"
        :row-props="(row: Task) => ({ style: 'cursor: pointer', onClick: () => selectTask(row) })"
        size="small"
      />
      <n-empty v-if="!loading && tasks.length === 0" description="Belum ada task" style="padding: 24px 0" />
    </n-card>

    <n-card v-if="selected" :title="`Log — ${selected.id}`">
      <template #header-extra>
        <n-tag :type="statusType[selected.status]" size="small">{{ selected.status }}</n-tag>
      </template>
      <n-alert v-if="selected.error" type="error" :title="selected.error" style="margin-bottom: 12px" />
      <n-progress :percentage="selected.progress_pct" style="margin-bottom: 12px" />
      <pre class="task-log">{{ logs.map((l) => `[${l.ts}] ${l.level.toUpperCase()} ${l.message}`).join('\n') || '(belum ada log)' }}</pre>
    </n-card>
  </AppLayout>
</template>

<style scoped>
.task-log {
  margin: 0;
  padding: 12px;
  max-height: 320px;
  overflow: auto;
  background: rgba(0, 0, 0, 0.35);
  border-radius: 6px;
  font-size: 12px;
  white-space: pre-wrap;
  word-break: break-word;
}
</style>
