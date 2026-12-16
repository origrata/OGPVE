import { defineStore } from 'pinia'
import { api, type ApiUser } from '../api/client'

interface AuthState {
  user: ApiUser | null
  ready: boolean
}

export const useAuthStore = defineStore('auth', {
  state: (): AuthState => ({ user: null, ready: false }),
  actions: {
    async fetchMe(): Promise<void> {
      try {
        const { user } = await api.me()
        this.user = user
      } catch {
        this.user = null
      } finally {
        this.ready = true
      }
    },
    async login(username: string, password: string): Promise<void> {
      const { user } = await api.login(username, password)
      this.user = user
      this.ready = true
    },
    async logout(): Promise<void> {
      try {
        await api.logout()
      } finally {
        this.user = null
      }
    },
  },
})
