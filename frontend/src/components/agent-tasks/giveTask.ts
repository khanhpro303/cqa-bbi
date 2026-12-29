import api from '../../api'
import type { AgentTask } from './types'

// Files that go with a task for a personal assistant. The server checks the
// same limits (backend agenttask.CheckGivenFiles), and reads each file once.
export const ATTACH_EXTENSIONS = ['.pdf', '.docx', '.xlsx', '.csv', '.txt', '.md', '.jpg', '.jpeg', '.png', '.webp']
export const ATTACH_MAX_FILES = 5
export const ATTACH_MAX_BYTES = 5 * 1024 * 1024
export const ATTACH_MAX_TOTAL_BYTES = 11 * 1024 * 1024

export interface TaskPayload {
  agent_id: string
  title: string
  goal: string
  expected: string
  budget_usd: number
  again_of?: string
  conversation_id?: string
}

// UnreadableFile is a file the browser can no longer read: it was changed or
// moved after it was chosen.
export class UnreadableFile extends Error {
  file: string
  constructor(file: string) {
    super(`cannot read ${file}`)
    this.file = file
  }
}

// attachRefusal says why file cannot go along with others: the end of an
// at_file_err_* key, or '' when it can.
export function attachRefusal(file: File, others: Pick<File, 'size'>[]): string {
  const dot = file.name.lastIndexOf('.')
  if (dot < 0 || !ATTACH_EXTENSIONS.includes(file.name.slice(dot).toLowerCase())) return 'type'
  if (file.size > ATTACH_MAX_BYTES) return 'size'
  const total = others.reduce((sum, x) => sum + x.size, file.size)
  return others.length >= ATTACH_MAX_FILES || total > ATTACH_MAX_TOTAL_BYTES ? 'count' : ''
}

// sameFile: chosen twice.
export const sameFile = (a: File, b: File) => a.name === b.name && a.size === b.size && a.lastModified === b.lastModified

// formWithFiles is a form of payload, as JSON in field, and the files.
export async function formWithFiles(field: string, payload: unknown, files: File[]): Promise<FormData> {
  const form = new FormData()
  form.append(field, JSON.stringify(payload))
  for (const file of files) {
    // A request with such a file fails without saying why.
    await file.slice(0, 1).arrayBuffer().catch(() => { throw new UnreadableFile(file.name) })
    form.append('files', file)
  }
  return form
}

// giveTask gives a task: as JSON or, with files, as a form of the same JSON
// and the files.
export async function giveTask(tenantId: string, payload: TaskPayload, files: File[] = []): Promise<AgentTask> {
  const url = `/tenants/${tenantId}/agent-tasks`
  if (!files.length) return (await api.post<{ task: AgentTask }>(url, payload)).data.task
  const form = await formWithFiles('task', payload, files)
  return (await api.post<{ task: AgentTask }>(url, form, { headers: { 'Content-Type': 'multipart/form-data' } })).data.task
}

const ERRORS: Record<string, string> = {
  agent_task_conversation_refused: 'at_err_conversation',
  ai_agents_off: 'ag_off_error',
  agent_cannot_run_tasks: 'at_err_agent',
  agent_task_too_many_open: 'at_err_too_many_open',
  agent_task_files_refused: 'at_err_files_agent',
  agent_task_files_too_large: 'at_file_err_count',
}
const FILE_REASONS = ['type', 'size', 'count', 'no_text', 'encoding', 'locked', 'broken', 'heavy', 'picture_heavy', 'page_long']

// giveTaskError says why a task was not given, as an i18n key and its values.
export function giveTaskError(err: unknown): [key: string, values: Record<string, string>] {
  if (err instanceof UnreadableFile) return ['at_file_err_changed', { name: err.file }]
  const response = (err as { response?: { status?: number, data?: { error?: string, reason?: string, file?: string } } })?.response
  const { error = '', reason = '', file = '' } = response?.data || {}
  if (error === 'agent_task_file_refused') return [FILE_REASONS.includes(reason) ? `at_file_err_${reason}` : 'at_file_err_other', { name: file }]
  // The proxy in front of the app refuses a large request in its own words.
  if (response?.status === 413) return ['at_file_err_count', {}]
  return [ERRORS[error] || 'at_err_create', {}]
}
