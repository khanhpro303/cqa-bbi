import { computed, onBeforeUnmount, ref, watch } from 'vue'
import api from '../../api'
import type { LotCheck, LotItem } from '../ai-agents/SalesLotCard.vue'
import type { SalesMission } from '../ai-agents/SalesMissionsPanel.vue'
import { pause, testLine, type TestLine } from './types'

export interface MissionEvent { id: string, kind: string, price: number, quantity: number, text: string, created_at: string }
interface Question { id: string, code: string, status: string, question: string, price: number, expires_at: string }
export interface ConsoleState {
  mission: SalesMission & { customer_bid: number, manager_price: number, bot_brief: string }
  events: MissionEvent[]
  questions: Question[]
}
/** A message in the Zalo of the person in charge. */
export interface ManagerLine extends TestLine { kind: 'question' | 'report' | 'mine' | 'ack' }
/** Whose ERP permissions the bot reads with: the customer's own chat, or a CRM group holding the code. */
export interface Grant { source: 'customer' | 'group' | 'none', group_id?: string, name?: string, codes?: string[], groups?: string[], resources?: string[], erp_token: boolean }

type Translate = (key: string, params?: Record<string, unknown>) => string

/**
 * A test of a Sales agent (/sales-console): the tester plays the customer with a
 * sandbox mission, and the person in charge when the bot asks. Nothing is sent.
 *
 * What the server answers at once is shown in the order it would really happen: the
 * bot tells the customer to wait, its question travels to the person in charge, and
 * their answer comes back to the customer.
 */
export function useSalesConsole(tenantId: string, t: Translate) {
  const base = `/tenants/${tenantId}`

  const agents = ref<{ key: string, name: string, is_active: boolean }[] | null>(null)
  const state = ref<ConsoleState | null>(null)
  const messages = ref<TestLine[]>([])
  const managerLog = ref<ManagerLine[]>([])
  const input = ref('')
  const answerText = ref('')
  const sending = ref(false)
  const opening = ref(false)
  const answering = ref(false)
  const chatError = ref('')
  const answerError = ref('')
  const usage = ref<{ cost_usd: number, model: string } | null>(null)
  const sessionId = ref('')
  const seen = new Set<string>()

  /** The bot is writing, to one or the other. */
  const typing = ref<'' | 'customer' | 'manager'>('')
  /** A message on its way between the two chats. */
  const flight = ref<'' | 'out' | 'back'>('')
  /** One test chat; its late answers do not reach the next one. */
  let run = 0

  const agentName = computed(() => agents.value?.find(a => a.key === state.value?.mission.agent_key)?.name || state.value?.mission.agent_key || '')
  const waitingQuestion = computed(() => state.value?.questions.find(q => q.status === 'pending' && new Date(q.expires_at) > new Date()) || null)
  /** The question can be answered once it has arrived. */
  const pendingQuestion = computed(() => (answering.value || flight.value === 'out' || typing.value === 'manager' ? null : waitingQuestion.value))

  // ---- setup ----
  const draft = ref({
    agent_key: '', customer_code: '', sku: '', quantity: 100, whole_lot: true, opening_price: 0, floor_price: 0, max_step: 0, brief: '',
    close_mode: 'customer_confirm' as 'customer_confirm' | 'manager',
    // As on a real mission, the bot greets the customer first.
    open_first: true,
    // The lot as on the missions page: one SKU, or a whole product line
    // narrowed by colour and size, from the warehouses the tester allows.
    lot_mode: 'sku' as 'sku' | 'line', line_code: '', lot_colors: [] as string[], lot_sizes: [] as string[], lot_warehouses: [] as string[],
    lot_items: null as LotItem[] | null,
  })
  const lotCheck = ref<LotCheck | null>(null)
  const errors = ref<Record<string, string>>({})
  const setupError = ref('')
  const starting = ref(false)
  watch(() => draft.value.lot_mode, () => {
    lotCheck.value = null
    errors.value = {}
  })

  // ---- who the tester plays: 1:1 or inside a CRM group holding the mã KH ----
  const roles = ref<{ direct: Grant, groups: Grant[] } | null>(null)
  const rolesLoading = ref(false)
  const playGroupId = ref('')
  const liveGrant = ref<Grant | null>(null)
  const preloaded = ref<string[]>([])
  const selectedGrant = computed<Grant | null>(() => {
    if (!roles.value) return null
    return playGroupId.value ? roles.value.groups.find(g => g.group_id === playGroupId.value) || null : roles.value.direct
  })
  let rolesSeq = 0
  watch(() => draft.value.customer_code, async code => {
    const seq = ++rolesSeq
    roles.value = null
    playGroupId.value = ''
    rolesLoading.value = !!code
    if (!code) return
    try {
      const { data } = await api.get(`${base}/sales-console/roles`, { params: { customer_code: code } })
      if (seq !== rolesSeq) return
      roles.value = { direct: data.direct, groups: data.groups || [] }
      // No verified 1:1 customer but a group holds the code: play in the group.
      if (data.direct?.source === 'none' && roles.value.groups.length) playGroupId.value = roles.value.groups[0]!.group_id || ''
    } catch {
      if (seq === rolesSeq) roles.value = null
    } finally {
      if (seq === rolesSeq) rolesLoading.value = false
    }
  })

  async function loadOptions() {
    try {
      const { data } = await api.get(`${base}/sales-missions/options`)
      agents.value = data.agents || []
    } catch {
      agents.value ??= []
    }
    if (!agents.value!.some(a => a.key === draft.value.agent_key)) draft.value.agent_key = agents.value![0]?.key || ''
  }

  function clear() {
    run++
    state.value = null
    messages.value = []
    managerLog.value = []
    seen.clear()
    usage.value = null
    input.value = answerText.value = chatError.value = answerError.value = ''
    sending.value = opening.value = answering.value = false
    typing.value = flight.value = ''
  }

  async function start() {
    if (starting.value) return
    starting.value = true
    errors.value = {}
    setupError.value = ''
    const d = draft.value
    try {
      const { data } = await api.post(`${base}/sales-console/sessions`, {
        ...d, opening_price: Number(d.opening_price) || 0, floor_price: Number(d.floor_price) || 0, max_step: Number(d.max_step) || 0,
        ...(d.lot_mode === 'line'
          ? {
              sku: '',
              // Start with exactly what the check showed; the server checks it again.
              lot_items: d.lot_items ?? (lotCheck.value ? lotCheck.value.variants.map(v => ({ sku: v.sku, quantity: v.quantity })) : null),
              quantity: lotCheck.value?.quantity || 0,
            }
          : { quantity: Number(d.quantity) || 0, line_code: '', lot_colors: [], lot_sizes: [], lot_items: null }),
      })
      clear()
      sessionId.value = data.session_id || ''
      liveGrant.value = selectedGrant.value
      preloaded.value = []
      take(data.state)
      if (d.open_first) void openFirst()
    } catch (e: any) {
      const data = e?.response?.data
      if (data?.field) errors.value = { [data.field]: data.message }
      else setupError.value = data?.message || t('sc_err_generic')
    } finally {
      starting.value = false
    }
  }

  async function end() {
    const id = state.value?.mission.id
    clear()
    if (!id) return
    try {
      await api.delete(`${base}/sales-console/sessions/${id}`)
    } catch {
      // Left-over sandboxes are removed after a day.
    }
  }

  // ---- running ----
  /** The mission as it is now, and what its new events would have sent to whom. */
  function take(next: ConsoleState): ManagerLine[] {
    const manager: ManagerLine[] = []
    for (const e of next.events || []) {
      if (seen.has(e.id)) continue
      seen.add(e.id)
      if (e.kind === 'confirm_preview') {
        messages.value.push(testLine('bot', e.text, { label: t('sc_confirm_label') }))
      } else if (e.kind === 'asked_manager') {
        const q = (next.questions || []).find(x => x.question === e.text)
        manager.push({ ...testLine('bot', e.text, { label: q ? t('sc_question_label', { code: q.code }) : t('sm_event_asked_manager') }), kind: 'question' })
      } else if (e.kind === 'report_preview') {
        manager.push({ ...testLine('bot', e.text, { label: t('sc_report_label') }), kind: 'report' })
      }
    }
    state.value = { ...next, events: next.events || [], questions: next.questions || [] }
    return manager
  }

  /** The bot turns to the person in charge. */
  async function tellManager(lines: ManagerLine[], mine: number) {
    if (!lines.length) return
    if (lines.some(line => line.kind === 'question')) {
      flight.value = 'out'
      await pause(650)
      if (mine !== run) return
      flight.value = ''
      typing.value = 'manager'
      await pause(800)
      if (mine !== run) return
      typing.value = ''
    }
    const at = new Date().toISOString()
    managerLog.value.push(...lines.map(line => ({ ...line, at })))
  }

  function history() {
    return messages.value.filter(m => m.from !== 'system').map(m => ({ role: m.from === 'me' ? 'customer' : 'bot', text: m.text })).slice(-30)
  }

  async function send() {
    const text = input.value.trim()
    if (!text || busy.value || !state.value) return
    const mine = run
    const past = history()
    messages.value.push(testLine('me', text))
    input.value = ''
    chatError.value = ''
    sending.value = true
    typing.value = 'customer'
    try {
      const { data } = await api.post(`${base}/sales-console/sessions/${state.value.mission.id}/message`, {
        message: text, session_id: sessionId.value || undefined, history: past, group_id: playGroupId.value || undefined,
      })
      if (mine !== run) return
      typing.value = ''
      if (data.session_id) sessionId.value = data.session_id
      if (data.grant) liveGrant.value = data.grant
      preloaded.value = data.preloaded || []
      for (const m of data.tool_messages || []) messages.value.push(testLine('bot', m, { label: t('sc_tool_message') }))
      if (data.confirmed) messages.value.push(testLine('system', t('sc_confirmed')))
      else if (data.reply) messages.value.push(testLine('bot', data.reply))
      if (data.usage) usage.value = data.usage
      await tellManager(take(data.state), mine)
    } catch (e: any) {
      if (mine !== run) return
      const code = e?.response?.data?.error
      chatError.value = code === 'console_flow_not_configured' ? t('sc_err_flow') : code === 'console_reply_failed' ? t('sc_err_reply')
        : code === 'invalid_console_group' ? t('sc_err_group') : t('sc_err_generic')
      // Unanswered: it goes back to the box, before anything written since.
      if (messages.value.at(-1)?.from === 'me') {
        messages.value.pop()
        input.value = [text, input.value].filter(Boolean).join('\n')
      }
    } finally {
      if (mine === run) {
        sending.value = false
        typing.value = flight.value = ''
      }
    }
  }

  // The bot's opening, written as on a real mission and sent nowhere.
  async function openFirst() {
    if (!state.value || busy.value) return
    const mine = run
    opening.value = true
    typing.value = 'customer'
    chatError.value = ''
    try {
      const { data } = await api.post(`${base}/sales-console/sessions/${state.value.mission.id}/opening`, { group_id: playGroupId.value || undefined })
      if (mine !== run) return
      typing.value = ''
      if (data.reply) messages.value.push(testLine('bot', data.reply, { label: t('sc_open_label') }))
      if (data.preloaded) preloaded.value = data.preloaded
      if (data.state) await tellManager(take(data.state), mine)
    } catch (e: any) {
      if (mine === run) chatError.value = e?.response?.data?.message || t('sc_open_failed')
    } finally {
      if (mine === run) {
        opening.value = false
        typing.value = flight.value = ''
      }
    }
  }

  async function answer() {
    const text = answerText.value.trim()
    if (!text || busy.value || !state.value) return
    const mine = run
    answering.value = true
    answerError.value = ''
    managerLog.value.push({ ...testLine('me', text), kind: 'mine' })
    answerText.value = ''
    typing.value = 'manager'
    try {
      const { data } = await api.post(`${base}/sales-console/sessions/${state.value.mission.id}/answer`, { text })
      if (mine !== run) return
      const out = data.answer || {}
      if (out.ack) managerLog.value.push({ ...testLine('bot', out.ack, { label: t('sc_ack_label') }), kind: 'ack' })
      // The bot's message to the customer after the instruction.
      const followUps: string[] = []
      for (const e of (data.state?.events || []) as MissionEvent[]) {
        if (e.kind === 'follow_up' && !seen.has(e.id)) {
          seen.add(e.id)
          followUps.push(e.text)
        }
      }
      typing.value = ''
      if (followUps.length) {
        await pause(700)
        if (mine !== run) return
        flight.value = 'back'
        await pause(650)
        if (mine !== run) return
        flight.value = ''
        typing.value = 'customer'
        await pause(800)
        if (mine !== run) return
        typing.value = ''
      }
      for (const followUp of followUps) messages.value.push(testLine('bot', followUp, { label: t('sc_followup_label') }))
      if (out.follow_up_error) messages.value.push(testLine('system', out.follow_up_error))
      await tellManager(take(data.state), mine)
    } catch {
      if (mine === run) answerError.value = t('sc_err_generic')
    } finally {
      if (mine === run) {
        answering.value = false
        typing.value = flight.value = ''
      }
    }
  }

  /** One thing at a time: each turn reads the mission the one before left. */
  const busy = computed(() => sending.value || opening.value || answering.value)

  onBeforeUnmount(() => { run++ })

  return {
    agents, state, messages, managerLog, input, answerText, sending, opening, answering, busy, chatError, answerError, usage, typing, flight,
    agentName, pendingQuestion, draft, lotCheck, errors, setupError, starting, roles, rolesLoading, playGroupId, liveGrant, preloaded, selectedGrant,
    loadOptions, start, end, send, openFirst, answer,
  }
}
