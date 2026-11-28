import { request } from './client'
import { isID, isInstant, isRecord, type Guard } from './contracts'
import { isWorkspace, type Workspace } from './identity'
import { isCount, isDate } from './crm'

export interface BusinessOverview extends Workspace {
  date: string
  today: { scheduled: number; confirmed: number; completed: number; canceled: number; no_show: number }
  pending_requests: number
  unconfirmed: number
  inactive_clients: number
  next: { id: string; start: string; client_name: string; service_name: string } | null
}
export interface Overview { as_of: string; items: BusinessOverview[] }

const isBusinessOverview: Guard<BusinessOverview> = (v): v is BusinessOverview => isWorkspace(v) && isRecord(v) &&
  typeof v.date === 'string' && isDate(v.date) && isRecord(v.today) &&
  ['scheduled', 'confirmed', 'completed', 'canceled', 'no_show'].every(k => isRecord(v.today) && isCount(v.today[k])) &&
  isCount(v.pending_requests) && isCount(v.unconfirmed) && isCount(v.inactive_clients) &&
  (v.next === null || (isRecord(v.next) && isID(v.next.id) && isInstant(v.next.start) &&
    typeof v.next.client_name === 'string' && typeof v.next.service_name === 'string'))
export const isOverview: Guard<Overview> = (v): v is Overview => isRecord(v) && isInstant(v.as_of) &&
  Array.isArray(v.items) && v.items.every(isBusinessOverview)

export async function getOverview(signal: AbortSignal) {
  return (await request('/overview', isOverview, { signal })).data
}

/** Avisos: pedidos pelo link e remarcações/cancelamentos feitos pelas clientes. */
export type NotificationKind = 'request' | 'rescheduled' | 'canceled' | 'opening'
export interface Notification {
  kind: NotificationKind; business_id: string; business_name: string; timezone: string; appointment_id: string
  client_name: string; service_name: string; professional_name: string; start: string; at: string
  /** Em opening: quantas pessoas da espera receberam o horário. */
  waiting?: number
}
export interface Notifications { pending: number; items: Notification[]; as_of: string; invitations?: number }
const isNotification: Guard<Notification> = (v): v is Notification => isRecord(v) &&
  (v.kind === 'request' || v.kind === 'rescheduled' || v.kind === 'canceled' || v.kind === 'opening') &&
  (v.waiting === undefined || isCount(v.waiting)) && isID(v.business_id) && isID(v.appointment_id) &&
  ['business_name', 'timezone', 'client_name', 'service_name', 'professional_name'].every(key => typeof v[key] === 'string') &&
  isInstant(v.start) && isInstant(v.at)
export const isNotifications: Guard<Notifications> = (v): v is Notifications => isRecord(v) && isCount(v.pending) &&
  isInstant(v.as_of) && (v.invitations === undefined || isCount(v.invitations)) && Array.isArray(v.items) && v.items.length <= 30 && v.items.every(isNotification)
export async function getNotifications(signal: AbortSignal) {
  return (await request('/notifications', isNotifications, { signal })).data
}
