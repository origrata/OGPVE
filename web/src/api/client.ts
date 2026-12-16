export interface ApiUser {
  id: number
  username: string
  role: string
}

export interface NodeInfo {
  hostname: string
  os_name?: string
  os_id?: string
  os_version_id?: string
  os_version?: string
  kernel_release?: string
  kernel_version?: string
  architecture?: string
  uptime_seconds: number
  boot_time?: string
  cpu: { model: string; logical_cores: number; utilization_percent: number }
  memory: {
    total_bytes: number
    available_bytes: number
    used_bytes: number
    swap_total_bytes: number
    swap_free_bytes: number
  }
  disk: { path: string; total_bytes: number; free_bytes: number; used_bytes: number }
  kvm: {
    available: boolean
    device: string
    device_exists: boolean
    device_accessible: boolean
    cpu_virtualization?: string
    detail: string
  }
  packages?: { name: string; version: string }[]
  warnings?: string[]
  collected_at: string
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', ...(init?.headers ?? {}) },
    ...init,
  })
  const body = (await res.json().catch(() => ({}))) as {
    error?: { code?: string; message?: string }
    user?: ApiUser
  }
  if (!res.ok) {
    throw new Error(body.error?.message ?? `HTTP ${res.status}`)
  }
  return body as T
}

export type TaskStatus = 'queued' | 'running' | 'success' | 'error' | 'cancelled'

export interface Task {
  id: string
  type: string
  status: TaskStatus
  user_id?: number
  progress_pct: number
  error?: string
  cancel_requested: boolean
  created_at: string
  started_at?: string | null
  finished_at?: string | null
}

export interface TaskLog {
  id: number
  task_id: string
  ts: string
  level: string
  message: string
}

export const api = {
  me: () => request<{ user: ApiUser }>('/api/v1/auth/me'),
  login: (username: string, password: string) =>
    request<{ user: ApiUser }>('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  logout: () => request<{ status: string }>('/api/v1/auth/logout', { method: 'POST' }),
  nodeInfo: () => request<NodeInfo>('/api/v1/nodes/local/info'),
  listTasks: () => request<{ tasks: Task[] }>('/api/v1/tasks?limit=100'),
  getTask: (id: string) => request<Task>(`/api/v1/tasks/${encodeURIComponent(id)}`),
  taskLogs: (id: string) =>
    request<{ task_id: string; logs: TaskLog[] }>(`/api/v1/tasks/${encodeURIComponent(id)}/log`),
  enqueueInventoryRefresh: () =>
    request<Task>('/api/v1/nodes/local/tasks/inventory-refresh', { method: 'POST' }),
  cancelTask: (id: string) =>
    request<Task>(`/api/v1/tasks/${encodeURIComponent(id)}/cancel`, { method: 'POST' }),
}
