import { request, type ApiPath } from './client'
import { isID, isPage, isRecord, isVersion, type Guard } from './contracts'

export type CatalogKind = 'professionals' | 'services'
export interface Professional {
  id: string
  business_id: string
  name: string
  account_id?: string
  active: boolean
  version: number
  /** Serviços que ela faz; vazio = todos. */
  service_ids?: string[]
  /** Comissão em centésimos de por cento (1000 = 10%). */
  commission_bps?: number
}
export interface Service extends Professional {
  duration_minutes: number
  /** Centavos; null/ausente quando não informado. */
  price_cents?: number | null
  deposit_percent?: number | null
  /** Intervalo livre depois do atendimento, em minutos. */
  buffer_minutes?: number
}
export type CatalogItem = Professional | Service
export interface CatalogInput {
  name?: string
  duration_minutes?: number
  price_cents?: number | null
  deposit_percent?: number | null
  active?: boolean
  buffer_minutes?: number
  service_ids?: string[]
  expected_version?: number
}

export const isDuration = (value: unknown): value is number =>
  typeof value === 'number' && Number.isInteger(value) && value > 0 && value <= 2_147_483_647

export const isProfessional: Guard<Professional> = (value): value is Professional =>
  isRecord(value) && isID(value.id) && isID(value.business_id) &&
  typeof value.name === 'string' && value.name.trim().length > 0 &&
  (value.account_id === undefined || isID(value.account_id)) &&
  typeof value.active === 'boolean' && isVersion(value.version) &&
  (value.service_ids === undefined || (Array.isArray(value.service_ids) && value.service_ids.every(id => isID(id)))) &&
  (value.commission_bps === undefined || (typeof value.commission_bps === 'number' && Number.isInteger(value.commission_bps) && value.commission_bps >= 0 && value.commission_bps <= 10_000))

const optionalInt = (value: unknown, min: number, max: number) =>
  value === undefined || value === null || (typeof value === 'number' && Number.isInteger(value) && value >= min && value <= max)
export const isService: Guard<Service> = (value): value is Service =>
  isProfessional(value) && 'duration_minutes' in value && isDuration(value.duration_minutes) &&
  optionalInt((value as Record<string, unknown>).price_cents, 0, 100_000_000) &&
  optionalInt((value as Record<string, unknown>).deposit_percent, 1, 100) &&
  optionalInt((value as Record<string, unknown>).buffer_minutes, 0, 120)

function scopedGuard(kind: CatalogKind, businessId: string): Guard<CatalogItem> {
  const guard: Guard<CatalogItem> = kind === 'services' ? isService : isProfessional
  return (value): value is CatalogItem => guard(value) && value.business_id === businessId
}

function safe(item: CatalogItem): CatalogItem {
  return {
    id: item.id, business_id: item.business_id, name: item.name, active: item.active, version: item.version,
    ...('duration_minutes' in item ? { duration_minutes: item.duration_minutes } : {}),
    ...('price_cents' in item && typeof item.price_cents === 'number' ? { price_cents: item.price_cents } : {}),
    ...('deposit_percent' in item && typeof item.deposit_percent === 'number' ? { deposit_percent: item.deposit_percent } : {}),
    ...('buffer_minutes' in item && typeof item.buffer_minutes === 'number' ? { buffer_minutes: item.buffer_minutes } : {}),
    ...(!('duration_minutes' in item) && item.service_ids ? { service_ids: [...item.service_ids] } : {}),
    ...(!('duration_minutes' in item) && typeof item.commission_bps === 'number' ? { commission_bps: item.commission_bps } : {}),
    ...(item.account_id ? { account_id: item.account_id } : {}),
  }
}

function path(kind: CatalogKind, businessId: string): ApiPath {
  if (!isID(businessId)) throw new Error('Negócio inválido.')
  return `/businesses/${businessId}/${kind}`
}

export async function listCatalog(kind: CatalogKind, businessId: string, cursor: string | undefined, signal: AbortSignal) {
  const query = new URLSearchParams({ include_inactive: 'true', limit: '25' })
  if (cursor) query.set('cursor', cursor)
  const { data } = await request(path(kind, businessId), isPage(scopedGuard(kind, businessId)), { query, signal })
  return { items: data.items.map(safe), ...(data.next_cursor ? { next_cursor: data.next_cursor } : {}) }
}

export async function saveCatalog(kind: CatalogKind, businessId: string, itemId: string | undefined, input: CatalogInput, csrfToken: string, signal: AbortSignal) {
  if (itemId !== undefined && !isID(itemId)) throw new Error('Cadastro inválido.')
  const base = path(kind, businessId)
  const { data } = await request(itemId ? `${base}/${itemId}` : base, scopedGuard(kind, businessId), {
    method: itemId ? 'PATCH' : 'POST', body: { ...input }, csrfToken, signal,
  })
  return safe(data)
}

/** Somente a responsável: comissão da profissional sobre os atendimentos realizados. */
export async function setCommission(businessId: string, professional: Professional, commissionBps: number, csrfToken: string, signal: AbortSignal) {
  if (!isID(professional.id)) throw new Error('Cadastro inválido.')
  const { data } = await request(`${path('professionals', businessId)}/${professional.id}/commission`, scopedGuard('professionals', businessId), {
    method: 'PUT', body: { commission_bps: commissionBps, expected_version: professional.version }, csrfToken, signal,
  })
  return safe(data) as Professional
}

/** Profissionais que fazem o serviço (lista vazia = faz todos). */
export function offers(professional: Pick<Professional, 'service_ids'>, serviceId: string) {
  return !professional.service_ids?.length || professional.service_ids.includes(serviceId)
}
