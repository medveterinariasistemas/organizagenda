import { request, type ApiPath } from './client'
import { isID, isInstant, isPage, isRecord, isVersion, type Guard } from './contracts'

export interface Client {
  id: string; business_id: string; name: string; phone?: string
  version: number; destination_version: number
}
export type Purpose = 'campaign' | 'reminder'
export interface ConsentEvent {
  id: string; business_id: string; client_id: string; purpose: Purpose
  destination: string; destination_version: number; state: 'granted' | 'revoked'
  source: string; occurred_at: string; recorded_at: string; actor_id: string; version: number
}
export interface Permission {
  purpose: Purpose; state: 'not_granted' | 'granted' | 'revoked'; version: number; last_event: ConsentEvent | null
}
export interface Permissions {
  client_id: string; destination: string; destination_version: number; permissions: Permission[]
}
export interface Consumption {
  id: string; appointment_id: string; client_id: string; professional_id: string; service_id: string
  client_name: string; professional_name: string; service_name: string
  duration_minutes: number; occurred_at: string; recorded_at: string
}
/** Item da listagem: o cliente e sua última visita concluída (opcional em servidores antigos). */
export interface ClientListItem extends Client { last_visit?: string | null }
export const isPhone = (value: string) => /^\+[1-9][0-9]{1,14}$/.test(value.replace(/[\s().-]/g, ''))
const isPurpose = (value: unknown): value is Purpose => value === 'campaign' || value === 'reminder'
export const isClient: Guard<Client> = (v): v is Client => isRecord(v) && isID(v.id) &&
  isID(v.business_id) && typeof v.name === 'string' && v.name.trim().length > 0 &&
  (v.phone === undefined || (typeof v.phone === 'string' && /^\+[1-9][0-9]{1,14}$/.test(v.phone))) &&
  isVersion(v.version) && isVersion(v.destination_version)
export const isConsentEvent: Guard<ConsentEvent> = (v): v is ConsentEvent => isRecord(v) &&
  isID(v.id) && isID(v.business_id) && isID(v.client_id) && isID(v.actor_id) && isPurpose(v.purpose) &&
  typeof v.destination === 'string' && isPhone(v.destination) && isVersion(v.destination_version) &&
  (v.state === 'granted' || v.state === 'revoked') && typeof v.source === 'string' &&
  isInstant(v.occurred_at) && isInstant(v.recorded_at) && isVersion(v.version)
export const isPermissions: Guard<Permissions> = (v): v is Permissions => isRecord(v) && isID(v.client_id) &&
  typeof v.destination === 'string' && (v.destination === '' || isPhone(v.destination)) &&
  isVersion(v.destination_version) && Array.isArray(v.permissions) && v.permissions.length === 2 &&
  new Set(v.permissions.map(p => isRecord(p) ? p.purpose : undefined)).size === 2 &&
  v.permissions.every(p => isRecord(p) && isPurpose(p.purpose) &&
    (p.state === 'not_granted' ? p.version === 0 && p.last_event === null :
      (p.state === 'granted' || p.state === 'revoked') && isVersion(p.version) && isConsentEvent(p.last_event) &&
      p.last_event.purpose === p.purpose && p.last_event.state === p.state && p.last_event.version === p.version &&
      p.last_event.client_id === v.client_id && p.last_event.destination === v.destination &&
      p.last_event.destination_version === v.destination_version))
export const isConsumption: Guard<Consumption> = (v): v is Consumption => isRecord(v) &&
  ['id', 'appointment_id', 'client_id', 'professional_id', 'service_id'].every(k => isID(v[k])) &&
  ['client_name', 'professional_name', 'service_name'].every(k => typeof v[k] === 'string') &&
  isVersion(v.duration_minutes) && isInstant(v.occurred_at) && isInstant(v.recorded_at)

export function clientsPath(businessId: string, clientId?: string): ApiPath {
  if (!isID(businessId) || (clientId !== undefined && !isID(clientId))) throw new Error('Cliente ou negócio inválido.')
  return `/businesses/${businessId}/clients${clientId ? `/${clientId}` : ''}`
}
export async function listClients(bid: string, search: string, cursor: string | undefined, signal: AbortSignal) {
  const query = new URLSearchParams({ q: search, limit: '25' })
  if (cursor) query.set('cursor', cursor)
  return (await request(clientsPath(bid), isPage((v): v is ClientListItem => isClient(v) && v.business_id === bid &&
    (!('last_visit' in v) || v.last_visit === null || isInstant(v.last_visit))), { query, signal })).data
}
export async function getClient(bid: string, id: string, signal: AbortSignal) {
  return (await request(clientsPath(bid, id), (v): v is Client => isClient(v) && v.business_id === bid && v.id === id, { signal })).data
}
export async function saveClient(bid: string, id: string | undefined, name: string, phone: string, version: number | undefined, csrf: string, signal: AbortSignal) {
  return (await request(clientsPath(bid, id), (v): v is Client => isClient(v) && v.business_id === bid && (!id || v.id === id), {
    method: id ? 'PATCH' : 'POST', body: { name, phone, ...(version ? { expected_version: version } : {}) }, csrfToken: csrf, signal,
  })).data
}
export async function getPermissions(bid: string, id: string, signal: AbortSignal) {
  return (await request(`${clientsPath(bid, id)}/consents`, (v): v is Permissions =>
    isPermissions(v) && v.client_id === id && v.permissions.every(p => !p.last_event || p.last_event.business_id === bid), { signal })).data
}
export async function clientHistory(bid: string, id: string, cursor: string | undefined, signal: AbortSignal) {
  const query = new URLSearchParams({ limit: '25' }); if (cursor) query.set('cursor', cursor)
  return (await request(`${clientsPath(bid, id)}/history`, isPage((v): v is Consumption => isConsumption(v) && v.client_id === id), { signal, query })).data
}
export async function consentHistory(bid: string, id: string, cursor: string | undefined, signal: AbortSignal) {
  const query = new URLSearchParams({ limit: '25' }); if (cursor) query.set('cursor', cursor)
  return (await request(`${clientsPath(bid, id)}/consent-history`, isPage((v): v is ConsentEvent =>
    isConsentEvent(v) && v.business_id === bid && v.client_id === id), { signal, query })).data
}
export async function saveConsent(bid: string, id: string, permission: Permission, current: Permissions, state: 'granted' | 'revoked', source: string, occurredAt: string, csrf: string, signal: AbortSignal) {
  return (await request(`${clientsPath(bid, id)}/consents`, (v): v is ConsentEvent =>
    isConsentEvent(v) && v.business_id === bid && v.client_id === id && v.purpose === permission.purpose, {
    method: 'POST', csrfToken: csrf, signal, body: {
      purpose: permission.purpose, state, source, occurred_at: occurredAt, destination: current.destination,
      expected_destination_version: current.destination_version, expected_version: permission.version,
    },
  })).data
}
