import { defineStore } from 'pinia'
import { ref } from 'vue'
import api from '../api'

export interface TenantUser {
  user_id: string
  email: string
  name: string
  role: string
  permissions: string
  avatar?: string
}

export const useUserStore = defineStore('users', () => {
  const users = ref<TenantUser[]>([])
  let activeTenantId = ''
  let listRequest = 0

  async function fetchUsers(tenantId: string) {
    if (activeTenantId !== tenantId) {
      activeTenantId = tenantId
      users.value = []
    }
    const request = ++listRequest
    const { data } = await api.get(`/tenants/${tenantId}/users`)
    if (request === listRequest) users.value = data || []
  }

  async function inviteUser(tenantId: string, payload: { email: string; role: string; password?: string }) {
    const { data } = await api.post(`/tenants/${tenantId}/users/invite`, payload)
    if (activeTenantId === tenantId) users.value.push(data)
    return data
  }

  async function updateRole(tenantId: string, userId: string, role: string, permissions?: string) {
    const { data } = await api.put(`/tenants/${tenantId}/users/${userId}/role`, { role, permissions })
    if (activeTenantId !== tenantId) return
    const u = users.value.find(u => u.user_id === userId)
    if (u) {
      u.role = role
      u.permissions = data?.permissions || ''
    }
  }

  async function removeUser(tenantId: string, userId: string) {
    await api.delete(`/tenants/${tenantId}/users/${userId}`)
    if (activeTenantId === tenantId) users.value = users.value.filter(u => u.user_id !== userId)
  }

  return { users, fetchUsers, inviteUser, updateRole, removeUser }
})
