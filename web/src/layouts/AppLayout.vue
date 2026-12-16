<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NButton, NLayout, NLayoutContent, NLayoutHeader, NLayoutSider, NMenu, NText, type MenuOption } from 'naive-ui'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()
const router = useRouter()
const route = useRoute()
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

const menuOptions: MenuOption[] = [
  { label: 'Dashboard', key: '/' },
  { label: 'Nodes', key: '/nodes' },
  { label: 'Virtual Machines', key: '/vms' },
  { label: 'Storage', key: '/storages' },
  { label: 'Tasks', key: '/tasks' },
  { label: 'Containers', key: '/containers' },
  { label: 'Network — segera', key: 'network', disabled: true },
  { label: 'Audit Log', key: '/audit' },
  { label: 'API Token Saya', key: '/tokens' },
  { label: 'Notifikasi', key: '/notifications' },
  // Menu Users hanya untuk administrator (backend tetap menegakkan User.Modify).
  ...(auth.user?.role === 'administrator' ? [{ label: 'Users & Roles', key: '/users' } as MenuOption] : []),
  { label: 'Security / CVE — segera', key: 'security', disabled: true },
]

function onMenuSelect(key: string) {
  if (key.startsWith('/')) {
    void router.push(key)
  }
}

async function onLogout() {
  await auth.logout()
  void router.push('/login')
}
</script>

<template>
  <n-layout has-sider style="height: 100vh">
    <n-layout-sider bordered :width="228" content-style="padding: 16px 8px;">
      <n-text strong style="font-size: 20px; margin-left: 8px">OGPVE</n-text>
      <n-text depth="3" style="display: block; margin: 4px 8px 16px; font-size: 12px">control plane</n-text>
      <n-menu :options="menuOptions" :value="activeKey" @update:value="onMenuSelect" />
    </n-layout-sider>
    <n-layout>
      <n-layout-header bordered style="height: 56px; display: flex; align-items: center; justify-content: space-between; padding: 0 20px">
        <n-text strong>{{ pageTitle }}</n-text>
        <span>
          <n-text v-if="auth.user" depth="2" style="margin-right: 12px">
            {{ auth.user.username }} ({{ auth.user.role }})
          </n-text>
          <n-button size="small" @click="onLogout">Keluar</n-button>
        </span>
      </n-layout-header>
      <n-layout-content content-style="padding: 20px;">
        <slot />
      </n-layout-content>
    </n-layout>
  </n-layout>
</template>
