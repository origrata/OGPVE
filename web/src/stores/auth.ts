import { defineStore } from 'pinia'
import { api, type ApiUser } from '../api/client'

interface AuthState {
  user: ApiUser | null
  ready: boolean
  mfaChallengeId: string | null
}

export const useAuthStore = defineStore('auth', {
  state: (): AuthState => ({ user: null, ready: false, mfaChallengeId: null }),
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
    // login mengembalikan 'mfa' bila akun memakai MFA dan kode langkah kedua dibutuhkan.
    async login(username: string, password: string): Promise<'ok' | 'mfa'> {
      const resp = await api.login(username, password)
      if (resp.mfa_required && resp.challenge_id) {
        this.mfaChallengeId = resp.challenge_id
        return 'mfa'
      }
      this.user = resp.user ?? null
      this.mfaChallengeId = null
      this.ready = true
      return 'ok'
    },
    async verifyMFA(code: string): Promise<void> {
      if (!this.mfaChallengeId) {
        throw new Error('Tidak ada tantangan MFA aktif')
      }
      const { user } = await api.mfaVerify(this.mfaChallengeId, code)
      this.user = user
      this.mfaChallengeId = null
      this.ready = true
    },
    async logout(): Promise<void> {
      try {
        await api.logout()
      } finally {
        this.user = null
        this.mfaChallengeId = null
      }
    },
  },
})
