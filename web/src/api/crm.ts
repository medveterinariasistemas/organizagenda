import { request, type ApiPath } from './client'
import { isID, isInstant, isPage, isRecord, type Guard, type Page } from './contracts'
import { clientsPath, isClient, type Client } from './clients'
import type { AppointmentStatus } from './agenda'

export interface Attendance {
  has_completed_attendance: boolean; last_visit: string | null; last_appointment_id: string | null
}
export interface Relationship extends Attendance {
  client_id: string; timezone: string
  /** Resumo (opcional em servidores antigos). */
  completed_count?: number; first_visit?: string | null; top_service_name?: string | null
}
export interface SegmentClient extends Client, Attendance {}
export interface SegmentPage extends Page<SegmentClient> { timezone: string; as_of: string }
export interface SegmentFilters { service: string; inactiveDays: string; history: 'all' | 'completed' | 'none' }
export interface Indicators {
  from: string; to: string; timezone: string; counts: Record<AppointmentStatus, number>
  services: Array<{ service_id: string; service_name: string; completed: number }>
  /** Soma dos preços registrados (centavos); ausente em servidores antigos. */
  revenue?: { expected_cents: number; completed_cents: number; no_show_cents: number; deposits_paid_cents: number; unpriced: number }
}
export const isCount = (v: unknown): v is number => typeof v === 'number' && Number.isSafeInteger(v) && v >= 0
export const isDays = (v: string) => /^[1-9]\d*$/.test(v) && Number(v) <= 2_147_483_647
export const isDate = (v: string) => /^\d{4}-\d{2}-\d{2}$/.test(v) && !v.startsWith('0000') && isInstant(`${v}T00:00:00Z`)
export const isAttendance: Guard<Attendance> = (v): v is Attendance => isRecord(v) &&
  (v.has_completed_attendance === true ? isInstant(v.last_visit) && isID(v.last_appointment_id) :
    v.has_completed_attendance === false && v.last_visit === null && v.last_appointment_id === null)
export const isRelationship: Guard<Relationship> = (v): v is Relationship =>
  isRecord(v) && isAttendance(v) && isID(v.client_id) && typeof v.timezone === 'string' &&
  (v.completed_count === undefined || isCount(v.completed_count)) &&
  (v.first_visit === undefined || v.first_visit === null || isInstant(v.first_visit)) &&
  (v.top_service_name === undefined || v.top_service_name === null || typeof v.top_service_name === 'string')
export const isSegmentClient: Guard<SegmentClient> = (v): v is SegmentClient => isClient(v) && isAttendance(v)
export const isSegmentPage: Guard<SegmentPage> = (v): v is SegmentPage =>
  isRecord(v) && typeof v.timezone === 'string' && isInstant(v.as_of) && isPage(isSegmentClient)(v)
export const isIndicators: Guard<Indicators> = (v): v is Indicators => isRecord(v) &&
  typeof v.from === 'string' && isDate(v.from) && typeof v.to === 'string' && isDate(v.to) && v.from < v.to &&
  typeof v.timezone === 'string' && isRecord(v.counts) &&
  ['scheduled', 'confirmed', 'completed', 'canceled', 'no_show'].every(k => isRecord(v.counts) && isCount(v.counts[k])) &&
  Array.isArray(v.services) && v.services.every(s => isRecord(s) && isID(s.service_id) &&
    typeof s.service_name === 'string' && isCount(s.completed) && s.completed > 0) &&
  (v.revenue === undefined || (isRecord(v.revenue) &&
    ['expected_cents', 'completed_cents', 'no_show_cents', 'deposits_paid_cents', 'unpriced'].every(k => isRecord(v.revenue) && isCount(v.revenue[k]))))
function businessPath(bid: string, suffix: string): ApiPath {
  if (!isID(bid)) throw new Error('Negócio inválido.')
  return `/businesses/${bid}/${suffix}`
}
export async function getRelationship(bid: string, id: string, timezone: string, signal: AbortSignal) {
  return (await request(`${clientsPath(bid, id)}/relationship`, (v): v is Relationship =>
    isRelationship(v) && v.client_id === id && v.timezone === timezone, { signal })).data
}
export async function listSegment(bid: string, timezone: string, filters: SegmentFilters, cursor: string | undefined, signal: AbortSignal) {
  const query = new URLSearchParams({ history: filters.history, limit: '25' })
  if (filters.service) query.set('service_id', filters.service)
  if (filters.inactiveDays) query.set('inactive_days', filters.inactiveDays)
  if (cursor) query.set('cursor', cursor)
  return (await request(businessPath(bid, 'client-segments'), (v): v is SegmentPage =>
    isSegmentPage(v) && v.timezone === timezone && v.items.every(c => c.business_id === bid), { signal, query })).data
}
export async function getIndicators(bid: string, timezone: string, from: string, to: string, signal: AbortSignal) {
  const query = new URLSearchParams({ from, to })
  return (await request(businessPath(bid, 'indicators'), (v): v is Indicators =>
    isIndicators(v) && v.timezone === timezone && v.from === from && v.to === to, { signal, query })).data
}
