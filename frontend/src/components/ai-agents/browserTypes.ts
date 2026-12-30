// What an agent may do on a page besides reading it. Names: bw_act_<value>.
export const BROWSER_ACTIONS = ['browser_click', 'browser_type', 'browser_fill_form', 'browser_select_option', 'browser_press_key'] as const

/** The outside systems that rent out browsers. */
export type BrowserVendor = 'steel' | 'kitesurf'
export const BROWSER_VENDORS: Record<BrowserVendor, { name: string; logo: string; keyURL: string }> = {
  steel: { name: 'Steel', logo: '/assets/brand/steel-logo.svg', keyURL: 'https://app.steel.dev' },
  kitesurf: { name: 'Kitesurf (Cloudflare)', logo: '/assets/brand/cloudflare-logo.svg', keyURL: 'https://dash.cloudflare.com/profile/api-tokens' },
}

export interface BrowserHealth {
  active: number
  parked: number
  capacity: number
  parked_capacity: number
  task_origins?: boolean
}

export interface BrowserSite {
  entry_url: string
  actions: Record<string, string[]>
}

export interface BrowserTenantSettings {
  version: string
  enabled: boolean
  max_tokens: number
  max_seconds: number
  open_sites?: boolean
  sites: BrowserSite[]
  health?: BrowserHealth | null
  // Absent when the server can't use rented browsers. `required` means it has
  // no browser of its own, so one of the vendors needs a key.
  steel?: { has_key: boolean; required: boolean } | null
  kitesurf?: { has_key: boolean } | null
  // Where a website without a saved sign-in opens. Empty without any key.
  vendor?: BrowserVendor | ''
}

/** A website sign-in kept at Steel. Agents reuse it without seeing a password. */
export interface BrowserLogin {
  id: string
  name: string
  site: string
  state: 'needed' | 'signing_in' | 'saving' | 'ready'
  // This person opened the last sign-in window. Nobody else can use it.
  mine?: boolean
  signed_in_at?: string | null
}

export interface BrowserAgentGrant {
  version: string
  enabled: boolean
  runtime: string
  entries: string[]
  tools: string[]
  flow_id: string
  logins?: string[]
  login_options?: BrowserLogin[]
  sites?: BrowserSite[]
  tenant_enabled?: boolean
  open_sites?: boolean
}

// The server explains what a person can fix in `message`; its codes are not for them.
export function browserError(error: any, fallback: string): string {
  return error?.response?.data?.message || fallback
}

// Without a browser service on the server these routes do not exist.
export function browserMissing(error: any): boolean {
  return error?.response?.status === 404 && !error.response.data?.message
}

export function siteHost(site: string): string {
  return site.replace(/^https:\/\//, '')
}

export function isExactHTTPSURL(value: string): boolean {
  try {
    const url = new URL(value.trim())
    return url.protocol === 'https:' && !!url.hostname && !url.username && !url.password
  } catch {
    return false
  }
}
