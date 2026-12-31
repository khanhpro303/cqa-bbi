// Real API layer for the CRM Campaign feature (Chiến dịch CRM).
// Replaces the former in-memory mock — function signatures are unchanged so the
// components keep working. Backend: /tenants/:tenantId/crm/campaigns…
import api from '../../api'
import router from '../../router'
import type {
  Campaign,
  CampaignDebtDefaults,
  CampaignInternalDeliveryOptions,
  CampaignFormState,
  CampaignOffer,
  CampaignOfferPreview,
  CampaignStats,
  GroupMember,
  GroupMembersResponse,
} from './types'

function tenantId(): string {
  return router.currentRoute.value.params.tenantId as string
}

function base(): string {
  return `/tenants/${tenantId()}/crm/campaigns`
}

// Shape returned by the backend (snake_case) before we normalise it.
interface RawGroupMember {
  zalo_user_id?: string
  name?: string
  avatar?: string
  is_employee?: boolean
  customer_code?: string
}

function toGroupMember(m: RawGroupMember): GroupMember {
  return {
    zaloUserId: m.zalo_user_id ?? '',
    name: m.name ?? '',
    avatar: m.avatar,
    isEmployee: m.is_employee,
    customerCode: m.customer_code,
  }
}

// listGroupMembers fetches the live GMF group members (employees + customers),
// resolved against CRM names, for the mention picker. Reuses the existing
// CRM groups members endpoint. Members without a Zalo user ID can't be tagged
// and are dropped.
export async function listGroupMembers(groupId: string): Promise<GroupMembersResponse> {
  const { data } = await api.get<{ employees?: RawGroupMember[]; customers?: RawGroupMember[] }>(
    `/tenants/${tenantId()}/crm/groups/${groupId}/members`,
  )
  const keep = (m: GroupMember) => !!m.zaloUserId
  return {
    employees: (data.employees ?? []).map(toGroupMember).filter(keep),
    customers: (data.customers ?? []).map(toGroupMember).filter(keep),
  }
}

export async function listCampaigns(): Promise<Campaign[]> {
  const { data } = await api.get<Campaign[]>(base())
  return data ?? []
}

export async function getCampaignInternalDeliveryOptions(signal: AbortSignal): Promise<CampaignInternalDeliveryOptions> {
  const { data } = await api.get<CampaignInternalDeliveryOptions>(`${base()}/internal-delivery-options`, { signal })
  return { channels: data.channels ?? [] }
}

export async function listCampaignOfferDocuments(query: string, signal: AbortSignal, id?: string) {
  const { data } = await api.get<{ documents: { id: string; title: string }[] }>(`${base()}/offer/documents`, {
    params: { q: query || undefined, id },
    signal,
  })
  return data.documents
}

export async function scrapeCampaignOfferSource(url: string, signal: AbortSignal) {
  const { data } = await api.post<{ markdown: string; title: string }>(`${base()}/offer/scrape`, { url }, { signal, timeout: 90_000 })
  return data
}

export async function extractCampaignOfferSource(file: File, signal: AbortSignal) {
  const formData = new FormData()
  formData.append('file', file)
  const { data } = await api.post<{ markdown: string }>(`${base()}/offer/extract`, formData, {
    headers: { 'Content-Type': 'multipart/form-data' },
    signal,
    timeout: 90_000,
  })
  return data.markdown
}

export async function getCampaignDebtDefaults(): Promise<CampaignDebtDefaults> {
  const { data } = await api.get<CampaignDebtDefaults>(`${base()}/debt/defaults`)
  return data
}

export async function previewCampaignOffer(offer: CampaignOffer, groupId: string, channelId: string, link: string | undefined, signal: AbortSignal) {
  const { data } = await api.post<CampaignOfferPreview>(`${base()}/offer/preview`, { offer, groupId, channelId, link }, { signal, timeout: 90_000 })
  return data
}

// uploadCampaignImages sends the picked image files (multipart field "images")
// and returns their stored tenant-relative paths, in input order.
export async function uploadCampaignImages(files: File[]): Promise<string[]> {
  if (files.length === 0) return []
  const formData = new FormData()
  for (const file of files) formData.append('images', file)
  const { data } = await api.post<{ images: string[] }>(`${base()}/upload`, formData, {
    headers: { 'Content-Type': 'multipart/form-data' },
  })
  return data.images ?? []
}

export async function saveCampaign(form: CampaignFormState): Promise<Campaign> {
  if (form.id) {
    const { data } = await api.put<Campaign>(`${base()}/${form.id}`, form)
    return data
  }
  const { data } = await api.post<Campaign>(base(), form)
  return data
}

export async function setCampaignStatus(
  id: string,
  status: Campaign['status'],
): Promise<Campaign | undefined> {
  const { data } = await api.post<Campaign>(`${base()}/${id}/status`, { status })
  return data
}

export async function deleteCampaign(id: string): Promise<void> {
  await api.delete(`${base()}/${id}`)
}

// held: how many sends the AI held because of what staff taught it.
export interface CampaignSendResult { sent: number; fail: number; held: number }

async function postSend(path: string, personalized: boolean): Promise<CampaignSendResult> {
  const { data } = await api.post<{ sent: number; fail?: number; held?: number }>(path, undefined, personalized ? { timeout: 240_000 } : undefined)
  return { sent: data.sent, fail: data.fail ?? 0, held: data.held ?? 0 }
}

export function sendNow(id: string, personalized = false): Promise<CampaignSendResult> {
  return postSend(`${base()}/${id}/send-now`, personalized)
}

// sendHeld sends a one-time campaign to the customers the AI held, once a
// person has decided it should go.
export function sendHeld(id: string, personalized = false): Promise<CampaignSendResult> {
  return postSend(`${base()}/${id}/send-now?held=true`, personalized)
}

export async function getStats(
  dateFrom: string,
  dateTo: string,
  campaignId?: string,
): Promise<CampaignStats> {
  const params: Record<string, string> = { from: dateFrom, to: dateTo }
  if (campaignId) params.campaignId = campaignId
  const { data } = await api.get<CampaignStats>(`${base()}/stats`, { params })
  return data
}
