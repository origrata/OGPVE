export interface ApiUser {
  id: number
  username: string
  role: string
  mfa_enabled?: boolean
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
  docker_available?: boolean
  docker_version?: string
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

export interface LoginResponse {
  user?: ApiUser
  mfa_required?: boolean
  challenge_id?: string
}

export const api = {
  me: () => request<{ user: ApiUser }>('/api/v1/auth/me'),
  login: (username: string, password: string) =>
    request<LoginResponse>('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  mfaVerify: (challengeId: string, code: string) =>
    request<{ user: ApiUser }>('/api/v1/auth/mfa/verify', {
      method: 'POST',
      body: JSON.stringify({ challenge_id: challengeId, code }),
    }),
  enrollMFA: (userId: number) =>
    request<{ user_id: number; otpauth_uri: string; secret_base32: string; pending: boolean }>(
      `/api/v1/users/${userId}/mfa/enroll`,
      { method: 'POST' },
    ),
  confirmMFA: (userId: number, code: string) =>
    request<{ mfa_enabled: boolean; recovery_codes: string[] }>(`/api/v1/users/${userId}/mfa/confirm`, {
      method: 'POST',
      body: JSON.stringify({ code }),
    }),
  disableMFA: (userId: number) =>
    request<{ mfa_enabled: boolean }>(`/api/v1/users/${userId}/mfa`, { method: 'DELETE' }),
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
  listNodes: () => request<{ nodes: Node[] }>('/api/v1/nodes'),
  networks: () => request<NetworksResponse>('/api/v1/networks'),
  createNetworkBridge: (input: { name: string; port: string; vlan_aware: boolean }) =>
    request<Task>('/api/v1/networks/bridges', { method: 'POST', body: JSON.stringify(input) }),
  deleteNetworkBridge: (name: string) =>
    request<Task>(`/api/v1/networks/bridges/${encodeURIComponent(name)}`, { method: 'DELETE' }),
  getNode: (hostname: string) => request<Node>(`/api/v1/nodes/${encodeURIComponent(hostname)}`),
  createNode: (input: { hostname: string; agent_url: string }) =>
    request<Node>('/api/v1/nodes', { method: 'POST', body: JSON.stringify(input) }),
  updateNode: (hostname: string, input: { enabled?: boolean; agent_url?: string }) =>
    request<Node>(`/api/v1/nodes/${encodeURIComponent(hostname)}`, { method: 'PUT', body: JSON.stringify(input) }),
  updateVMConfig: (
    vmid: number,
    input: {
      name: string
      cores: number
      memory_mb: number
      machine_type?: string
      bios: string
      boot_order: string
      firewall_enabled?: boolean
    },
  ) => request<VMDetail>(`/api/v1/vms/${vmid}`, { method: 'PUT', body: JSON.stringify(input) }),
  deleteNode: (hostname: string) =>
    request<{ status: string }>(`/api/v1/nodes/${encodeURIComponent(hostname)}`, { method: 'DELETE' }),
  refreshNode: (hostname: string) =>
    request<{ node: Node; info: NodeInfo }>(`/api/v1/nodes/${encodeURIComponent(hostname)}/refresh`, { method: 'POST' }),
  refreshNodeInventory: (hostname: string) =>
    request<Task>(`/api/v1/nodes/${encodeURIComponent(hostname)}/tasks/inventory-refresh`, { method: 'POST' }),
  listStorages: () => request<{ storages: Storage[] }>('/api/v1/storages'),
  createStorage: (name: string, path: string) =>
    request<Storage>('/api/v1/storages', {
      method: 'POST',
      body: JSON.stringify({ name, type: 'dir', path }),
    }),
  deleteStorage: (id: number) =>
    request<{ status: string }>(`/api/v1/storages/${id}`, { method: 'DELETE' }),
  listContent: (storageId: number, kind?: string) =>
    request<{ files: StorageFile[] }>(
      `/api/v1/storages/${storageId}/content${kind ? `?kind=${encodeURIComponent(kind)}` : ''}`,
    ),
  deleteContent: (storageId: number, fileId: number) =>
    request<{ status: string }>(`/api/v1/storages/${storageId}/content/${fileId}`, { method: 'DELETE' }),
  importFromURL: (storageId: number, url: string, filename: string) =>
    request<Task>(`/api/v1/storages/${storageId}/import-url`, {
      method: 'POST',
      body: JSON.stringify({ url, filename }),
    }),
  listVMs: () => request<{ vms: VM[] }>('/api/v1/vms'),
  getVM: (vmid: number) => request<VMDetail>(`/api/v1/vms/${vmid}`),
  createVM: (input: VMCreateInput) =>
    request<VMDetail>('/api/v1/vms', { method: 'POST', body: JSON.stringify(input) }),
  deleteVM: (vmid: number) =>
    request<{ status: string; vmid: number }>(`/api/v1/vms/${vmid}`, { method: 'DELETE' }),
  resizeDisk: (vmid: number, diskId: number, sizeGb: number) =>
    request<VMDisk | Task>(`/api/v1/vms/${vmid}/disks/${diskId}`, {
      method: 'PUT',
      body: JSON.stringify({ size_gb: sizeGb }),
    }),
  qemuArgs: (vmid: number) =>
    request<{ vmid: number; binary: string; args: string[]; command: string; note: string }>(
      `/api/v1/vms/${vmid}/qemu-args`,
    ),
  vmAction: (vmid: number, action: 'start' | 'stop' | 'shutdown' | 'reset' | 'suspend' | 'resume') =>
    request<Task>(`/api/v1/vms/${vmid}/actions/${action}`, { method: 'POST' }),
  listSnapshots: (vmid: number) =>
    request<{ snapshots: VMSnapshot[] }>(`/api/v1/vms/${vmid}/snapshots`),
  createSnapshot: (vmid: number, name: string, description: string) =>
    request<Task>(`/api/v1/vms/${vmid}/snapshots`, {
      method: 'POST',
      body: JSON.stringify({ name, description }),
    }),
  rollbackSnapshot: (vmid: number, snapName: string) =>
    request<Task>(`/api/v1/vms/${vmid}/snapshots/${encodeURIComponent(snapName)}/rollback`, { method: 'POST' }),
  deleteSnapshot: (vmid: number, snapName: string) =>
    request<Task>(`/api/v1/vms/${vmid}/snapshots/${encodeURIComponent(snapName)}`, { method: 'DELETE' }),
  cloneVM: (vmid: number, name: string, targetStorageId?: number | null) =>
    request<Task>(`/api/v1/vms/${vmid}/clone`, {
      method: 'POST',
      body: JSON.stringify({ name, target_storage_id: targetStorageId ?? 0 }),
    }),
  makeTemplate: (vmid: number) =>
    request<VMDetail>(`/api/v1/vms/${vmid}/actions/make-template`, { method: 'POST' }),
  convertToVM: (vmid: number) =>
    request<VMDetail>(`/api/v1/vms/${vmid}/actions/convert-to-vm`, { method: 'POST' }),
  listBackups: (vmid: number) => request<{ backups: Backup[] }>(`/api/v1/vms/${vmid}/backups`),
  createBackup: (vmid: number, storageId: number) =>
    request<Task>(`/api/v1/vms/${vmid}/backup`, {
      method: 'POST',
      body: JSON.stringify({ storage_id: storageId }),
    }),
  restoreBackup: (vmid: number, backupId: string, name: string, targetStorageId?: number | null) =>
    request<Task>(`/api/v1/vms/${vmid}/backups/${encodeURIComponent(backupId)}/restore`, {
      method: 'POST',
      body: JSON.stringify({ name, target_storage_id: targetStorageId ?? 0 }),
    }),
  deleteBackup: (backupId: string) =>
    request<{ status: string }>(`/api/v1/backups/${encodeURIComponent(backupId)}`, { method: 'DELETE' }),
  listSchedules: (vmid: number) =>
    request<{ schedules: BackupSchedule[] }>(`/api/v1/vms/${vmid}/schedules`),
  createSchedule: (vmid: number, input: { storage_id: number; cron: string; keep: number; enabled: boolean }) =>
    request<BackupSchedule>(`/api/v1/vms/${vmid}/schedules`, {
      method: 'POST',
      body: JSON.stringify(input),
    }),
  updateSchedule: (
    vmid: number,
    scheduleId: number,
    input: { storage_id: number; cron: string; keep: number; enabled: boolean },
  ) =>
    request<BackupSchedule>(`/api/v1/vms/${vmid}/schedules/${scheduleId}`, {
      method: 'PUT',
      body: JSON.stringify(input),
    }),
  deleteSchedule: (vmid: number, scheduleId: number) =>
    request<{ status: string }>(`/api/v1/vms/${vmid}/schedules/${scheduleId}`, { method: 'DELETE' }),
  listUsers: () => request<{ users: ApiUser[] }>('/api/v1/users'),
  createUser: (input: { username: string; password: string; role: string }) =>
    request<ApiUser>('/api/v1/users', { method: 'POST', body: JSON.stringify(input) }),
  updateUser: (id: number, input: { role?: string; password?: string }) =>
    request<ApiUser>(`/api/v1/users/${id}`, { method: 'PUT', body: JSON.stringify(input) }),
  deleteUser: (id: number) => request<{ status: string }>(`/api/v1/users/${id}`, { method: 'DELETE' }),
  listTokens: (userId: number) => request<{ tokens: APIToken[] }>(`/api/v1/users/${userId}/tokens`),
  createToken: (userId: number, name: string, expiresInDays?: number) =>
    request<{ id: number; token: string; name: string; expires_at?: string | null }>(
      `/api/v1/users/${userId}/tokens`,
      {
        method: 'POST',
        body: JSON.stringify(expiresInDays ? { name, expires_in_days: expiresInDays } : { name }),
      },
    ),
  deleteToken: (userId: number, tokenId: number) =>
    request<{ status: string }>(`/api/v1/users/${userId}/tokens/${tokenId}`, { method: 'DELETE' }),
  listGroups: () => request<{ groups: Group[] }>('/api/v1/groups'),
  createGroup: (name: string) =>
    request<Group>('/api/v1/groups', { method: 'POST', body: JSON.stringify({ name }) }),
  deleteGroup: (id: number) => request<{ status: string }>(`/api/v1/groups/${id}`, { method: 'DELETE' }),
  addGroupMember: (groupId: number, userId: number) =>
    request<Group>(`/api/v1/groups/${groupId}/members`, {
      method: 'POST',
      body: JSON.stringify({ user_id: userId }),
    }),
  removeGroupMember: (groupId: number, userId: number) =>
    request<{ status: string }>(`/api/v1/groups/${groupId}/members/${userId}`, { method: 'DELETE' }),
  listACL: () => request<{ acl: ACLGrant[] }>('/api/v1/acl'),
  createACL: (input: { subject_type?: string; subject_id: number; path: string; role: string }) =>
    request<ACLGrant>('/api/v1/acl', { method: 'POST', body: JSON.stringify({ subject_type: 'user', ...input }) }),
  deleteACL: (id: number) => request<{ status: string }>(`/api/v1/acl/${id}`, { method: 'DELETE' }),
  listAudit: (limit = 200) =>
    request<{ audit: AuditEntry[] }>(`/api/v1/audit?limit=${limit}`),
  listFirewallRules: (vmid: number) =>
    request<{ rules: FirewallRule[]; firewall_enabled: boolean }>(`/api/v1/vms/${vmid}/firewall/rules`),
  createFirewallRule: (vmid: number, input: FirewallRuleInput) =>
    request<FirewallRule>(`/api/v1/vms/${vmid}/firewall/rules`, {
      method: 'POST',
      body: JSON.stringify(input),
    }),
  deleteFirewallRule: (vmid: number, ruleId: number) =>
    request<{ status: string }>(`/api/v1/vms/${vmid}/firewall/rules/${ruleId}`, { method: 'DELETE' }),
  setFirewall: (vmid: number, enabled: boolean) =>
    request<{ firewall_enabled: boolean; task: Task | null; warning?: string }>(`/api/v1/vms/${vmid}/firewall`, {
      method: 'POST',
      body: JSON.stringify({ enabled }),
    }),
  listHooks: () => request<{ hooks: NotificationHook[] }>('/api/v1/notifications/hooks'),
  createHook: (input: NotificationHookInput) =>
    request<NotificationHook>('/api/v1/notifications/hooks', {
      method: 'POST',
      body: JSON.stringify(input),
    }),
  updateHook: (id: number, input: NotificationHookInput) =>
    request<NotificationHook>(`/api/v1/notifications/hooks/${id}`, {
      method: 'PUT',
      body: JSON.stringify(input),
    }),
  deleteHook: (id: number) =>
    request<{ status: string }>(`/api/v1/notifications/hooks/${id}`, { method: 'DELETE' }),
  listDeliveries: (limit = 100) =>
    request<{ deliveries: NotificationDelivery[] }>(`/api/v1/notifications/deliveries?limit=${limit}`),
  vmGuestInfo: (vmid: number) =>
    request<{
      vmid: number
      available: boolean
      hostname: string
      os_name: string
      interfaces: { name: string; mac?: string; ips: string[] }[]
      updated_at: string | null
    }>(`/api/v1/vms/${vmid}/guest-info`),
  vmMetrics: (vmid: number, limit = 120) =>
    request<{ vmid: number; latest: MetricPoint | null; points: MetricPoint[] }>(
      `/api/v1/vms/${vmid}/metrics?limit=${limit}`,
    ),
  listContainers: () => request<{ containers: Container[] }>('/api/v1/containers'),
  getContainer: (ctid: number) => request<Container>(`/api/v1/containers/${ctid}`),
  createContainer: (input: {
    name: string
    distro: string
    release?: string
    cores: number
    memory_mb: number
    storage_id?: number | null
    bridge?: string
    unprivileged: boolean
    runtime?: string
    docker_image?: string
    docker_command?: string
    docker_env?: string
    docker_ports?: string
    docker_restart?: string
    docker_volumes?: string
  }) => request<Task>('/api/v1/containers', { method: 'POST', body: JSON.stringify(input) }),
  containerLogs: (ctid: number, tail = 200) =>
    request<{ logs: string }>(`/api/v1/containers/${ctid}/logs?tail=${tail}`),
  containerAction: (
    ctid: number,
    action: 'start' | 'stop' | 'shutdown' | 'freeze' | 'unfreeze',
  ) => request<Task>(`/api/v1/containers/${ctid}/actions/${action}`, { method: 'POST' }),
  destroyContainer: (ctid: number) =>
    request<Task>(`/api/v1/containers/${ctid}`, { method: 'DELETE' }),
  listCTSnapshots: (ctid: number) =>
    request<{ snapshots: CTSnapshot[] }>(`/api/v1/containers/${ctid}/snapshots`),
  createCTSnapshot: (ctid: number, name: string, description?: string) =>
    request<Task>(`/api/v1/containers/${ctid}/snapshots`, {
      method: 'POST',
      body: JSON.stringify({ name, description }),
    }),
  rollbackCTSnapshot: (ctid: number, snapName: string) =>
    request<Task>(`/api/v1/containers/${ctid}/snapshots/${snapName}/rollback`, { method: 'POST' }),
  deleteCTSnapshot: (ctid: number, snapName: string) =>
    request<Task>(`/api/v1/containers/${ctid}/snapshots/${snapName}`, { method: 'DELETE' }),
  cloneContainer: (ctid: number, name: string, targetStorageId?: number) =>
    request<Task>(`/api/v1/containers/${ctid}/clone`, {
      method: 'POST',
      body: JSON.stringify({ name, target_storage_id: targetStorageId }),
    }),
}

export interface Group {
  id: number
  name: string
  members: ApiUser[]
  created_at: string
}

export interface ACLGrant {
  id: number
  subject_type: string
  subject_id: number
  username?: string
  path: string
  role: string
  created_at: string
}

export interface APIToken {
  id: number
  user_id: number
  name: string
  last_used_at?: string | null
  expires_at?: string | null
  created_at: string
}

export interface AuditEntry {
  id: number
  user_id?: number | null
  username: string
  action: string
  target: string
  result: string
  ip: string
  created_at: string
}

export interface Container {
  id: number
  ctid: number
  name: string
  node_id: string
  status: 'stopped' | 'running' | 'frozen' | 'creating'
  distro: string
  release: string
  arch: string
  storage_id?: number | null
  cores: number
  memory_mb: number
  bridge: string
  unprivileged: boolean
  runtime: string
  runtime_id?: string
  docker_image?: string
  docker_command?: string
  docker_env?: string
  docker_ports?: string
  docker_restart?: string
  docker_volumes?: string
  created_at: string
}

export interface CTSnapshot {
  id: number
  ctid: number
  name: string
  lxc_name: string
  description: string
  created_at: string
}

export interface FirewallRule {
  id: number
  vmid: number
  direction: 'in' | 'out'
  action: 'accept' | 'drop'
  protocol: 'all' | 'tcp' | 'udp' | 'icmp'
  source: string
  dest_port: string
  comment: string
  position: number
  enabled: boolean
  created_at: string
}

export interface FirewallRuleInput {
  direction: string
  action: string
  protocol: string
  source?: string
  dest_port?: string
  comment?: string
}

export interface NotificationHook {
  id: number
  name: string
  url: string
  events: string
  has_secret: boolean
  enabled: boolean
  created_at: string
}

export interface NotificationHookInput {
  name: string
  url: string
  events?: string
  secret?: string
  enabled?: boolean
}

export interface NotificationDelivery {
  id: number
  hook_id: number
  hook_name: string
  task_id: string
  event: string
  status_code: number
  error?: string
  created_at: string
}

export interface MetricPoint {
  vmid: number
  ts: string
  cpu_percent: number
  mem_rss_bytes: number
  mem_guest_bytes: number
  disk_read_bytes: number
  disk_write_bytes: number
  disk_read_bps: number
  disk_write_bps: number
}

export interface BackupSchedule {
  id: number
  vmid: number
  storage_id: number
  cron: string
  keep: number
  enabled: boolean
  last_run_at?: string | null
  next_run_at?: string | null
  created_at: string
}

export interface Backup {
  id: string
  vmid: number
  vm_name: string
  storage_id: number
  schedule_id?: number | null
  status: 'running' | 'success' | 'error'
  size_bytes: number
  error?: string
  created_at: string
  finished_at?: string | null
}

export interface VMSnapshot {
  id: number
  vm_id: number
  name: string
  description: string
  created_at: string
}

// Unggah berkas storage memakai XMLHttpRequest (fetch tidak punya event
// progress unggah). kind menentukan jalur server: iso atau import.
// onProgress melaporkan persen + byte terkirim/total; AbortSignal membatalkan via xhr.abort().
export function uploadContent(
  storageId: number,
  file: File,
  kind: 'iso' | 'import',
  onProgress?: (percent: number, loaded: number, total: number) => void,
  signal?: AbortSignal,
): Promise<StorageFile> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open(
      'POST',
      `/api/v1/storages/${storageId}/upload?filename=${encodeURIComponent(file.name)}&kind=${kind}`,
    )
    xhr.withCredentials = true
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) {
        onProgress?.(Math.round((e.loaded / Math.max(1, e.total)) * 100), e.loaded, e.total)
      }
    }
    xhr.onload = () => {
      let body = {} as { error?: { message?: string } } & StorageFile
      try {
        body = JSON.parse(xhr.responseText) as typeof body
      } catch {
        // respons non-JSON: status HTTP tetap penentu sukses/gagal
      }
      if (xhr.status >= 200 && xhr.status < 300) {
        resolve(body)
      } else {
        reject(new Error(body.error?.message ?? `Upload gagal (HTTP ${xhr.status})`))
      }
    }
    xhr.onerror = () => reject(new Error('Upload gagal — koneksi terputus'))
    xhr.onabort = () => reject(new Error('Upload dibatalkan'))
    if (signal) {
      if (signal.aborted) xhr.abort()
      else signal.addEventListener('abort', () => xhr.abort(), { once: true })
    }
    xhr.send(file)
  })
}

export interface Node {
  id: number
  hostname: string
  agent_url: string
  info_json?: string
  enabled: boolean
  last_seen_at: string
  created_at: string
  updated_at: string
  online: boolean
}

export interface Storage {
  id: number
  name: string
  type: string
  path: string
  enabled: boolean
  created_at: string
}

export interface StorageFile {
  id: number
  storage_id: number
  kind: string
  filename: string
  size_bytes: number
  sha256: string
  created_at: string
}

export interface VM {
  id: number
  vmid: number
  name: string
  node_id: string
  status: string
  cores: number
  memory_mb: number
  machine_type: string
  bios: string
  boot_order: string
  template: boolean
  firewall_enabled?: boolean
  created_at: string
}

export interface VMDisk {
  id: number
  vm_id: number
  storage_id: number
  bus: string
  position: number
  size_gb: number
  format: string
  filename: string
  cache: string
  readonly: boolean
}

export interface VlanInfo {
  vid: number
  pvid: boolean
  untagged: boolean
}

export interface PortInfo {
  name: string
  vlans: VlanInfo[]
}

export interface BridgeInfo {
  name: string
  vlan_filtering: boolean
  ports: PortInfo[]
  vms?: { vmid: number; name: string }[]
}

export interface InterfaceInfo {
  name: string
  type: 'ethernet' | 'wireless' | 'bridge' | 'other' | string
  mac?: string
  operstate?: string
  ipv4?: string[]
  ssid?: string
  connection?: string
  bridge_port_of?: string
}

export interface NetworksResponse {
  bridges: BridgeInfo[]
  interfaces: InterfaceInfo[]
  backend?: string
}

export interface VMNIC {
  id: number
  vm_id: number
  model: string
  bridge: string
  vlan_tag?: number | null
  mac: string
}

export interface VMDetail {
  vm: VM
  disks: VMDisk[]
  nics: VMNIC[]
  cloudinit?: {
    user: string
    password: string
    sshkeys: string
    ipconfig: string
    nameserver: string
    dns_domain: string
  } | null
}

export interface VMCreateInput {
  name: string
  cores: number
  memory_mb: number
  bios: string
  boot_order: string
  machine_type?: string
  disks: {
    storage_id: number
    bus: string
    size_gb: number
    format: string
    readonly?: boolean
    source_file_id?: number
  }[]
  nics: { bridge: string; vlan_tag?: number | null }[]
  cloudinit?: {
    user: string
    password?: string
    sshkeys: string
    ipconfig: string
    nameserver: string
    dns_domain?: string
    packages: string
    autoinstall?: boolean
  }
  firewall_enabled?: boolean
}
