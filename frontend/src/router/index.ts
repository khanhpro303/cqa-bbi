import { createRouter, createWebHistory, type RouteLocationNormalized } from 'vue-router'
import { hasTenantPermission, useAuthStore, type TenantPermissions } from '../stores/auth'
import api from '../api'
import { rememberReturnTarget } from '../utils/internal-work-return'
import { sepayOAuthCallbackKeys } from '../utils/sepay-oauth'
import { forgetJobPaths, hasJobPath, isJobID, jobIDForPath, rememberJobPaths, withJobPaths } from './job-paths'
import { forgetTenantPaths, rememberTenantPaths, tenantIDForPath, withTenantPaths } from './tenant-paths'

// Permission denied message (set by guard, consumed by layout)
export let permissionDeniedMsg = ''
export function clearPermissionDeniedMsg() { permissionDeniedMsg = '' }

// Cache validated tenant IDs to avoid repeated API calls
const validTenantIds = new Set<string>()
let loadedPermsTenantId = ''
const pendingTenantPerms = new WeakMap<RouteLocationNormalized, TenantPermissions>()

const tenantIDPattern = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i

// The company ID behind a short address such as /bbi, or undefined when the
// segment is an ID already or names no company this person belongs to.
async function findTenantID(segment: string): Promise<string | undefined> {
  if (validTenantIds.has(segment) || tenantIDPattern.test(segment)) return undefined
  if (!tenantIDForPath(segment)) {
    const { data } = await api.get('/tenants')
    rememberTenantPaths(data)
  }
  return tenantIDForPath(segment)
}

// The job ID behind a readable address such as cskh-fanpage-979e984c, or
// undefined when it names no job of the company.
async function findJobID(tenantId: string, segment: string): Promise<string | undefined> {
  const known = isJobID(segment) ? hasJobPath(segment) && segment : jobIDForPath(tenantId, segment)
  if (known) return known
  try {
    const { data } = await api.get(isJobID(segment) ? `/tenants/${tenantId}/jobs/${segment}` : `/tenants/${tenantId}/jobs`)
    rememberJobPaths([data].flat())
  } catch { /* an ID opens without its name */ }
  return isJobID(segment) ? segment : jobIDForPath(tenantId, segment)
}

const router = createRouter({
  history: withJobPaths(withTenantPaths(createWebHistory())),
  routes: [
    {
      path: '/setup',
      name: 'setup',
      component: () => import('../views/Setup.vue'),
      meta: { layout: 'auth', guest: true },
    },
    {
      path: '/login',
      name: 'login',
      component: () => import('../views/Login.vue'),
      meta: { layout: 'auth', guest: true },
    },
    {
      path: '/',
      name: 'tenants',
      component: () => import('../views/Tenants.vue'),
      meta: { requiresAuth: true },
    },
    {
      path: '/:tenantId',
      meta: { requiresAuth: true, validateTenant: true },
      children: [
        {
          path: '',
          name: 'dashboard',
          component: () => import('../views/Dashboard.vue'),
        },
        {
          path: 'channels',
          name: 'channels',
          component: () => import('../views/Channels.vue'),
          meta: { perm: 'channels' },
        },
        {
          path: 'channels/:channelId',
          name: 'channel-detail',
          component: () => import('../views/Channels/ChannelDetail.vue'),
          meta: { perm: 'channels' },
        },
        {
          path: 'messages',
          name: 'messages',
          component: () => import('../views/Messages.vue'),
          meta: { perm: 'messages', fill: true },
        },
        {
          path: 'service-quality',
          name: 'service-quality',
          component: () => import('../views/ServiceQuality.vue'),
          meta: { perm: 'service_quality' },
        },
        {
          path: 'jobs',
          name: 'jobs',
          component: () => import('../views/Jobs/JobList.vue'),
          meta: { perm: 'jobs' },
        },
        {
          path: 'jobs/create',
          name: 'job-create',
          component: () => import('../views/Jobs/JobCreate.vue'),
          meta: { perm: 'jobs', permAction: 'w' },
        },
        {
          path: 'jobs/:jobId',
          name: 'job-detail',
          component: () => import('../views/Jobs/JobDetail.vue'),
          meta: { perm: 'jobs' },
        },
        {
          path: 'jobs/:jobId/edit',
          name: 'job-edit',
          component: () => import('../views/Jobs/JobEdit.vue'),
          meta: { perm: 'jobs', permAction: 'w' },
        },
        {
          path: 'activity-logs',
          name: 'activity-logs',
          component: () => import('../views/ActivityLogs.vue'),
          meta: { perm: 'logs' },
        },
        {
          path: 'cost-logs',
          name: 'cost-logs',
          component: () => import('../views/CostLogs.vue'),
          meta: { perm: 'logs' },
        },
        {
          path: 'ops-reports',
          name: 'ops-reports',
          component: () => import('../views/OpsReports.vue'),
          meta: { perm: 'reports' },
        },
        {
          path: 'chat-memory',
          name: 'chat-memory',
          component: () => import('../views/ChatMemory.vue'),
        },
        {
          path: 'agent-memory',
          name: 'agent-memory',
          component: () => import('../views/AgentMemory.vue'),
        },
        {
          path: 'notifications',
          name: 'notifications',
          component: () => import('../views/NotificationLogs.vue'),
          meta: { anyPerm: ['jobs', 'logs'] },
        },
        {
          path: 'mcp',
          name: 'mcp',
          component: () => import('../views/MCPConnections.vue'),
          meta: { perm: 'settings' },
        },
        {
          path: 'knowledge',
          name: 'knowledge',
          component: () => import('../views/Knowledge.vue'),
          meta: { perm: 'knowledge' },
        },
        {
          path: 'recommendations',
          name: 'recommendations',
          component: () => import('../views/Recommendations.vue'),
          meta: { perm: 'ai_agents' },
        },
        {
          path: 'ai-engines',
          name: 'ai-engines',
          component: () => import('../views/AIEngines.vue'),
          meta: { perm: 'ai_engines' },
        },
        {
          path: 'ai-agents',
          name: 'ai-agents',
          component: () => import('../views/AIAgents.vue'),
          meta: { anyPerm: ['ai_agent_management', 'sales_agent_management'] },
        },
        {
          path: 'my-assistants',
          name: 'my-assistants',
          component: () => import('../views/MyAssistants.vue'),
          meta: { perm: 'personal_assistants' },
        },
        {
          path: 'sales-missions',
          name: 'sales-missions',
          component: () => import('../views/AIAgents.vue'),
          meta: { perm: 'sales_missions' },
        },
        {
          path: 'crm',
          name: 'crm',
          component: () => import('../views/CRM.vue'),
          meta: { anyPerm: ['crm', 'orders'] },
        },
        {
          path: 'dropship',
          name: 'dropship',
          component: () => import('../views/Dropship.vue'),
          meta: { perm: 'dropship' },
        },
        {
          path: 'users',
          name: 'users',
          component: () => import('../views/Users.vue'),
          meta: { perm: 'settings' },
        },
        {
          path: 'settings',
          name: 'settings',
          component: () => import('../views/Settings.vue'),
          meta: { anyPerm: ['settings', 'ai_configuration'] },
        },
      ],
    },
    // Catch-all 404
    {
      path: '/:pathMatch(.*)*',
      name: 'not-found',
      component: () => import('../views/NotFound.vue'),
    },
  ],
})

// Cache setup status to avoid repeated API calls
let setupChecked = false
let needsSetup = false

export function markSetupComplete() {
  needsSetup = false
}

router.beforeEach(async (to) => {
  // Check if initial setup is needed (only once per session)
  if (!setupChecked) {
    try {
      const { data } = await api.get('/setup/status')
      needsSetup = data.needs_setup
    } catch {
      needsSetup = false
    }
    setupChecked = true
  }

  // Redirect to setup if needed
  if (needsSetup && to.name !== 'setup') {
    return { name: 'setup' }
  }
  // Redirect away from setup if already completed
  if (!needsSetup && to.name === 'setup') {
    return { name: 'login' }
  }

  const token = localStorage.getItem('cqa_access_token')
  if (to.meta.requiresAuth && !token) {
    rememberReturnTarget(to.fullPath)
    return { name: 'login' }
  }
  if (to.meta.guest && token) {
    return { path: '/' }
  }

  // Validate tenant exists and ensure tenant permissions are loaded before
  // rendering tenant views so admin-only layout blocks (e.g. above the banner)
  // and navigation items do not pop in after mount.
  if (to.meta.validateTenant && to.params.tenantId) {
    const tid = to.params.tenantId as string
    try {
      const tenantId = await findTenantID(tid)
      if (tenantId) {
        return { name: to.name!, params: { ...to.params, tenantId }, query: to.query, hash: to.hash, replace: true }
      }
    } catch {
      return { name: 'not-found' }
    }
    const authStore = useAuthStore()
    const needsPerms = loadedPermsTenantId !== tid || !authStore.tenantPerms.role
    let permissions: TenantPermissions
    try {
      const [requestedPermissions, tenant] = await Promise.all([
        needsPerms ? authStore.fetchTenantPermissions(tid) : authStore.tenantPerms,
        validTenantIds.has(tid) ? undefined : api.get(`/tenants/${tid}`),
      ])
      permissions = requestedPermissions
      if (tenant) rememberTenantPaths([tenant.data])
      validTenantIds.add(tid)
    } catch {
      return { name: 'not-found' }
    }

    // Former deep links remain valid with the destination's own permissions.
    if (to.name === 'ai-agents') {
      if (sepayOAuthCallbackKeys.some(key => key in to.query)) {
        return { name: 'ai-engines', params: to.params, query: to.query, hash: to.hash, replace: true }
      }
      const canOpenAgents = ['ai_agent_management', 'sales_agent_management']
        .some(resource => hasTenantPermission(permissions, resource, 'r'))
      if (to.query.tab === 'missions' || (to.query.tab === 'sales-test' && !canOpenAgents)) {
        return { name: 'sales-missions', params: to.params, query: to.query, hash: to.hash, replace: true }
      }
    }

    // Check permission for tenant routes
    const perm = to.meta.perm as string | undefined
    const anyPerm = to.meta.anyPerm as string[] | undefined
    if (anyPerm && !anyPerm.some(p => hasTenantPermission(permissions, p, 'r'))) {
      permissionDeniedMsg = 'Bạn không có quyền truy cập trang này'
      return { path: `/${tid}` }
    }
    if (perm) {
      const action = to.meta.permAction === 'w' ? 'w' : 'r'
      const readPerm = to.meta.readPerm as string | undefined
      if (!hasTenantPermission(permissions, perm, action) ||
          (readPerm && !hasTenantPermission(permissions, readPerm, 'r'))) {
        permissionDeniedMsg = 'Bạn không có quyền truy cập trang này'
        return { path: `/${tid}` }
      }
    }
    if (to.params.jobId) {
      const segment = String(to.params.jobId)
      const jobId = await findJobID(tid, segment)
      // The address stays, so a reload can open it once the server answers again.
      if (!jobId) return { name: 'not-found', params: { pathMatch: to.path.slice(1).split('/') }, query: to.query, hash: to.hash }
      if (jobId !== segment) {
        return { name: to.name!, params: { ...to.params, jobId }, query: to.query, hash: to.hash, replace: true }
      }
    }
    if (needsPerms) pendingTenantPerms.set(to, permissions)
  }
})

router.afterEach((to, _from, failure) => {
  if (failure) return
  const permissions = pendingTenantPerms.get(to)
  if (permissions) {
    useAuthStore().tenantPerms = permissions
    loadedPermsTenantId = permissions.role ? String(to.params.tenantId) : ''
  }
})

// Auto-reload when JS chunks are stale after deployment
router.onError((error) => {
  if (error.message.includes('dynamically imported module') || error.message.includes('Failed to fetch')) {
    window.location.reload()
  }
})

// Clear cache on logout
export function clearTenantCache() {
  validTenantIds.clear()
  forgetTenantPaths()
  forgetJobPaths()
  loadedPermsTenantId = ''
}

export default router
