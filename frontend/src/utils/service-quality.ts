export type ServiceQualityStatus = 'answered' | 'waiting' | 'overdue' | 'resolved' | 'no_request'

export interface ProductInsight {
  name: string
  sku?: string
  evidence?: string
}

export interface FeedbackInsight {
  category: string
  sentiment: string
  evidence?: string
}

export interface LeadQualityInsight {
  level: 'converted' | 'high' | 'medium' | 'low' | 'spam' | 'unknown'
  evidence?: string
  reason?: string
}

export interface OrderOutcome {
  order_id?: string
  status: 'confirmed' | 'cancelled' | 'refunded' | 'review'
  order_ref?: string
  value_vnd?: number | null
  confirmation_message_id?: string
  confirmation_evidence?: string
  amount_message_id?: string
  amount_evidence?: string
  evidence_message_ids?: string[]
  confidence?: number
}

export interface ConversationInsight {
  summary?: string
  intents?: string[]
  products?: ProductInsight[]
  feedback?: FeedbackInsight[]
  lead_quality?: LeadQualityInsight
  order_outcomes?: OrderOutcome[]
}

export interface InsightRow {
  conversation_id: string
  insight?: ConversationInsight | null
  insight_at?: string | null
  insight_stale?: boolean
}

export interface AggregateItem {
  key: string
  label: string
  count: number
  conversationIds: string[]
}

export interface InsightAggregates {
  eligibleConversations: number
  excludedStale: number
  excludedOutsideWindow: number
  intents: AggregateItem[]
  products: AggregateItem[]
  feedback: AggregateItem[]
  leadQuality: AggregateItem[]
}

export function formatDuration(seconds: number | null | undefined): string {
  if (seconds == null || !Number.isFinite(seconds)) return '—'
  const total = Math.max(0, Math.round(seconds))
  if (total < 60) return `${total} giây`
  const minutes = Math.floor(total / 60)
  const remainingSeconds = total % 60
  if (minutes < 60) return remainingSeconds ? `${minutes} phút ${remainingSeconds} giây` : `${minutes} phút`
  const hours = Math.floor(minutes / 60)
  const remainingMinutes = minutes % 60
  return remainingMinutes ? `${hours} giờ ${remainingMinutes} phút` : `${hours} giờ`
}

export function normalizeInsightLabel(value: string): string {
  return value.trim().replace(/\s+/g, ' ').toLocaleLowerCase('vi')
}

const messengerIntentCodeLabels = new Map([
  ['ask_price', 'Hỏi giá'],
  ['price', 'Hỏi giá/khuyến mãi'],
  ['order', 'Đặt hàng/giao hàng'],
  ['advice', 'Tư vấn sản phẩm'],
  ['check_stock', 'Hỏi tồn kho'],
  ['stock', 'Hỏi tồn kho'],
  ['warranty', 'Bảo hành/đổi trả'],
  ['complaint', 'Khiếu nại'],
  ['other', 'Khác'],
  ['unknown', 'Chưa xác định'],
])

export function messengerIntentEntry(intent: string) {
  const label = messengerIntentCodeLabels.get(normalizeInsightLabel(intent)) ?? intent.trim()
  const key = normalizeInsightLabel(label).replace(/\s*\/\s*/g, '/')
  return { key, label }
}

export function messengerIntentEntries(intents?: readonly string[] | null) {
  const labels = new Map<string, string>()
  for (const intent of intents ?? []) {
    const { key, label } = messengerIntentEntry(intent)
    if (key && !labels.has(key)) labels.set(key, label)
  }
  return Array.from(labels, ([key, label]) => ({ key, label }))
}

function addUnique(target: Map<string, AggregateItem>, sourceIds: Map<string, Set<string>>, values: Array<{ key: string; label: string }>, conversationId: string) {
  const seen = new Set<string>()
  for (const value of values) {
    if (!value.key || seen.has(value.key)) continue
    seen.add(value.key)
    const ids = sourceIds.get(value.key) || new Set<string>()
    if (ids.has(conversationId)) continue
    ids.add(conversationId)
    sourceIds.set(value.key, ids)
    const current = target.get(value.key)
    if (current) {
      current.conversationIds.push(conversationId)
      current.count++
    } else target.set(value.key, { ...value, count: 1, conversationIds: [conversationId] })
  }
}

function sorted(items: Map<string, AggregateItem>): AggregateItem[] {
  return [...items.values()].sort((a, b) => b.count - a.count || a.label.localeCompare(b.label, 'vi'))
}

/**
 * Counts each conversation once per label. Only fresh analyses generated inside
 * the selected report window are included, so an old pending conversation can
 * appear in the live queue without distorting the windowed content report.
 */
export function aggregateInsights(rows: InsightRow[], from: string | Date, to: string | Date): InsightAggregates {
  const start = new Date(from).getTime()
  const end = new Date(to).getTime()
  const intents = new Map<string, AggregateItem>()
  const products = new Map<string, AggregateItem>()
  const feedback = new Map<string, AggregateItem>()
  const leadQuality = new Map<string, AggregateItem>()
  const intentIds = new Map<string, Set<string>>()
  const productIds = new Map<string, Set<string>>()
  const feedbackIds = new Map<string, Set<string>>()
  const leadQualityIds = new Map<string, Set<string>>()
  let eligibleConversations = 0
  let excludedStale = 0
  let excludedOutsideWindow = 0

  for (const row of rows) {
    if (!row.insight) continue
    if (row.insight_stale) {
      excludedStale += 1
      continue
    }
    const insightAt = row.insight_at ? new Date(row.insight_at).getTime() : Number.NaN
    if (!Number.isFinite(insightAt) || insightAt < start || insightAt >= end) {
      excludedOutsideWindow += 1
      continue
    }

    eligibleConversations += 1
    addUnique(intents, intentIds, messengerIntentEntries(row.insight.intents), row.conversation_id)
    addUnique(products, productIds, (row.insight.products || []).map(product => {
      const sku = product.sku?.trim()
      const name = product.name.trim()
      return sku
        ? { key: `sku:${normalizeInsightLabel(sku)}`, label: `${name} · ${sku}` }
        : { key: `name:${normalizeInsightLabel(name)}`, label: name }
    }), row.conversation_id)
    addUnique(feedback, feedbackIds, (row.insight.feedback || []).map(item => {
      const category = item.category.trim()
      const sentiment = item.sentiment.trim().toLowerCase()
      return { key: `${normalizeInsightLabel(category)}:${sentiment}`, label: `${category} · ${sentiment}` }
    }), row.conversation_id)
    const lead = row.insight.lead_quality?.level
    if (lead) addUnique(leadQuality, leadQualityIds, [{ key: lead, label: lead }], row.conversation_id)
  }

  return {
    eligibleConversations,
    excludedStale,
    excludedOutsideWindow,
    intents: sorted(intents),
    products: sorted(products),
    feedback: sorted(feedback),
    leadQuality: sorted(leadQuality),
  }
}
