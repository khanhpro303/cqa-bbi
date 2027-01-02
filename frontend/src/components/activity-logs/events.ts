// The events of the system log: which area of the app each belongs to, its
// name, and its color. Names live in i18n/activity-logs-*.ts under `al_ev_`.

export interface ActivityLog {
  id: string
  created_at: string
  action: string
  user_id?: string
  user_email?: string
  resource_id?: string
  detail?: string
  error_message?: string
}

export type Tone = 'success' | 'info' | 'warning' | 'error' | 'quiet'
export type Translate = (key: string, params?: Record<string, unknown>) => string
export interface Speech { t: Translate; te: (key: string) => boolean }

interface Area {
  /** Start of the event codes. The API filters with it. */
  value: string
  label: string
  icon: string
}

/** The filter, from top to bottom. The part after `job` narrows the jobs down. */
export const AREA_GROUPS: { label: string; areas: Area[] }[] = [
  {
    label: 'al_group_work',
    areas: [
      { value: 'job', label: 'nav_jobs', icon: 'mdi-robot-outline' },
      { value: 'job.run', label: 'log_job_run', icon: 'mdi-play-circle-outline' },
      { value: 'job.create', label: 'log_job_create', icon: 'mdi-plus-circle-outline' },
      { value: 'job.delete', label: 'log_job_delete', icon: 'mdi-delete-outline' },
      { value: 'sync', label: 'al_area_sync', icon: 'mdi-sync' },
      { value: 'channel', label: 'log_channel', icon: 'mdi-forum-outline' },
      { value: 'conversation', label: 'nav_messages', icon: 'mdi-message-text-outline' },
      { value: 'import', label: 'al_area_import', icon: 'mdi-message-arrow-left-outline' },
      { value: 'personal_zalo', label: 'al_area_personal_zalo', icon: 'mdi-account-check-outline' },
      { value: 'zalo_whitelist', label: 'al_area_whitelist', icon: 'mdi-card-account-phone-outline' },
      { value: 'messenger_labels', label: 'al_area_labels_meta', icon: 'mdi-tag-outline' },
      { value: 'pancake_labels', label: 'al_area_labels_pancake', icon: 'mdi-tag-multiple-outline' },
      { value: 'service_quality', label: 'nav_service_quality', icon: 'mdi-star-check-outline' },
      { value: 'customer_case', label: 'al_area_cases', icon: 'mdi-clipboard-text-outline' },
      { value: 'internal_work', label: 'al_area_staff_work', icon: 'mdi-account-arrow-right-outline' },
      { value: 'work_suggestion', label: 'wsug_name', icon: 'mdi-calendar-star' },
      { value: 'notification', label: 'nav_notification_logs', icon: 'mdi-bell-outline' },
    ],
  },
  {
    label: 'al_group_sales',
    areas: [
      { value: 'campaign', label: 'log_campaign', icon: 'mdi-bullhorn-outline' },
      { value: 'crm_group', label: 'log_gmf', icon: 'mdi-account-group-outline' },
      { value: 'customer_email', label: 'al_area_customer_email', icon: 'mdi-email-outline' },
      { value: 'crm.promotions', label: 'al_area_promotions', icon: 'mdi-sale-outline' },
      { value: 'sales_mission', label: 'al_area_missions', icon: 'mdi-handshake-outline' },
      { value: 'cloudify_orders', label: 'al_area_orders', icon: 'mdi-package-variant' },
      { value: 'sepay', label: 'al_area_sepay', icon: 'mdi-bank-transfer' },
      { value: 'recommend', label: 'nav_recommendations', icon: 'mdi-lightbulb-on-outline' },
      { value: 'product_advisory', label: 'al_area_advisory', icon: 'mdi-tshirt-crew-outline' },
    ],
  },
  {
    label: 'al_group_ai',
    areas: [
      { value: 'knowledge.', label: 'nav_knowledge', icon: 'mdi-book-open-variant' },
      { value: 'ai', label: 'log_ai_config', icon: 'mdi-creation-outline' },
      { value: 'agent_tasks', label: 'al_area_agent_tasks', icon: 'mdi-clipboard-play-outline' },
      { value: 'agent_sessions', label: 'al_area_agent_sessions', icon: 'mdi-history' },
      { value: 'browser.', label: 'ag_browser_title', icon: 'mdi-web' },
      { value: 'personal_assistant', label: 'al_area_assistant', icon: 'mdi-account-star-outline' },
      { value: 'my_assistants', label: 'al_area_assistant_chat', icon: 'mdi-message-star-outline' },
      { value: 'app_chat', label: 'al_area_app_chat', icon: 'mdi-message-badge-outline' },
      { value: 'chat_memory', label: 'al_area_memory', icon: 'mdi-head-heart-outline' },
    ],
  },
  {
    label: 'al_group_admin',
    areas: [
      { value: 'user', label: 'log_users', icon: 'mdi-shield-account-outline' },
      { value: 'erp', label: 'log_erp_config', icon: 'mdi-database-outline' },
      { value: 'mcp.', label: 'nav_mcp', icon: 'mdi-api' },
      { value: 'settings', label: 'nav_settings', icon: 'mdi-cog-outline' },
      { value: 'banner', label: 'al_area_banner', icon: 'mdi-image-outline' },
      { value: 'activity_logs', label: 'al_area_log', icon: 'mdi-text-box-outline' },
    ],
  },
]

const areas = AREA_GROUPS.flatMap(group => group.areas)
const OTHER: Area = { value: '', label: 'al_area_other', icon: 'mdi-information-outline' }

/** The area an event is in: the first part of its code, never a sub-area such as `job.run`. */
export function areaOf(action: string): Area {
  const [head] = action.split('.')
  return areas.find(area => area.value.replace(/\.$/, '') === head)
    ?? areas.find(area => area.value.includes('.') && action.startsWith(area.value))
    // `notification_logs` is the history that `notification` fills.
    ?? areas.find(area => head.startsWith(`${area.value}_`))
    ?? OTHER
}

// Read from the end of the code, for events added after this page was written.
const verbs: [RegExp, string][] = [
  [/error|fail|locked/, 'al_verb_error'],
  [/disconnect|unlink|revoke/, 'al_verb_disconnect'],
  [/delete|remove|purge|clear/, 'al_verb_delete'],
  [/create|import|upload|invite/, 'al_verb_create'],
  [/connect|link/, 'al_verb_connect'],
  [/start|request|trigger/, 'al_verb_start'],
  [/complete|finish|recover/, 'al_verb_done'],
  [/update|change|save|set/, 'al_verb_update'],
]

export function eventTitle(action: string, { t, te }: Speech): string {
  const key = `al_ev_${action.replaceAll('.', '_')}`
  if (te(key)) return t(key)
  const last = action.slice(action.lastIndexOf('.') + 1)
  return t(verbs.find(([word]) => word.test(last))?.[1] ?? 'al_verb_other')
}

export function eventTone(log: ActivityLog): Tone {
  const { action } = log
  if (log.error_message || /error|failed|locked/.test(action)) return 'error'
  if (/delete|removed|purge|clear|archive|disconnected|unlinked|revoked|paused/.test(action)) return 'warning'
  if (/create|invited|recovered|completed|connect|restore|upload|import/.test(action)) return 'success'
  return 'info'
}
