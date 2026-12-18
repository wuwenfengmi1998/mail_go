import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import {
  getMe,
  ldapLogin as ldapLoginRequest,
  login as loginRequest,
  logout as logoutRequest,
} from '@/api/auth'
import { ApiError, type BanInfo } from '@/api/http'
import type { User } from '@/api/types'
import { applyUserLanguage } from '@/i18n'
import { useMailScrollStore } from '@/stores/mailScroll'
import { useMailSelectionStore } from '@/stores/mailSelection'

export const useAuthStore = defineStore('auth', () => {
  const user = ref<User | null>(null)
  const initialized = ref(false)
  const banned = ref<BanInfo | null>(null)

  const isAuthenticated = computed(() => user.value !== null)
  const isAdmin = computed(() => Boolean(user.value?.is_admin))
  const mustChangePassword = computed(() => Boolean(user.value?.must_change_password))
  const displayName = computed(() =>
    user.value ? `${user.value.username}@${user.value.domain.name}` : '',
  )
  const email = computed(() => user.value?.email ?? '')

  function setUser(data: User | null) {
    user.value = data
    if (data) {
      applyUserLanguage(data.language)
    }
  }

  function setBanned(value: BanInfo | null) {
    banned.value = value
  }

  async function restore(): Promise<boolean> {
    try {
      const data = await getMe()
      setUser(data)
    } catch (error) {
      if (error instanceof ApiError && error.code === 'banned') {
        setBanned(error.ban ?? null)
      }
      setUser(null)
    } finally {
      initialized.value = true
    }
    return user.value !== null
  }

  async function login(account: string, password: string): Promise<User> {
    const data = await loginRequest(account, password)
    setBanned(null)
    setUser(data.user)
    return data.user
  }

  async function ldapLogin(username: string, password: string): Promise<User> {
    const data = await ldapLoginRequest(username, password)
    setBanned(null)
    setUser(data.user)
    return data.user
  }

  function logout() {
    void logoutRequest().catch(() => {})
    useMailSelectionStore().reset()
    useMailScrollStore().reset()
    setUser(null)
  }

  function applyProfile(data: User) {
    setUser(data)
  }

  return {
    user,
    initialized,
    banned,
    isAuthenticated,
    isAdmin,
    mustChangePassword,
    displayName,
    email,
    setUser,
    setBanned,
    restore,
    login,
    ldapLogin,
    logout,
    applyProfile,
  }
})
