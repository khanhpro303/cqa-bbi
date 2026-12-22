export type MetaLabelCategory = 'qualified' | 'unqualified' | 'potential'
export type LabelSource = 'meta' | 'pancake'

export interface LabelPage {
  id: string
  name: string
  is_active: boolean
}

export interface MetaLabel {
  id: string
  page_label_name: string
}

export interface MetaLabelRule {
  label_id: string
  category: MetaLabelCategory
}

export type LabelClassification = 'unclassified' | MetaLabelCategory | 'conflict' | 'unknown'
export type LabelSyncStatus = 'never' | 'syncing' | 'success' | 'partial' | 'error'

export interface ClassificationRow {
  conversation_id: string
  customer_name: string
  channel_id: string
  channel_name: string
  classification: LabelClassification
  labels: MetaLabel[]
  intake_labels: MetaLabel[]
  intake_captured: boolean
  intake_error: string
  tracking_labels: MetaLabel[]
  checked_at: string | null
  error: string
}

export interface LabelsReport {
  generated_at: string
  channel_id: string
  pages: LabelPage[]
  enabled: boolean
  rules: MetaLabelRule[]
  catalog: MetaLabel[]
  intake_label_ids: string[]
  catalog_synced_at: string | null
  sync: {
    status: LabelSyncStatus
    started_at: string | null
    finished_at: string | null
    error: string
  }
  intake: {
    total: number
    captured: number
    with_labels: number
    failed: number
    error: string
  }
  freshness_minutes: number
  counts: MetaLabelCounts | null
  rows: ClassificationRow[]
  source?: LabelSource
  meta_enabled?: boolean
  has_page_token?: boolean
  reconciled_at?: string | null
  unmatched?: number
  connection?: {
    has_user_token: boolean
    socket_enabled: boolean
    socket_status: 'never' | 'connected' | 'disconnected' | 'error'
    socket_error: string
    socket_connected_at: string | null
    socket_event_at: string | null
  }
}

const labelSourcePrefix = 'cqa.labelSource.'
const labelSourceKey = (tenantId: string) => `${labelSourcePrefix}${tenantId}`

// A member's own choice lasts for the browser tab only. A new visit opens the
// company's source again, so everyone starts from the same view.
export function readChosenLabelSource(tenantId: string): LabelSource | null {
  try {
    const value = sessionStorage.getItem(labelSourceKey(tenantId))
    return value === 'meta' || value === 'pancake' ? value : null
  } catch {
    return null
  }
}

export function rememberChosenLabelSource(tenantId: string, value: LabelSource): void {
  try {
    sessionStorage.setItem(labelSourceKey(tenantId), value)
  } catch {
    // Ignore storage unavailability
  }
}

/** The next person to sign in on this tab must not inherit the choice. */
export function forgetChosenLabelSources(): void {
  try {
    for (const key of Object.keys(sessionStorage)) {
      if (key.startsWith(labelSourcePrefix)) sessionStorage.removeItem(key)
    }
  } catch {
    // Ignore storage unavailability
  }
}

export interface MetaLabelCounts {
  total: number
  unclassified: number
  qualified: number
  unqualified: number
  potential: number
  conflict: number
  unknown: number
}

export function buildMetaLabelRules(selections: Record<MetaLabelCategory, string[]>): MetaLabelRule[] {
  return (Object.entries(selections) as [MetaLabelCategory, string[]][]).flatMap(([category, ids]) =>
    ids.map(labelId => ({ label_id: labelId, category })),
  )
}

export function validateMetaLabelRules(enabled: boolean, rules: MetaLabelRule[], catalogIds: Set<string>, intakeLabelIds: Set<string> = new Set()): string {
  if (!enabled) return ''
  if (rules.length === 0) return 'Chọn ít nhất một nhãn để bật theo dõi.'

  const assigned = new Map<string, MetaLabelCategory>()
  for (const rule of rules) {
    if (!rule.label_id || !catalogIds.has(rule.label_id)) return 'Có nhãn không còn tồn tại trong danh mục Meta.'
    if (intakeLabelIds.has(rule.label_id)) return 'Nhãn mặc định đã có lúc tiếp nhận hội thoại không được dùng làm nhãn theo dõi.'
    const previous = assigned.get(rule.label_id)
    if (previous && previous !== rule.category) return 'Một nhãn chỉ được gán cho một nhóm trạng thái.'
    assigned.set(rule.label_id, rule.category)
  }
  return ''
}

export function classifiedCount(counts: MetaLabelCounts | null): number {
  if (!counts) return 0
  return counts.qualified + counts.unqualified + counts.potential
}
