import './assets/main.css'

import { createApp } from 'vue'
import { createPinia } from 'pinia'

import App from './App.vue'
import router from './router'
import { i18n } from './i18n'
import { setBannedHandler, setPasswordChangeHandler, setUnauthorizedHandler } from './api/http'
import { useAuthStore } from './stores/auth'
import { useSiteStore } from './stores/site'

const app = createApp(App)
const pinia = createPinia()

app.use(pinia)
app.use(i18n)

const auth = useAuthStore()
const site = useSiteStore()

void site.load()
// 先恢复会话，再安装路由：否则直接打开受保护 URL 时，路由守卫会在
// /api/me 返回前把已登录用户误判为未登录并跳到登录页。
await auth.restore()

setUnauthorizedHandler(() => {
  const wasAuthenticated = auth.isAuthenticated
  auth.logout()
  const current = router.currentRoute.value
  if (wasAuthenticated && current.name !== 'login') {
    router.push({ name: 'login', query: { redirect: current.fullPath, expired: '1' } })
  }
})

setPasswordChangeHandler(() => {
  const current = router.currentRoute.value
  if (current.name !== 'settings') {
    router.push({ name: 'settings', query: { force: '1' } })
  }
})

setBannedHandler((ban) => {
  auth.setBanned(ban)
  const current = router.currentRoute.value
  if (current.name !== 'banned') {
    router.push({ name: 'banned' })
  }
})

app.use(router)
app.mount('#app')
