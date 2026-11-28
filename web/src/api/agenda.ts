import { request, type ApiPath } from './client'
import { isID, isInstant, isPage, isRecord, isVersion, type Guard, type Page } from './contracts'
import { isDate, isTimezone } from './availability'
import { isDuration } from './catalog'

export type AppointmentStatus = 'scheduled' | 'confirmed' | 'canceled' | 'completed' | 'no_show'
export interface Appointment {
  id: string
  business_id: string
  client_id: string
  professional_id: string
  service_id: string
  client_name: string
  professional_name: string
  service_name: string
  duration_minutes: number
  start: string
  end: string
  status: AppointmentStatus
  version: number
  schedule_revision: number
  /** Preço e sinal da reserva (centavos); ausentes em servidores antigos. */
  price_cents?: number | null
  deposit_cents?: number | null
  deposit_paid_at?: string | null
  /** staff (equipe) ou public (link de agendamento). */
  source?: 'staff' | 'public'
  /** Intervalo livre reservado depois do atendimento. */
  buffer_minutes?: number
  /** Recorrência a que pertence. */
  series_id?: string | null
  /** O que a cliente fez pelo link pessoal. */
  client_action?: 'rescheduled' | 'canceled' | null
  client_action_at?: string | null
}
export type AgendaView = 'day' | 'week' | 'month'
export interface AgendaDay { date: string; count: number }
export interface AgendaPage extends Page<Appointment> {
  date: string
  timezone: string
  view?: AgendaView
  from?: string
  to?: string
  days?: AgendaDay[]
}
export const statusLabels: Record<AppointmentStatus, string> = {
  scheduled: 'Agendado', confirmed: 'Confirmado', canceled: 'Cancelado', completed: 'Realizado', no_show: 'Não compareceu',
}
export const isAppointment: Guard<Appointment> = (value): value is Appointment =>
  isRecord(value) && ['id', 'business_id', 'client_id', 'professional_id', 'service_id'].every(field => isID(value[field])) &&
  ['client_name', 'professional_name', 'service_name'].every(field => typeof value[field] === 'string') &&
  isDuration(value.duration_minutes) && isInstant(value.start) && isInstant(value.end) &&
  Date.parse(value.end) - Date.parse(value.start) === value.duration_minutes * 60_000 &&
  typeof value.status === 'string' && Object.hasOwn(statusLabels, value.status) &&
  isVersion(value.version) && isVersion(value.schedule_revision) &&
  (value.price_cents === undefined || value.price_cents === null || (typeof value.price_cents === 'number' && Number.isInteger(value.price_cents) && value.price_cents >= 0)) &&
  (value.deposit_cents === undefined || value.deposit_cents === null || (typeof value.deposit_cents === 'number' && Number.isInteger(value.deposit_cents) && value.deposit_cents > 0)) &&
  (value.deposit_paid_at === undefined || value.deposit_paid_at === null || isInstant(value.deposit_paid_at)) &&
  (value.source === undefined || value.source === 'staff' || value.source === 'public') &&
  (value.buffer_minutes === undefined || (typeof value.buffer_minutes === 'number' && Number.isInteger(value.buffer_minutes) && value.buffer_minutes >= 0 && value.buffer_minutes <= 120)) &&
  (value.series_id === undefined || value.series_id === null || isID(value.series_id)) &&
  (value.client_action === undefined || value.client_action === null || value.client_action === 'rescheduled' || value.client_action === 'canceled') &&
  (value.client_action_at === undefined || value.client_action_at === null || isInstant(value.client_action_at))

export function appointmentPath(businessId: string, id?: string): ApiPath {
  if (!isID(businessId) || (id !== undefined && !isID(id))) throw new Error('Agendamento inválido.')
  return `/businesses/${businessId}/appointments${id ? `/${id}` : ''}`
}
export function scopedAppointment(businessId: string, id?: string): Guard<Appointment> {
  return (value): value is Appointment => isAppointment(value) &&
    value.business_id === businessId && (id === undefined || value.id === id)
}
function periodOf(date: string, view: 'week' | 'month') {
  if (view === 'week') {
    const [year, month, day] = date.split('-').map(Number)
    const cursor = new Date(Date.UTC(year ?? 0, (month ?? 1) - 1, day ?? 1))
    const lead = (cursor.getUTCDay() + 6) % 7
    const from = new Date(Date.UTC(year ?? 0, (month ?? 1) - 1, (day ?? 1) - lead)).toISOString().slice(0, 10)
    const to = new Date(Date.UTC(year ?? 0, (month ?? 1) - 1, (day ?? 1) - lead + 6)).toISOString().slice(0, 10)
    return { from, to }
  }
  const [year, month] = date.split('-').map(Number)
  const last = new Date(Date.UTC(year ?? 0, month ?? 0, 0)).getUTCDate()
  const prefix = date.slice(0, 7)
  return { from: `${prefix}-01`, to: `${prefix}-${String(last).padStart(2, '0')}` }
}
export function agendaGuard(businessId: string, date: string, professionalId: string, view: AgendaView = 'day'): Guard<AgendaPage> {
  return (value): value is AgendaPage => {
    if (!isRecord(value) || value.date !== date || !isDate(value.date) || !isTimezone(value.timezone) || !Array.isArray(value.items)) return false
    if ((value.view === undefined ? 'day' : value.view) !== view) return false
    if (!(value.next_cursor === undefined || typeof value.next_cursor === 'string')) return false
    if (view !== 'day' && value.next_cursor !== undefined) return false
    const itemsFit = value.items.every((item: unknown) => scopedAppointment(businessId)(item) &&
      (!professionalId || item.professional_id === professionalId)) &&
      value.items.every((item: Appointment, index: number, items: Appointment[]) => {
        const previous = items[index - 1]
        return !previous || Date.parse(previous.start) < Date.parse(item.start) ||
          (Date.parse(previous.start) === Date.parse(item.start) && previous.id < item.id)
      })
    if (!itemsFit) return false
    if (view === 'day') return true
    const bounds = periodOf(date, view)
    if (value.from !== bounds.from || value.to !== bounds.to) return false
    return view === 'week' || view === 'month'
  }
}
export async function listAgenda(businessId: string, date: string, professionalId: string, cursor: string | undefined, signal: AbortSignal, view: AgendaView = 'day') {
  if (!isDate(date) || (professionalId && !isID(professionalId)) || !['day', 'week', 'month'].includes(view)) throw new Error('Filtro inválido.')
  const query = new URLSearchParams({ date, limit: '25' })
  if (view !== 'day') query.set('view', view)
  if (professionalId) query.set('professional_id', professionalId)
  if (cursor) query.set('cursor', cursor)
  return (await request(appointmentPath(businessId), agendaGuard(businessId, date, professionalId, view), { query, signal })).data
}
export function businessDate(instant: Date, timezone: string) {
  const parts = new Intl.DateTimeFormat('en-CA', { timeZone: timezone, year: 'numeric', month: '2-digit', day: '2-digit' }).formatToParts(instant)
  const part = (name: string) => parts.find(item => item.type === name)?.value
  return `${part('year')}-${part('month')}-${part('day')}`
}

export interface AppointmentInput { client_id: string; professional_id: string; service_id: string; start: string }
export interface ClientOption { id: string; business_id: string; name: string; version: number; destination_version: number; phone?: string }
export const isClientOption: Guard<ClientOption> = (value): value is ClientOption =>
  isRecord(value) && isID(value.id) && isID(value.business_id) && typeof value.name === 'string' &&
  isVersion(value.version) && isVersion(value.destination_version) &&
  (value.phone === undefined || (typeof value.phone === 'string' && /^\+[1-9][0-9]{1,14}$/.test(value.phone)))
export interface AppointmentEvent {
  id: string; occurred_at: string; origin: 'account' | 'bootstrap' | 'worker' | 'webhook' | 'public'
  actor_id?: string; actor_name?: string; action: string; previous_version?: number; version?: number
}
export const isAppointmentEvent: Guard<AppointmentEvent> = (value): value is AppointmentEvent =>
  isRecord(value) && isID(value.id) && isInstant(value.occurred_at) &&
  typeof value.origin === 'string' && ['account', 'bootstrap', 'worker', 'webhook', 'public'].includes(value.origin) &&
  typeof value.action === 'string' && (value.actor_id === undefined || isID(value.actor_id)) &&
  (value.actor_name === undefined || typeof value.actor_name === 'string') &&
  (value.previous_version === undefined || isVersion(value.previous_version)) &&
  (value.version === undefined || isVersion(value.version))

export async function listClients(businessId: string, search: string, cursor: string | undefined, signal: AbortSignal) {
  appointmentPath(businessId)
  const query = new URLSearchParams({ q: search, limit: '25' })
  if (cursor) query.set('cursor', cursor)
  const guard: Guard<ClientOption> = (value): value is ClientOption => isClientOption(value) && value.business_id === businessId
  return (await request(`/businesses/${businessId}/clients`, isPage(guard), { query, signal })).data
}
export async function getAppointment(businessId: string, id: string, signal: AbortSignal) {
  return (await request(appointmentPath(businessId, id), scopedAppointment(businessId, id), { signal })).data
}
export async function appointmentHistory(businessId: string, id: string, cursor: string | undefined, signal: AbortSignal) {
  const query = new URLSearchParams({ limit: '25' })
  if (cursor) query.set('cursor', cursor)
  return (await request(`${appointmentPath(businessId, id)}/history`, isPage(isAppointmentEvent), { query, signal })).data
}
export async function saveAppointment(businessId: string, editing: Appointment | undefined, input: AppointmentInput, csrfToken: string, idempotencyKey: string, signal: AbortSignal) {
  return (await request(appointmentPath(businessId, editing?.id), scopedAppointment(businessId, editing?.id), {
    method: editing ? 'PUT' : 'POST',
    body: editing ? { ...input, expected_version: editing.version } : { ...input },
    csrfToken, idempotencyKey, signal,
  })).data
}
export async function recordOutcome(businessId: string, appointment: Appointment, status: Exclude<AppointmentStatus, 'scheduled'>, csrfToken: string, idempotencyKey: string, signal: AbortSignal) {
  return (await request(`${appointmentPath(businessId, appointment.id)}/outcomes`, scopedAppointment(businessId, appointment.id), {
    method: 'POST', body: { status, expected_version: appointment.version }, csrfToken, idempotencyKey, signal,
  })).data
}

// Format the instant in the business zone, retaining which occurrence of a repeated hour it is.
export function businessInstant(instant: string, timezone: string) {
  const value = new Date(instant)
  const parts = new Intl.DateTimeFormat('en-GB', {
    timeZone: timezone, year: 'numeric', month: '2-digit', day: '2-digit',
    hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23',
  }).formatToParts(value)
  const part = (name: string) => parts.find(item => item.type === name)?.value ?? ''
  const local = `${part('year')}-${part('month')}-${part('day')}T${part('hour')}:${part('minute')}:${part('second')}`
  const offset = Math.round((Date.parse(`${local}Z`) - Math.floor(value.getTime() / 1000) * 1000) / 60_000)
  const absolute = Math.abs(offset)
  return `${local}${offset < 0 ? '-' : '+'}${String(Math.floor(absolute / 60)).padStart(2, '0')}:${String(absolute % 60).padStart(2, '0')}`
}
/** Horários de início do dia. step (minutos) evita listas enormes: mantém o primeiro
 * horário de cada intervalo (logo após outro atendimento) e os múltiplos do passo. */
export function availableStarts(intervals: Array<{ start: string; latest_start: string }>, date: string, timezone: string, step = 1) {
  const values = new Set<string>()
  const utcDay = Date.parse(`${date}T00:00:00Z`)
  for (const interval of intervals) {
    const first = Date.parse(interval.start)
    // Clip to all possible offsets of the selected day before enumerating minutes.
    const lower = Math.max(first, utcDay - 86_400_000)
    const upper = Math.min(Date.parse(interval.latest_start), utcDay + 172_800_000)
    for (let time = first + Math.ceil((lower - first) / 60_000) * 60_000; time <= upper; time += 60_000) {
      if (step > 1 && time !== first && Math.round(time / 60_000) % step !== 0) continue
      const instant = new Date(time).toISOString()
      if (businessDate(new Date(time), timezone) === date) values.add(businessInstant(instant, timezone))
    }
  }
  return [...values].sort((a, b) => Date.parse(a) - Date.parse(b))
}
export function commandKey(previous: { fingerprint: string; key: string } | undefined, fingerprint: string) {
  return previous?.fingerprint === fingerprint ? previous : { fingerprint, key: crypto.randomUUID() }
}

/** Registra (ou desfaz) manualmente o pagamento do sinal. Não move dinheiro. */
export async function setDepositPaid(businessId: string, appointment: Appointment, paid: boolean, csrfToken: string, signal: AbortSignal) {
  return (await request(`${appointmentPath(businessId, appointment.id)}/deposit`, scopedAppointment(businessId, appointment.id), {
    method: 'POST', body: { paid, expected_version: appointment.version }, csrfToken, signal,
  })).data
}

export interface SeriesResult {
  series_id: string
  created: Appointment[]
  skipped: Array<{ start: string; reason: 'occupied' | 'unavailable' }>
}
/** Agendamento repetido a cada N semanas no mesmo horário. Ocorrências ocupadas são puladas. */
export async function createSeries(businessId: string, input: AppointmentInput, everyWeeks: 1 | 2 | 4, count: number, csrfToken: string, idempotencyKey: string, signal: AbortSignal) {
  const guard: Guard<SeriesResult> = (v): v is SeriesResult => isRecord(v) && isID(v.series_id) &&
    Array.isArray(v.created) && v.created.length > 0 && v.created.every(item => scopedAppointment(businessId)(item) && item.series_id === v.series_id) &&
    Array.isArray(v.skipped) && v.skipped.every(item => isRecord(item) && isInstant(item.start) && (item.reason === 'occupied' || item.reason === 'unavailable'))
  appointmentPath(businessId)
  return (await request(`/businesses/${businessId}/appointment-series`, guard, {
    method: 'POST', body: { ...input, every_weeks: everyWeeks, count }, csrfToken, idempotencyKey, signal,
  })).data
}
/** Cancela este e os próximos agendamentos ativos da recorrência. */
export async function cancelFollowing(businessId: string, appointment: Appointment, csrfToken: string, signal: AbortSignal) {
  const guard: Guard<{ canceled: Appointment[] }> = (v): v is { canceled: Appointment[] } => isRecord(v) &&
    Array.isArray(v.canceled) && v.canceled.every(item => scopedAppointment(businessId)(item) && item.status === 'canceled')
  return (await request(`${appointmentPath(businessId, appointment.id)}/cancel-following`, guard, {
    method: 'POST', body: { expected_version: appointment.version }, csrfToken, signal,
  })).data
}
/** Link pessoal da cliente (criado na primeira vez). */
export async function clientLink(businessId: string, appointment: Appointment, csrfToken: string, signal: AbortSignal) {
  const guard: Guard<{ token: string; cutoff_hours: number }> = (v): v is { token: string; cutoff_hours: number } => isRecord(v) &&
    typeof v.token === 'string' && /^[a-z0-9]{24}$/.test(v.token) && typeof v.cutoff_hours === 'number' && Number.isInteger(v.cutoff_hours)
  return (await request(`${appointmentPath(businessId, appointment.id)}/client-link`, guard, { method: 'POST', csrfToken, signal })).data
}
