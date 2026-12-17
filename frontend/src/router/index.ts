import { createRouter, createWebHistory } from 'vue-router'
import { useAuthStore } from '@/stores/auth'

declare module 'vue-router' {
  interface RouteMeta {
    blank?: boolean
    requiresAuth?: boolean
    requiresAdmin?: boolean
  }
}

const router = createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes: [
    {
      path: '/',
      redirect: { name: 'folder', params: { name: 'INBOX' } },
    },
    {
      path: '/login',
      name: 'login',
      component: () => import('@/views/LoginView.vue'),
      meta: { blank: true },
    },
    {
      path: '/banned',
      name: 'banned',
      component: () => import('@/views/BannedView.vue'),
      meta: { blank: true },
    },
    {
      path: '/search',
      name: 'search',
      component: () => import('@/views/SearchView.vue'),
      meta: { requiresAuth: true },
    },
    {
      path: '/folder/:name',
      name: 'folder',
      component: () => import('@/views/FolderView.vue'),
      meta: { requiresAuth: true },
    },
    {
      path: '/folder/:name/:id(\\d+)',
      name: 'mail',
      component: () => import('@/views/MailView.vue'),
      meta: { requiresAuth: true },
    },
    {
      path: '/compose',
      name: 'compose',
      component: () => import('@/views/ComposeView.vue'),
      meta: { requiresAuth: true },
    },
    {
      path: '/settings',
      name: 'settings',
      component: () => import('@/views/SettingsView.vue'),
      meta: { requiresAuth: true },
    },
    {
      path: '/contacts',
      name: 'contacts',
      component: () => import('@/views/ContactsView.vue'),
      meta: { requiresAuth: true },
    },
    {
      path: '/calendar',
      name: 'calendar',
      component: () => import('@/views/CalendarView.vue'),
      meta: { requiresAuth: true },
    },
    {
      path: '/todos',
      name: 'todos',
      component: () => import('@/views/TodosView.vue'),
      meta: { requiresAuth: true },
    },
    // 旧路径兼容
    { path: '/inbox', redirect: { name: 'folder', params: { name: 'INBOX' } } },
    {
      path: '/inbox/:id(\\d+)',
      redirect: (to) => ({ name: 'mail', params: { name: 'INBOX', id: to.params.id } }),
    },
    { path: '/sent', redirect: { name: 'folder', params: { name: 'Sent' } } },
    {
      path: '/sent/:id(\\d+)',
      redirect: (to) => ({ name: 'mail', params: { name: 'Sent', id: to.params.id } }),
    },
    { path: '/drafts', redirect: { name: 'folder', params: { name: 'Drafts' } } },
    {
      path: '/drafts/:id(\\d+)',
      redirect: (to) => ({ name: 'mail', params: { name: 'Drafts', id: to.params.id } }),
    },
    {
      path: '/admin',
      component: () => import('@/components/layout/AdminLayout.vue'),
      meta: { requiresAuth: true, requiresAdmin: true },
      children: [
        {
          path: '',
          name: 'admin-dashboard',
          component: () => import('@/views/admin/DashboardView.vue'),
        },
        {
          path: 'domains',
          name: 'admin-domains',
          component: () => import('@/views/admin/DomainsView.vue'),
        },
        {
          path: 'domains/new',
          name: 'admin-domain-new',
          component: () => import('@/views/admin/DomainFormView.vue'),
        },
        {
          path: 'domains/:id(\\d+)/edit',
          name: 'admin-domain-edit',
          component: () => import('@/views/admin/DomainFormView.vue'),
        },
        {
          path: 'domains/:id(\\d+)/dns',
          name: 'admin-domain-dns',
          component: () => import('@/views/admin/DnsHintView.vue'),
        },
        {
          path: 'users',
          name: 'admin-users',
          component: () => import('@/views/admin/UsersView.vue'),
        },
        {
          path: 'users/new',
          name: 'admin-user-new',
          component: () => import('@/views/admin/UserFormView.vue'),
        },
        {
          path: 'users/:id(\\d+)/edit',
          name: 'admin-user-edit',
          component: () => import('@/views/admin/UserFormView.vue'),
        },
        {
          path: 'mails',
          name: 'admin-mails',
          component: () => import('@/views/admin/MailsView.vue'),
        },
        {
          path: 'files',
          name: 'admin-files',
          component: () => import('@/views/admin/FilesView.vue'),
        },
        {
          path: 'mails/:id(\\d+)',
          name: 'admin-mail',
          component: () => import('@/views/admin/AdminMailView.vue'),
        },
        {
          path: 'outbound',
          name: 'admin-outbound',
          component: () => import('@/views/admin/OutboundView.vue'),
        },
        {
          path: 'protocol-logs',
          name: 'admin-protocol-logs',
          component: () => import('@/views/admin/ProtocolLogsView.vue'),
        },
        {
          path: 'unmatched-mails',
          name: 'admin-unmatched-mails',
          component: () => import('@/views/admin/UnmatchedMailsView.vue'),
        },
        {
          path: 'unmatched-mails/:id(\\d+)',
          name: 'admin-unmatched-mail',
          component: () => import('@/views/admin/UnmatchedMailView.vue'),
        },
        {
          path: 'connections',
          name: 'admin-connections',
          component: () => import('@/views/admin/ConnectionsView.vue'),
        },
        {
          path: 'bans',
          name: 'admin-bans',
          component: () => import('@/views/admin/BansView.vue'),
        },
        {
          path: 'avatar-settings',
          name: 'admin-avatar-settings',
          component: () => import('@/views/admin/AvatarSettingsView.vue'),
        },
      ],
    },
    {
      path: '/:pathMatch(.*)*',
      name: 'not-found',
      component: () => import('@/views/NotFoundView.vue'),
    },
  ],
})

router.beforeEach((to) => {
  const auth = useAuthStore()
  if (auth.banned && to.name !== 'banned' && to.name !== 'login') {
    return { name: 'banned' }
  }
  if (to.meta.requiresAuth || to.meta.requiresAdmin) {
    if (!auth.isAuthenticated) {
      return { name: 'login', query: { redirect: to.fullPath } }
    }
    if (to.meta.requiresAdmin && !auth.isAdmin) {
      return { name: 'folder', params: { name: 'INBOX' } }
    }
    if (auth.mustChangePassword && to.name !== 'settings' && to.name !== 'login') {
      return { name: 'settings', query: { force: '1' } }
    }
  }
  if (to.name === 'login' && auth.isAuthenticated) {
    return { name: 'folder', params: { name: 'INBOX' } }
  }
  return true
})

export default router
