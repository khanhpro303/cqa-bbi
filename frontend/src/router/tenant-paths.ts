import { shallowReactive } from 'vue'
import type { RouterHistory } from 'vue-router'

// The app works with company IDs everywhere (route params, API calls, links).
// Only the address bar and link targets show the company's short name: this
// history translates between the two, so no page has to know about it.
//   app: /0a8b810e-…/dropship   <->   browser: /bbi/dropship

/** The company ID and the address segment the backend chose for it. */
export interface TenantAddress { id: string; path?: string }

const pathByID = shallowReactive(new Map<string, string>())
const idByPath = new Map<string, string>()

export function rememberTenantPaths(tenants: unknown) {
  if (!Array.isArray(tenants)) return
  for (const tenant of tenants as Partial<TenantAddress>[]) {
    if (!tenant?.id || !tenant.path) continue
    pathByID.set(tenant.id, tenant.path)
    idByPath.set(tenant.path, tenant.id)
  }
}

export function tenantIDForPath(path: string): string | undefined {
  return idByPath.get(path)
}

export function forgetTenantPaths() {
  pathByID.clear()
  idByPath.clear()
}

function replaceFirstSegment(location: string, names: Map<string, string>): string {
  return location.replace(/^\/([^/?#]+)/, (whole, segment) => {
    const name = names.get(segment)
    return name ? `/${name}` : whole
  })
}

const toBrowser = (location: string) => replaceFirstSegment(location, pathByID)
const toApp = (location: string) => replaceFirstSegment(location, idByPath)

/** A history whose addresses differ between the browser and the app. */
export function translateHistory(
  history: RouterHistory, toBrowser: (location: string) => string, toApp: (location: string) => string,
): RouterHistory {
  return {
    base: history.base,
    get location() { return toApp(history.location) },
    get state() { return history.state },
    push: (to, data) => history.push(toBrowser(to), data),
    replace: (to, data) => history.replace(toBrowser(to), data),
    go: (delta, triggerListeners) => history.go(delta, triggerListeners),
    listen: callback => history.listen((to, from, info) => callback(toApp(to), toApp(from), info)),
    createHref: location => history.createHref(toBrowser(location)),
    destroy: () => history.destroy(),
  }
}

export function withTenantPaths(history: RouterHistory): RouterHistory {
  return translateHistory(history, toBrowser, toApp)
}
