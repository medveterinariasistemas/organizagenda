import { ApiError, request, type ApiPath } from './client'
import { isID, isInstant, isPage, isRecord, isVersion, type Guard } from './contracts'
import { isCount } from './crm'
import type { Purpose } from './clients'

export const messageStates = { pending: 'Pendente', prepared: 'Preparada, aceite não confirmado', submitted: 'Aceita pelo canal, entrega não confirmada',
  delivered: 'Entrega confirmada', failed: 'Falha registrada', skipped: 'Excluída do envio', unknown: 'Aguardando conciliação', canceled: 'Cancelada' }
export const attemptStates = { prepared: 'Preparada', submitting: 'Submissão iniciada, resultado não confirmado', accepted: 'Aceita pelo canal',
  delivered: 'Entrega confirmada', read: 'Leitura confirmada', rejected: 'Rejeitada pelo canal', unknown: 'Aguardando conciliação', failed: 'Falha após submissão' }
interface Template { id: string; name: string; language: string; version: number }
export interface Message {
  id: string; business_id: string; client_id: string; kind: 'scheduled_campaign' | 'reactivation' | 'reminder' | 'confirmation'; purpose: Purpose
  campaign_id?: string; campaign_status?: 'scheduled' | 'running' | 'completed' | 'canceled'; appointment_id?: string; schedule_revision?: number; cycle_appointment_id?: string
  authorizer_id: string; configuration_version: number; status: keyof typeof messageStates; reason: string; created_at: string; version: number
  destination: string; destination_version: number; template: Template; destination_source: 'attempt' | 'current_client'
  template_source: 'attempt' | 'campaign' | 'current_configuration'; attempt_count: number; last_attempt_at: string | null
  job_status: string; job_reason: string; next_run_at: string | null; warnings: string[]
}
export interface Attempt {
  id: string; business_id: string; client_id: string; message_id: string; number: number; purpose: Purpose
  destination: string; destination_version: number; channel_id: string; template: Template; state: keyof typeof attemptStates; reason: string
  safe_to_retry: boolean; retry_not_before: string | null; prepared_at: string; submitted_at: string | null; accepted_at: string | null
  delivered_at: string | null; read_at: string | null; failed_at: string | null
  acceptance_known: boolean; delivery_confirmed: boolean; recipient_identity_verified: boolean; warnings: string[]
}
export interface MessageFilters { client_id: string; campaign_id: string; appointment_id: string }
const strings = (v: unknown): v is string[] => Array.isArray(v) && v.every(x => typeof x === 'string')
const nullableInstant = (v: unknown) => v === null || isInstant(v)
const isTemplate: Guard<Template> = (v): v is Template => isRecord(v) && isID(v.id) &&
  typeof v.name === 'string' && typeof v.language === 'string' && isVersion(v.version)
const destination = (v: unknown) => typeof v === 'string' && (v === '' || /^\+[1-9][0-9]{1,14}$/.test(v))
export const isMessage: Guard<Message> = (v): v is Message => isRecord(v) &&
  ['id', 'business_id', 'client_id', 'authorizer_id'].every(k => isID(v[k])) &&
  (v.kind === 'reminder' || v.kind === 'confirmation' ? v.purpose === 'reminder' && isID(v.appointment_id) && isVersion(v.schedule_revision) :
    v.purpose === 'campaign' && (v.kind === 'scheduled_campaign' ? isID(v.campaign_id) : v.kind === 'reactivation' && isID(v.cycle_appointment_id))) &&
  (v.campaign_id === undefined || isID(v.campaign_id)) && (v.appointment_id === undefined || isID(v.appointment_id)) &&
  (v.cycle_appointment_id === undefined || isID(v.cycle_appointment_id)) &&
  (v.campaign_status === undefined || (typeof v.campaign_status === 'string' && ['scheduled', 'running', 'completed', 'canceled'].includes(v.campaign_status))) &&
  isVersion(v.configuration_version) && isVersion(v.version) && typeof v.status === 'string' && Object.hasOwn(messageStates, v.status) &&
  typeof v.reason === 'string' && isInstant(v.created_at) && destination(v.destination) && isVersion(v.destination_version) &&
  isTemplate(v.template) && ['attempt', 'current_client'].includes(String(v.destination_source)) &&
  ['attempt', 'campaign', 'current_configuration'].includes(String(v.template_source)) && isCount(v.attempt_count) &&
  (v.attempt_count === 0 ? v.last_attempt_at === null && v.destination_source === 'current_client' && v.template_source !== 'attempt' :
    isInstant(v.last_attempt_at) && v.destination_source === 'attempt' && v.template_source === 'attempt') &&
  (!['prepared', 'submitted', 'delivered'].includes(v.status) || v.attempt_count > 0) &&
  nullableInstant(v.last_attempt_at) && typeof v.job_status === 'string' && typeof v.job_reason === 'string' &&
  nullableInstant(v.next_run_at) && strings(v.warnings)
export const isAttempt: Guard<Attempt> = (v): v is Attempt => isRecord(v) &&
  ['id', 'business_id', 'client_id', 'message_id', 'channel_id'].every(k => isID(v[k])) &&
  isVersion(v.number) && (v.purpose === 'campaign' || v.purpose === 'reminder') && destination(v.destination) &&
  isVersion(v.destination_version) && isTemplate(v.template) && typeof v.state === 'string' && Object.hasOwn(attemptStates, v.state) &&
  typeof v.reason === 'string' && typeof v.safe_to_retry === 'boolean' && isInstant(v.prepared_at) &&
  ['retry_not_before', 'submitted_at', 'accepted_at', 'delivered_at', 'read_at', 'failed_at'].every(k => nullableInstant(v[k])) &&
  typeof v.acceptance_known === 'boolean' && v.acceptance_known === (v.accepted_at !== null) &&
  typeof v.delivery_confirmed === 'boolean' && v.delivery_confirmed === (v.delivered_at !== null || v.read_at !== null) &&
  (!['accepted', 'delivered', 'read'].includes(v.state) || v.acceptance_known) &&
  (!['delivered', 'read'].includes(v.state) || v.delivery_confirmed) && (v.state !== 'read' || isInstant(v.read_at)) &&
  (!v.safe_to_retry || (v.state === 'rejected' && !v.acceptance_known && !v.delivery_confirmed)) &&
  typeof v.recipient_identity_verified === 'boolean' && strings(v.warnings)
function path(bid: string, id?: string): ApiPath {
  if (!isID(bid) || (id !== undefined && !isID(id))) throw new ApiError('protocol', 'Comunicação ou negócio inválido.')
  return `/businesses/${bid}/messages${id ? `/${id}/attempts` : ''}`
}
export async function listMessages(bid: string, filters: MessageFilters, cursor: string | undefined, signal: AbortSignal) {
  const query = new URLSearchParams({ limit: '25' })
  for (const [k, id] of Object.entries(filters)) {
    if (id && !isID(id)) throw new ApiError('protocol', 'Filtro de comunicação inválido.')
    if (id) query.set(k, id)
  }
  if (cursor) query.set('cursor', cursor)
  return (await request(path(bid), isPage((v): v is Message => isMessage(v) && v.business_id === bid &&
    (!filters.client_id || v.client_id === filters.client_id) && (!filters.campaign_id || v.campaign_id === filters.campaign_id) &&
    (!filters.appointment_id || v.appointment_id === filters.appointment_id)), { query, signal })).data
}
export async function listAttempts(bid: string, message: Message, cursor: string | undefined, signal: AbortSignal) {
  const query = new URLSearchParams({ limit: '25' }); if (cursor) query.set('cursor', cursor)
  return (await request(path(bid, message.id), isPage((v): v is Attempt => isAttempt(v) && v.business_id === bid &&
    v.message_id === message.id && v.client_id === message.client_id && v.purpose === message.purpose && v.destination !== ''), { query, signal })).data
}
