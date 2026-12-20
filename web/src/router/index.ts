import { createRouter, createWebHistory } from 'vue-router'
import LoginView from '../views/LoginView.vue'
import DashboardView from '../views/DashboardView.vue'
import TasksView from '../views/TasksView.vue'
import StoragesView from '../views/StoragesView.vue'
import VMsView from '../views/VMsView.vue'
import ConsoleView from '../views/ConsoleView.vue'
import ContainersView from '../views/ContainersView.vue'
import ContainerConsoleView from '../views/ContainerConsoleView.vue'
import UsersView from '../views/UsersView.vue'
import AuditView from '../views/AuditView.vue'
import TokensView from '../views/TokensView.vue'
import NotificationsView from '../views/NotificationsView.vue'
import NodesView from '../views/NodesView.vue'
import NetworksView from '../views/NetworksView.vue'
import { useAuthStore } from '../stores/auth'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/login', name: 'login', component: LoginView, meta: { public: true } },
    { path: '/', name: 'dashboard', component: DashboardView },
    { path: '/tasks', name: 'tasks', component: TasksView },
    { path: '/storages', name: 'storages', component: StoragesView },
    { path: '/vms', name: 'vms', component: VMsView },
    { path: '/vms/:vmid/console', name: 'vm-console', component: ConsoleView },
    { path: '/containers', name: 'containers', component: ContainersView },
    { path: '/containers/:ctid/console', name: 'ct-console', component: ContainerConsoleView },
    { path: '/users', name: 'users', component: UsersView },
    { path: '/audit', name: 'audit', component: AuditView },
    { path: '/tokens', name: 'tokens', component: TokensView },
    { path: '/notifications', name: 'notifications', component: NotificationsView },
    { path: '/nodes', name: 'nodes', component: NodesView },
    { path: '/networks', name: 'networks', component: NetworksView },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
})

router.beforeEach(async (to) => {
  const auth = useAuthStore()
  if (!auth.ready) {
    await auth.fetchMe()
  }
  const isPublic = to.meta.public === true
  if (!isPublic && !auth.user) {
    return { name: 'login' }
  }
  if (to.path === '/login' && auth.user) {
    return { name: 'dashboard' }
  }
  return true
})

export default router
