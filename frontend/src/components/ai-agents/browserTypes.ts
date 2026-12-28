export const BROWSER_ACTIONS = [
  { value: 'browser_click', title: 'Nhấn nút hoặc liên kết' },
  { value: 'browser_type', title: 'Nhập văn bản' },
  { value: 'browser_fill_form', title: 'Điền biểu mẫu' },
  { value: 'browser_select_option', title: 'Chọn tùy chọn' },
  { value: 'browser_press_key', title: 'Nhấn phím' },
] as const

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
  // Absent when the server can't use Steel browsers.
  steel?: { has_key: boolean; required: boolean } | null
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

export function browserError(error: any, fallback: string): string {
  if (error?.response?.status === 404) return 'Browser MCP chưa được bật trên máy chủ.'
  return error?.response?.data?.message || error?.response?.data?.error || fallback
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
