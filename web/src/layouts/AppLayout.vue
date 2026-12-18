<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import AppIcon, { type IconName } from '../components/AppIcon.vue'

const auth = useAuthStore()
const router = useRouter()
const route = useRoute()

interface NavItem {
  key: string
  label: string
  icon: IconName
  to?: string
  disabled?: boolean
  adminOnly?: boolean
}
interface NavGroup {
  label: string
  items: NavItem[]
}

const navGroups: NavGroup[] = [
  {
    label: 'Infrastruktur',
    items: [
      { key: '/', label: 'Dashboard', icon: 'dashboard', to: '/' },
      { key: '/nodes', label: 'Nodes', icon: 'server', to: '/nodes' },
      { key: '/vms', label: 'Virtual Machines', icon: 'monitor', to: '/vms' },
      { key: '/containers', label: 'Containers', icon: 'box', to: '/containers' },
      { key: '/storages', label: 'Storage', icon: 'database', to: '/storages' },
      { key: 'network', label: 'Network', icon: 'globe', disabled: true },
    ],
  },
  {
    label: 'Operasi',
    items: [
      { key: '/tasks', label: 'Tasks', icon: 'tasks', to: '/tasks' },
      { key: '/notifications', label: 'Notifikasi', icon: 'bell', to: '/notifications' },
    ],
  },
  {
    label: 'Administrasi',
    items: [
      { key: '/users', label: 'Users & Roles', icon: 'users', to: '/users', adminOnly: true },
      { key: '/audit', label: 'Audit Log', icon: 'shield', to: '/audit' },
      { key: '/tokens', label: 'API Token Saya', icon: 'key', to: '/tokens' },
      { key: 'security', label: 'Security / CVE', icon: 'shieldCheck', disabled: true },
    ],
  },
]

const visibleGroups = computed(() =>
  navGroups
    .map((g) => ({
      ...g,
      items: g.items.filter((i) => !i.adminOnly || auth.user?.role === 'administrator'),
    }))
    .filter((g) => g.items.length > 0),
)

const activeKey = computed(() => {
  if (route.path.startsWith('/tasks')) return '/tasks'
  if (route.path.startsWith('/containers')) return '/containers'
  if (route.path.startsWith('/vms')) return '/vms'
  if (route.path.startsWith('/storages')) return '/storages'
  if (route.path.startsWith('/users')) return '/users'
  if (route.path.startsWith('/audit')) return '/audit'
  if (route.path.startsWith('/tokens')) return '/tokens'
  if (route.path.startsWith('/notifications')) return '/notifications'
  if (route.path.startsWith('/nodes')) return '/nodes'
  return '/'
})

const pageTitle = computed(() => {
  if (route.path.startsWith('/tasks')) return 'Tasks'
  if (route.path.startsWith('/containers')) return 'Containers'
  if (route.path.startsWith('/vms')) return 'Virtual Machines'
  if (route.path.startsWith('/storages')) return 'Storage'
  if (route.path.startsWith('/users')) return 'Users & Roles'
  if (route.path.startsWith('/audit')) return 'Audit Log'
  if (route.path.startsWith('/tokens')) return 'API Token Saya'
  if (route.path.startsWith('/notifications')) return 'Notifikasi'
  if (route.path.startsWith('/nodes')) return 'Nodes'
  return 'Dashboard'
})

// ── Mobile drawer ──
const sidebarOpen = ref(false)
watch(() => route.path, () => (sidebarOpen.value = false))

const userInitials = computed(() => {
  const name = auth.user?.username ?? '?'
  const parts = name.split(/[\s._-]+/).filter(Boolean)
  if (parts.length >= 2) return (parts[0][0] + parts[1][0]).toUpperCase()
  return name.slice(0, 2).toUpperCase()
})

async function onLogout() {
  await auth.logout()
  void router.push('/login')
}
</script>

<template>
  <div class="shell">
    <aside class="sidebar" :class="{ open: sidebarOpen }" aria-label="Navigasi utama">
      <div class="sidebar-brand">
        <svg class="brand-mark" width="30" height="30" viewBox="0 0 30 30" aria-hidden="true">
          <rect x="1.5" y="1.5" width="27" height="27" rx="7" fill="none" style="stroke: var(--color-accent)" stroke-width="2" />
          <rect x="9" y="9" width="12" height="12" rx="3.5" style="fill: var(--color-accent)" />
        </svg>
        <span class="brand-text">
          <strong>OGPVE</strong>
          <small>control plane</small>
        </span>
        <button class="sidebar-close" type="button" aria-label="Tutup menu" @click="sidebarOpen = false">
          <AppIcon name="close" :size="18" />
        </button>
      </div>

      <nav class="sidebar-nav">
        <div v-for="group in visibleGroups" :key="group.label" class="nav-group">
          <span class="nav-group-label">{{ group.label }}</span>
          <template v-for="item in group.items" :key="item.key">
            <component
              :is="item.to ? 'router-link' : 'span'"
              :to="item.to"
              class="nav-item"
              :class="{
                active: activeKey === item.key && !item.disabled,
                disabled: item.disabled,
              }"
              :aria-disabled="item.disabled || undefined"
              :aria-current="activeKey === item.key && !item.disabled ? 'page' : undefined"
            >
              <AppIcon :name="item.icon" :size="17" />
              <span class="nav-label">{{ item.label }}</span>
              <span v-if="item.disabled" class="nav-soon">segera</span>
            </component>
          </template>
        </div>
      </nav>

      <div class="sidebar-user">
        <span class="user-avatar mono" aria-hidden="true">{{ userInitials }}</span>
        <span class="user-meta">
          <strong>{{ auth.user?.username ?? '—' }}</strong>
          <small class="mono">{{ auth.user?.role ?? '' }}</small>
        </span>
        <button class="user-logout" type="button" aria-label="Keluar" title="Keluar" @click="onLogout">
          <AppIcon name="logout" :size="17" />
        </button>
      </div>
    </aside>

    <div v-if="sidebarOpen" class="sidebar-scrim" @click="sidebarOpen = false" aria-hidden="true" />

    <div class="main">
      <header class="topbar">
        <button
          class="topbar-burger"
          type="button"
          aria-label="Buka menu"
          @click="sidebarOpen = true"
        >
          <AppIcon name="menu" :size="20" />
        </button>
        <h1 class="topbar-title">{{ pageTitle }}</h1>
      </header>
      <main class="content">
        <slot />
      </main>
    </div>
  </div>
</template>

<style scoped>
.shell {
  display: flex;
  height: 100svh;
  overflow: hidden;
  background: var(--color-background);
}

/* ── Sidebar ── */
.sidebar {
  display: flex;
  flex-direction: column;
  width: 248px;
  flex-shrink: 0;
  background: #0D1424;
  border-right: 1px solid rgba(148, 163, 184, 0.08);
}

.sidebar-brand {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 18px 16px 14px;
}
.brand-mark { flex-shrink: 0; }
.brand-text {
  display: flex;
  flex-direction: column;
  line-height: 1.15;
}
.brand-text strong {
  font-size: 16px;
  font-weight: 700;
  letter-spacing: 0.02em;
  color: var(--color-foreground);
}
.brand-text small {
  font-family: var(--font-mono);
  font-size: 10px;
  letter-spacing: 0.14em;
  text-transform: uppercase;
  color: var(--color-muted-foreground);
}
.sidebar-close {
  display: none;
  margin-left: auto;
  min-width: 40px;
  min-height: 40px;
  border: 0;
  border-radius: var(--radius-md);
  background: transparent;
  color: var(--color-muted-foreground);
}
.sidebar-close:hover { background: var(--color-muted); color: var(--color-foreground); }

.sidebar-nav {
  flex: 1;
  overflow-y: auto;
  padding: 4px 10px 16px;
}

.nav-group + .nav-group { margin-top: 18px; }
.nav-group-label {
  display: block;
  padding: 0 12px 6px;
  font-family: var(--font-mono);
  font-size: 10px;
  font-weight: 600;
  letter-spacing: 0.12em;
  text-transform: uppercase;
  color: #5B6B84;
}

.nav-item {
  position: relative;
  display: flex;
  align-items: center;
  gap: 10px;
  min-height: 38px;
  padding: 0 12px;
  margin-bottom: 2px;
  border-radius: var(--radius-md);
  color: #94A3B8;
  font-size: 13px;
  font-weight: 500;
  text-decoration: none !important;
  transition: background-color 150ms ease, color 150ms ease;
}
.nav-item:hover {
  background: rgba(148, 163, 184, 0.07);
  color: #E2E8F0;
}
.nav-item.active {
  background: rgba(34, 197, 94, 0.1);
  color: #4ADE80;
  font-weight: 600;
}
.nav-item.active::before {
  content: '';
  position: absolute;
  left: -10px;
  top: 50%;
  transform: translateY(-50%);
  width: 3px;
  height: 18px;
  border-radius: 0 3px 3px 0;
  background: var(--color-accent);
}
.nav-item.disabled {
  opacity: 0.45;
  cursor: default;
  pointer-events: none;
}
.nav-soon {
  margin-left: auto;
  padding: 2px 6px;
  border: 1px solid var(--color-border-subtle);
  border-radius: 999px;
  font-family: var(--font-mono);
  font-size: 9px;
  letter-spacing: 0.06em;
  text-transform: uppercase;
  color: var(--color-muted-foreground);
}

/* ── User block ── */
.sidebar-user {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 12px 14px;
  border-top: 1px solid rgba(148, 163, 184, 0.08);
}
.user-avatar {
  display: grid;
  place-items: center;
  width: 34px;
  height: 34px;
  flex-shrink: 0;
  border-radius: var(--radius-md);
  background: rgba(34, 197, 94, 0.12);
  border: 1px solid rgba(34, 197, 94, 0.25);
  color: #4ADE80;
  font-size: 12px;
  font-weight: 700;
}
.user-meta {
  display: flex;
  flex-direction: column;
  min-width: 0;
  line-height: 1.25;
}
.user-meta strong {
  font-size: 13px;
  font-weight: 600;
  color: var(--color-foreground);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.user-meta small {
  font-size: 10px;
  color: var(--color-muted-foreground);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.user-logout {
  margin-left: auto;
  display: grid;
  place-items: center;
  min-width: 36px;
  min-height: 36px;
  border: 0;
  border-radius: var(--radius-md);
  background: transparent;
  color: var(--color-muted-foreground);
  transition: background-color 150ms ease, color 150ms ease;
}
.user-logout:hover { background: rgba(239, 68, 68, 0.12); color: #F87171; }

/* ── Main column ── */
.main {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-width: 0;
}

.topbar {
  position: sticky;
  top: 0;
  z-index: 5;
  display: flex;
  align-items: center;
  gap: 8px;
  height: 56px;
  flex-shrink: 0;
  padding: 0 20px;
  background: rgba(11, 17, 32, 0.82);
  backdrop-filter: blur(12px);
  border-bottom: 1px solid rgba(148, 163, 184, 0.08);
}
.topbar-burger {
  display: none;
  min-width: 44px;
  min-height: 44px;
  border: 0;
  border-radius: var(--radius-md);
  background: transparent;
  color: var(--color-foreground-secondary);
}
.topbar-burger:hover { background: var(--color-muted); }
.topbar-title {
  font-size: 15px;
  font-weight: 600;
  letter-spacing: -0.01em;
}

.content {
  flex: 1;
  overflow-y: auto;
  padding: 24px;
}

/* ── Mobile: sidebar jadi drawer ── */
.sidebar-scrim {
  position: fixed;
  inset: 0;
  z-index: 40;
  background: rgba(2, 6, 17, 0.6);
  backdrop-filter: blur(2px);
}

@media (max-width: 900px) {
  .sidebar {
    position: fixed;
    inset: 0 auto 0 0;
    z-index: 50;
    transform: translateX(-100%);
    transition: transform 200ms ease;
    box-shadow: var(--shadow-lg);
  }
  .sidebar.open { transform: translateX(0); }
  .sidebar-close { display: grid; place-items: center; }
  .nav-item { min-height: 44px; } /* touch target */
  .topbar-burger { display: grid; place-items: center; }
  .content { padding: 16px; }
}

@media (prefers-reduced-motion: reduce) {
  .sidebar { transition: none; }
}
</style>