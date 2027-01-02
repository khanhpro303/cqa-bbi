import type { TenantPermissions } from '../../stores/auth'
import { hasTenantPermission } from '../../stores/auth'
import type { ChatAbilities } from '../app-chat/types'

/*
 * What the guide for new users can show. One chapter per page of the side menu.
 *
 * A chapter never says who may open its page: the guide only offers pages that
 * are in the person's own menu. A new page of the menu needs a chapter here: add
 * it, its texts (guide_<step>_title / _text) in i18n/guide-*.ts, and
 * data-guide="<target>" on the element to light up. guide-chapters.spec.ts fails
 * when one of the three is missing.
 */

export interface GuideAccess {
  role: string
  /** Owner or admin. */
  manager: boolean
  view: (resource: string) => boolean
  edit: (resource: string) => boolean
}

export interface GuideStep {
  /** Prefix of the texts: guide_<key>_title and guide_<key>_text. */
  key: string
  /** A data-guide name on the page. The whole page lights up while it is missing. */
  target: string
  /** Lights up instead of the whole page, for a target not everyone has. */
  fallback?: string
  /** Show the real side panel without navigating away from the current page. */
  chatPanel?: 'chat' | 'abilities'
  /** Opens the right tab of the page. */
  query?: Record<string, string>
  when?: (access: GuideAccess) => boolean
  /** Only in the chat walkthrough: what the server says the assistant can do for this person. */
  whenChat?: (abilities: ChatAbilities, access: GuideAccess) => boolean
}

export type GuidePreviewKind = 'chat' | 'board' | 'list' | 'form' | 'chart'

export interface GuideChapter {
  /** First segment of the page address after the company. */
  page: string
  preview: GuidePreviewKind
  /** How much of this person's work happens here. The highest ones make up the tour. */
  weight: (access: GuideAccess) => number
  steps: GuideStep[]
}

/** The tour stays short enough to finish; other chapters wait under "more". */
export const MAIN_CHAPTERS = 5

const canSwitchAgents = (a: GuideAccess) => a.manager && a.edit('ai_agent_management') && a.view('ai_engines')
/** Writing "@" offers somebody to give work to: an assistant of their own, or an agent of the company. */
const canTagAgents = (a: GuideAccess) => a.edit('messages') && (a.edit('personal_assistants') || a.edit('ai_agent_management'))

export const GUIDE_CHAPTERS: GuideChapter[] = [
  {
    page: 'channels',
    preview: 'list',
    weight: a => a.edit('channels') ? 100 : 10,
    steps: [
      { key: 'channels_connect', target: 'channels-connect', when: a => a.edit('channels') },
      { key: 'channels_view', target: 'page', when: a => !a.edit('channels') },
    ],
  },
  {
    page: 'settings',
    preview: 'form',
    // Only an owner can save the AI keys the rest of the app runs on.
    weight: a => a.role === 'owner' ? 95 : 50,
    steps: [
      { key: 'settings_ai', target: 'settings-section', query: { tab: 'ai' }, when: a => a.role === 'owner' },
      { key: 'settings_sections', target: 'section-menu', when: a => a.role !== 'owner' },
    ],
  },
  {
    page: 'ai-agents',
    preview: 'board',
    weight: a => a.edit('ai_agent_management') ? 90 : 40,
    steps: [
      // The switch at the top of the page (canSwitch in AIAgents.vue) is not for everybody here.
      { key: 'agents_teams', target: 'agents-tabs', when: canSwitchAgents },
      { key: 'agents_view', target: 'agents-tabs', when: a => !canSwitchAgents(a) },
      {
        key: 'agents_create', target: 'agents-create', query: { tab: 'agents' },
        when: a => a.edit('ai_agent_management') || a.edit('sales_agent_management'),
      },
    ],
  },
  {
    page: 'knowledge',
    preview: 'chat',
    weight: a => a.manager ? 85 : a.edit('knowledge') ? 75 : 45,
    steps: [
      { key: 'knowledge_add', target: 'knowledge-add', fallback: 'knowledge-documents', when: a => a.edit('knowledge') },
      { key: 'knowledge_drive', target: 'knowledge-drive', when: a => a.manager },
      { key: 'knowledge_try', target: 'test-chat' },
    ],
  },
  {
    page: 'users',
    preview: 'list',
    weight: () => 80,
    steps: [
      { key: 'users_create', target: 'users-create', query: { tab: 'users' }, when: a => a.manager },
      { key: 'users_org', target: 'users-org', query: { tab: 'users' }, when: a => a.manager },
      { key: 'users_zalo', target: 'users-zalo', query: { tab: 'whitelist' }, when: a => a.manager },
    ],
  },
  {
    page: 'chat-memory',
    preview: 'board',
    // With no complaints and no messages, this page is only the work somebody gave them.
    weight: a => a.manager ? 70 : a.edit('cases') ? 95 : a.view('cases') || a.view('messages') ? 78 : 60,
    steps: [
      { key: 'cases', target: 'cases', query: { tab: 'cases' }, when: a => a.view('cases') },
      { key: 'work_assign', target: 'work-create', fallback: 'work', query: { tab: 'internal-work' }, when: a => a.manager },
      { key: 'work_mine', target: 'work', query: { tab: 'internal-work' }, when: a => !a.manager },
    ],
  },
  {
    page: 'service-quality',
    preview: 'chart',
    weight: a => a.manager ? 60 : a.edit('service_quality') ? 90 : 42,
    steps: [
      { key: 'quality_resolve', target: 'quality-queue', when: a => a.edit('service_quality') },
      { key: 'quality_view', target: 'quality-queue', when: a => !a.edit('service_quality') },
    ],
  },
  {
    page: 'messages',
    preview: 'chat',
    weight: a => a.manager ? 45 : 80,
    steps: [
      { key: 'messages', target: 'messages' },
      // These are there once a conversation is open.
      { key: 'messages_reply', target: 'messages-reply', fallback: 'messages', when: a => a.edit('messages') },
      { key: 'messages_work', target: 'messages-work', fallback: 'messages', when: canTagAgents },
      { key: 'messages_ask', target: 'messages-work', fallback: 'messages', when: a => !canTagAgents(a) },
    ],
  },
  {
    page: 'crm',
    preview: 'list',
    weight: a => a.manager ? 65 : a.edit('crm') ? 85 : 72,
    steps: [
      { key: 'crm_groups', target: 'crm-groups', query: { tab: 'groups' }, when: a => a.view('crm') },
      { key: 'crm_orders', target: 'crm-orders', query: { tab: 'order_tracking' }, when: a => a.view('orders') },
    ],
  },
  {
    page: 'dropship',
    preview: 'board',
    weight: a => a.manager ? 40 : a.edit('dropship') ? 65 : 55,
    steps: [
      { key: 'dropship_track', target: 'dropship-track', query: { tab: 'shipments' } },
      { key: 'dropship_create', target: 'dropship-create', when: a => a.edit('dropship') },
    ],
  },
  {
    page: 'my-assistants',
    preview: 'board',
    weight: () => 52,
    steps: [{ key: 'assistants', target: 'page', when: a => a.edit('personal_assistants') }],
  },
  {
    page: 'jobs',
    preview: 'chart',
    weight: a => a.edit('jobs') ? 48 : 30,
    steps: [
      { key: 'jobs_create', target: 'jobs-create', when: a => a.edit('jobs') },
      { key: 'jobs_view', target: 'page', when: a => !a.edit('jobs') },
    ],
  },
  {
    page: 'ops-reports',
    preview: 'chart',
    weight: () => 35,
    steps: [
      { key: 'reports', target: 'reports', fallback: 'reports-daily' },
      { key: 'reports_journal', target: 'reports-journal' },
    ],
  },
  {
    page: 'sales-missions',
    preview: 'chat',
    weight: a => a.edit('sales_missions') ? 34 : 15,
    steps: [{ key: 'missions', target: 'missions' }],
  },
  {
    page: 'agent-memory',
    preview: 'list',
    weight: () => 20,
    steps: [{ key: 'memory', target: 'memory-add', query: { tab: 'memories' } }],
  },
  {
    page: 'cost-logs',
    preview: 'chart',
    weight: a => a.manager ? 18 : 12,
    steps: [{ key: 'costs', target: 'costs' }],
  },
  {
    page: 'ai-engines',
    preview: 'form',
    weight: a => a.edit('ai_engines') ? 38 : 22,
    steps: [{ key: 'engines', target: 'section-menu' }],
  },
  {
    page: 'recommendations',
    preview: 'form',
    weight: a => a.edit('ai_agents') ? 25 : 14,
    steps: [
      { key: 'recommend_edit', target: 'page', when: a => a.edit('ai_agents') },
      { key: 'recommend_view', target: 'page', when: a => !a.edit('ai_agents') },
    ],
  },
  {
    page: 'activity-logs',
    preview: 'list',
    weight: () => 11,
    steps: [{ key: 'activity', target: 'log-filters' }],
  },
  {
    page: 'notifications',
    preview: 'list',
    weight: () => 9,
    steps: [{ key: 'notices', target: 'log-filters' }],
  },
  {
    page: 'mcp',
    preview: 'form',
    weight: () => 8,
    steps: [{ key: 'mcp', target: 'mcp-create' }],
  },
]

/** First and last stop of every tour: the menu, and where to replay the guide. */
export const GUIDE_START: GuideStep = { key: 'menu', target: 'menu' }
/** The in-app chat (components/app-chat). Every member of a company has it. */
export const GUIDE_ASSISTANT: GuideStep = { key: 'assistant', target: 'assistant' }
export const GUIDE_END: GuideStep = { key: 'replay', target: 'profile' }

/** A standalone walkthrough. The short introduction in the main tour stays one step. */
export const CHAT_STEPS: GuideStep[] = [
  { key: 'chat_open', target: 'assistant' },
  { key: 'chat_ask', target: 'chat-input', chatPanel: 'chat' },
  { key: 'chat_page', target: 'chat-page', fallback: 'chat-input', chatPanel: 'chat' },
  { key: 'chat_actions', target: 'chat-abilities', chatPanel: 'abilities' },
  { key: 'chat_history', target: 'chat-history', chatPanel: 'chat' },
  // Last, so that learning what the person may do moves no step before them.
  { key: 'chat_voice', target: 'chat-voice', fallback: 'chat-input', chatPanel: 'chat', whenChat: ({ voice }) => !!voice },
  { key: 'chat_telegram', target: 'chat-menu', chatPanel: 'chat', whenChat: ({ telegram }, access) => !!telegram && access.edit('app_chat_telegram') },
  { key: 'chat_suggestions', target: 'chat-suggestions', fallback: 'chat-menu', chatPanel: 'chat', whenChat: (_, access) => access.view('work_suggestions') && access.view('messages') },
  { key: 'chat_brain', target: 'chat-input', chatPanel: 'chat', whenChat: ({ tools }) => tools.some(({ name }) => name === 'second_brain_draft') },
]

export interface GuidePlan {
  main: GuideChapter[]
  more: GuideChapter[]
}

export function guideAccess(tenant: TenantPermissions): GuideAccess {
  return {
    role: tenant.role,
    manager: tenant.role === 'owner' || tenant.role === 'admin',
    view: resource => hasTenantPermission(tenant, resource, 'r'),
    edit: resource => hasTenantPermission(tenant, resource, 'w'),
  }
}

/** The chapters for one person: pages in their menu, the ones they work in most first. */
export function planGuide(menuPages: string[], access: GuideAccess): GuidePlan {
  const chapters = GUIDE_CHAPTERS
    .filter(chapter => menuPages.includes(chapter.page))
    .map(chapter => ({ ...chapter, steps: chapter.steps.filter(step => !step.when || step.when(access)) }))
    .filter(chapter => chapter.steps.length)
    .sort((a, b) => b.weight(access) - a.weight(access))
  return { main: chapters.slice(0, MAIN_CHAPTERS), more: chapters.slice(MAIN_CHAPTERS) }
}
