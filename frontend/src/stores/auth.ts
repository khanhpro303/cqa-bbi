import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { PERMISSION_GROUPS } from '../utils/memberPermissions'
import { forgetChosenLabelSources } from '../utils/meta-labels'
import api from '../api'
import axios from 'axios'

interface User {
  id: string
  email: string
  name: string
  is_admin: boolean
  language: string
  /** What to show; see safeAvatarUrl. */
  avatar?: string
  /** Shown once the user removes their own avatar. */
  zalo_avatar?: string
  /** False until they answer the guide for new users; only then it opens by itself. */
  guide_seen?: boolean
}

export interface TenantPermissions {
  role: string
  permissions: Record<string, string> // { channels: "rw", messages: "r", jobs: "", settings: "" }
}

const protectedAIPermissions = new Set(PERMISSION_GROUPS.filter(group => group.protected).map(group => group.key))

export function hasTenantPermission(tenant: TenantPermissions, resource: string, action: 'r' | 'w' | 'd'): boolean {
  const protectedAI = protectedAIPermissions.has(resource)
  if (tenant.role === 'owner' || (tenant.role === 'admin' && !protectedAI)) return true
  if (tenant.role !== 'admin' && tenant.role !== 'member') return false
  const grant = tenant.permissions[resource] || ''
  if (protectedAI) return (action === 'r' && grant === 'r') || ((action === 'r' || action === 'w') && grant === 'rw')
  return typeof grant === 'string' && grant.includes(action)
}

const skipFacebookAutoLoginKey = 'cqa_skip_facebook_auto_login'

export const useAuthStore = defineStore('auth', () => {
  const user = ref<User | null>(null)
  const accessToken = ref(localStorage.getItem('cqa_access_token') || '')
  const isAuthenticated = computed(() => !!accessToken.value)
  const tenantPerms = ref<TenantPermissions>({ role: '', permissions: {} })

  function canView(resource: string): boolean {
    return hasTenantPermission(tenantPerms.value, resource, 'r')
  }

  function canEdit(resource: string): boolean {
    return hasTenantPermission(tenantPerms.value, resource, 'w')
  }

  async function fetchTenantPermissions(tenantId: string): Promise<TenantPermissions> {
    try {
      const { data } = await api.get(`/tenants/${tenantId}/me`)
      let perms: Record<string, string> = {}
      if (data.permissions) {
        try { perms = JSON.parse(data.permissions) || {} } catch { perms = {} }
      }
      return { role: data.role || '', permissions: perms }
    } catch {
      return { role: '', permissions: {} }
    }
  }

  async function login(email: string, password: string) {
    const { data } = await api.post('/auth/login', { email, password })
    await acceptLogin(data.access_token)
  }

  async function loginWithFacebook(facebookAccessToken: string) {
    const { data } = await api.post('/auth/facebook', { access_token: facebookAccessToken })
    await acceptLogin(data.access_token)
  }

  async function completeFacebookRedirect() {
    // The callback sets an HttpOnly refresh cookie; no Facebook token enters the browser app.
    // Use axios directly so a rejected refresh cannot recurse through the API refresh interceptor.
    const { data } = await axios.post('/api/v1/auth/refresh', {}, { withCredentials: true, timeout: 15000 })
    if (typeof data.access_token !== 'string' || !data.access_token) throw new Error('invalid_login_response')
    await acceptLogin(data.access_token)
  }

  async function acceptLogin(token: string) {
    accessToken.value = token
    localStorage.setItem('cqa_access_token', token)
    sessionStorage.removeItem(skipFacebookAutoLoginKey)
    forgetChosenLabelSources()
    // Refresh token is now set as HttpOnly cookie by backend
    await fetchProfile()
  }

  async function register(name: string, email: string, password: string) {
    const { data } = await api.post('/auth/register', { name, email, password })
    accessToken.value = data.access_token
    localStorage.setItem('cqa_access_token', data.access_token)
    forgetChosenLabelSources()
    await fetchProfile()
  }

  async function fetchProfile() {
    const { data } = await api.get('/profile')
    user.value = data
  }

  async function updateProfile(name: string) {
    const { data } = await api.put('/profile', { name })
    if (user.value) {
      user.value.name = data.name || name
    }
  }

  /** Uploads a cropped photo, picks a mascot by name, or (null) removes the user's own avatar. */
  async function updateAvatar(next: Blob | string | null) {
    const path = '/profile/avatar'
    const send = () => {
      if (next === null) return api.delete(path)
      if (typeof next === 'string') return api.put(path, { mascot: next })
      const form = new FormData()
      form.append('image', next, 'avatar.jpg')
      return api.post(path, form, { headers: { 'Content-Type': 'multipart/form-data' } })
    }
    const { data } = await send()
    if (user.value) user.value = { ...user.value, avatar: data.avatar, zalo_avatar: data.zalo_avatar }
  }

  /** The person started or closed the guide for new users: stop opening it by itself. */
  async function markGuideSeen() {
    if (!user.value || user.value.guide_seen) return
    user.value.guide_seen = true
    try { await api.put('/profile/guide') } catch { /* It opens once more at the next sign-in. */ }
  }

  async function logout() {
    try { await api.post('/auth/logout') } catch { /* ignore */ }
    user.value = null
    accessToken.value = ''
    localStorage.removeItem('cqa_access_token')
    localStorage.removeItem('cqa_refresh_token') // cleanup legacy
    sessionStorage.setItem(skipFacebookAutoLoginKey, '1')
  }

  return { user, accessToken, isAuthenticated, tenantPerms, canView, canEdit, fetchTenantPermissions, login, loginWithFacebook, completeFacebookRedirect, register, fetchProfile, updateProfile, updateAvatar, markGuideSeen, logout }
})
