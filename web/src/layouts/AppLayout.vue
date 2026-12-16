<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NButton, NLayout, NLayoutContent, NLayoutHeader, NLayoutSider, NMenu, NText, type MenuOption } from 'naive-ui'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()
const router = useRouter()
const route = useRoute()
const activeKey = computed(() => (route.path.startsWith('/tasks') ? '/tasks' : '/'))

const menuOptions: MenuOption[] = [
  { label: 'Dashboard', key: '/' },
  { label: 'Node', key: '/' },
  { label: 'Tasks', key: '/tasks' },
  { label: 'VM & Container — segera', key: 'vms', disabled: true },
  { label: 'Storage — segera', key: 'storage', disabled: true },
  { label: 'Network — segera', key: 'network', disabled: true },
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
        <n-text strong>Dashboard</n-text>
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
