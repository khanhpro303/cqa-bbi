import { defineStore } from 'pinia'
import { ref } from 'vue'
import api from '../api'
import { rememberTenantPaths } from '../router/tenant-paths'
import type { TenantBanner } from '../components/dashboard/banners'

export interface Tenant {
  id: string
  name: string
  slug: string
  /** First segment of the company's page addresses, chosen by the backend. */
  path?: string
  channels_count?: number
  jobs_count?: number
  /** Saved banner crop: JSON array of percentages, e.g. "[50,30,70]". */
  banner_offsets?: string
  /** The company's own banner photos; absent when it uses the default ones. */
  banners?: TenantBanner[]
  can_edit_banners?: boolean
}

export const useTenantStore = defineStore('tenants', () => {
  const tenants = ref<Tenant[]>([])
  const currentTenant = ref<Tenant | null>(null)

  async function fetchTenants() {
    const { data } = await api.get('/tenants')
    rememberTenantPaths(data)
    tenants.value = data
  }

  async function createTenant(name: string, slug: string) {
    const { data } = await api.post('/tenants', { name, slug })
    rememberTenantPaths([data])
    tenants.value.push(data)
    return data
  }

  function setCurrentTenant(tenant: Tenant) {
    currentTenant.value = tenant
    localStorage.setItem('cqa_current_tenant', tenant.id)
  }

  function loadSavedTenant() {
    const savedId = localStorage.getItem('cqa_current_tenant')
    if (savedId && tenants.value.length) {
      const found = tenants.value.find((t) => t.id === savedId)
      if (found) currentTenant.value = found
    }
  }

  async function deleteTenant(tenantId: string) {
    await api.delete(`/tenants/${tenantId}`)
    tenants.value = tenants.value.filter(t => t.id !== tenantId)
    if (currentTenant.value?.id === tenantId) {
      currentTenant.value = tenants.value[0] || null
      if (currentTenant.value) {
        localStorage.setItem('cqa_current_tenant', currentTenant.value.id)
      } else {
        localStorage.removeItem('cqa_current_tenant')
      }
    }
  }

  return { tenants, currentTenant, fetchTenants, createTenant, deleteTenant, setCurrentTenant, loadSavedTenant }
})
