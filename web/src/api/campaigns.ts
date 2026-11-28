import { ApiError, request, type ApiPath } from './client'
import { isID, isInstant, isPage, isRecord, isVersion, type Guard } from './contracts'
import { isDuration } from './catalog'
import { isCount } from './crm'

export interface Audience {
  mode: 'segment' | 'clients'; history: 'all' | 'completed' | 'none'
  client_ids?: string[]; service_id?: string; inactive_days?: number
}
export interface CampaignInput { template_id: string; audience: Audience; send_at: string }
export interface Campaign {
  id: string; business_id: string; authorizer_id: string; channel_id: string; template_id: string
  template_version: number; template_name: string; template_language: string; audience: Audience
  send_at: string; status: 'scheduled' | 'running' | 'completed' | 'canceled'
  recipient_count: number; version: number; timezone: string
}
export interface CampaignPreview {
  as_of: string; matched: number; eligible: number; exclusions: Array<{ reason: string; count: number }>
}
export const campaignStatus = { scheduled: 'Agendada', running: 'Em processamento', completed: 'Processamento concluído', canceled: 'Cancelada' }
export const isAudience: Guard<Audience> = (v): v is Audience => isRecord(v) &&
  (v.history === 'all' || v.history === 'completed' || v.history === 'none') &&
  (v.service_id === undefined || isID(v.service_id)) && (v.inactive_days === undefined || isDuration(v.inactive_days)) &&
  (v.mode === 'segment' ? v.client_ids === undefined || (Array.isArray(v.client_ids) && v.client_ids.length === 0) :
    v.mode === 'clients' && Array.isArray(v.client_ids) && v.client_ids.length > 0 &&
    v.client_ids.every(isID) && new Set(v.client_ids).size === v.client_ids.length)
export const isCampaign: Guard<Campaign> = (v): v is Campaign => isRecord(v) &&
  ['id', 'business_id', 'authorizer_id', 'channel_id', 'template_id'].every(k => isID(v[k])) &&
  ['template_name', 'template_language', 'timezone'].every(k => typeof v[k] === 'string' && v[k] !== '') &&
  isVersion(v.template_version) && isVersion(v.version) && isAudience(v.audience) && isInstant(v.send_at) &&
  typeof v.status === 'string' && Object.hasOwn(campaignStatus, v.status) && isCount(v.recipient_count) && v.recipient_count > 0
export const isCampaignPreview: Guard<CampaignPreview> = (v): v is CampaignPreview => {
  if (!isRecord(v) || !isInstant(v.as_of) || !isCount(v.matched) || !isCount(v.eligible) || !Array.isArray(v.exclusions)) return false
  let total = v.eligible
  const reasons = new Set<string>()
  for (const item of v.exclusions) {
    if (!isRecord(item) || typeof item.reason !== 'string' || !item.reason || reasons.has(item.reason) || !isCount(item.count) || item.count === 0) return false
    reasons.add(item.reason); total += item.count
  }
  return Number.isSafeInteger(total) && total === v.matched
}
export function isFutureCampaignTime(value: string, now = Date.now()) {
  return isInstant(value) && !value.startsWith('0000') && !/\.\d{7,}/.test(value) && Date.parse(value) > now
}
function path(bid: string, id?: string): ApiPath {
  if (!isID(bid) || (id !== undefined && !isID(id))) throw new ApiError('protocol', 'Campanha ou negócio inválido.')
  return `/businesses/${bid}/campaigns${id ? `/${id}` : ''}`
}
function scoped(bid: string, timezone: string, id?: string): Guard<Campaign> {
  return (v): v is Campaign => isCampaign(v) && v.business_id === bid && v.timezone === timezone && (id === undefined || v.id === id)
}
export async function listCampaigns(bid: string, timezone: string, cursor: string | undefined, signal: AbortSignal) {
  const query = new URLSearchParams({ limit: '25' }); if (cursor) query.set('cursor', cursor)
  return (await request(path(bid), isPage(scoped(bid, timezone)), { signal, query })).data
}
export async function getCampaign(bid: string, timezone: string, id: string, signal: AbortSignal) {
  return (await request(path(bid, id), scoped(bid, timezone, id), { signal })).data
}
export async function previewCampaign(bid: string, input: CampaignInput, csrf: string, signal: AbortSignal) {
  return (await request(`${path(bid)}/preview`, (v): v is CampaignPreview => isCampaignPreview(v) &&
    (input.audience.mode !== 'clients' || v.matched <= (input.audience.client_ids?.length ?? 0)), {
    method: 'POST', csrfToken: csrf, signal, body: { template_id: input.template_id, audience: { ...input.audience } },
  })).data
}
export async function createCampaign(bid: string, timezone: string, input: CampaignInput, csrf: string, token: string, signal: AbortSignal) {
  return (await request(path(bid), scoped(bid, timezone), {
    method: 'POST', csrfToken: csrf, idempotencyKey: token, signal, body: { ...input, audience: { ...input.audience } },
  })).data
}
export async function cancelCampaign(bid: string, timezone: string, item: Campaign, csrf: string, token: string, signal: AbortSignal) {
  return (await request(`${path(bid, item.id)}/cancel`, scoped(bid, timezone, item.id), {
    method: 'POST', csrfToken: csrf, idempotencyKey: token, signal, body: { expected_version: item.version },
  })).data
}
