import { request, requestNoContent, type ApiPath } from './client'
import { isID, isInstant, isPage, isRecord, isVersion, type Guard } from './contracts'
import { isDuration } from './catalog'

export interface WorkingInterval { weekday: number; start_minute: number; end_minute: number }
export interface WeeklyAvailability {
  professional_id: string
  timezone: string
  version: number
  intervals: WorkingInterval[]
}
export interface Block {
  id: string
  business_id: string
  professional_id: string
  start: string
  end: string
  version: number
}
export interface AvailableIntervals {
  date: string
  timezone: string
  professional_id: string
  service_id: string
  duration_minutes: number
  intervals: Array<{ start: string; end: string; latest_start: string }>
}

export function isTimezone(value: unknown): value is string {
  if (typeof value !== 'string' || !value) return false
  try { new Intl.DateTimeFormat('pt-BR', { timeZone: value }); return true } catch { return false }
}
export function isDate(value: unknown): value is string {
  return typeof value === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(value) &&
    isInstant(`${value}T00:00:00Z`)
}
const integer = (value: unknown, min: number, max: number): value is number =>
  typeof value === 'number' && Number.isInteger(value) && value >= min && value <= max

export const isWorkingInterval: Guard<WorkingInterval> = (value): value is WorkingInterval =>
  isRecord(value) && integer(value.weekday, 0, 6) && integer(value.start_minute, 0, 1439) &&
  integer(value.end_minute, 1, 1440) && value.start_minute < value.end_minute

export function validWeek(intervals: WorkingInterval[]) {
  if (!intervals.every(isWorkingInterval)) return false
  const sorted = [...intervals].sort((a, b) => a.weekday - b.weekday || a.start_minute - b.start_minute)
  return sorted.every((item, index) => {
    const previous = sorted[index - 1]
    return !previous || previous.weekday !== item.weekday || previous.end_minute <= item.start_minute
  })
}
export const isWeeklyAvailability: Guard<WeeklyAvailability> = (value): value is WeeklyAvailability =>
  isRecord(value) && isID(value.professional_id) && isTimezone(value.timezone) && isVersion(value.version) &&
  Array.isArray(value.intervals) && value.intervals.every(isWorkingInterval) && validWeek(value.intervals)

export const isBlock: Guard<Block> = (value): value is Block =>
  isRecord(value) && isID(value.id) && isID(value.business_id) && isID(value.professional_id) &&
  isInstant(value.start) && isInstant(value.end) && Date.parse(value.start) < Date.parse(value.end) &&
  isVersion(value.version)

export const isAvailableIntervals: Guard<AvailableIntervals> = (value): value is AvailableIntervals =>
  isRecord(value) && isDate(value.date) && isTimezone(value.timezone) &&
  isID(value.professional_id) && isID(value.service_id) && isDuration(value.duration_minutes) &&
  Array.isArray(value.intervals) && value.intervals.every((item: unknown) =>
    isRecord(item) && isInstant(item.start) && isInstant(item.end) && isInstant(item.latest_start) &&
    Date.parse(item.start) <= Date.parse(item.latest_start) &&
    Date.parse(item.latest_start) + Number(value.duration_minutes) * 60_000 <= Date.parse(item.end))

export function minuteText(minute: number) {
  return `${String(Math.floor(minute / 60)).padStart(2, '0')}:${String(minute % 60).padStart(2, '0')}`
}
export function parseMinute(text: string, end = false) {
  if (end && text === '24:00') return 1440
  if (!/^(?:[01]\d|2[0-3]):[0-5]\d$/.test(text)) return NaN
  return Number(text.slice(0, 2)) * 60 + Number(text.slice(3))
}
export function formatInstant(instant: string, timezone: string) {
  return new Intl.DateTimeFormat('pt-BR', {
    timeZone: timezone, dateStyle: 'short', timeStyle: 'short',
  }).format(new Date(instant))
}
function base(businessId: string): ApiPath {
  if (!isID(businessId)) throw new Error('Negócio inválido.')
  return `/businesses/${businessId}`
}
function checkedId(id: string) {
  if (!isID(id)) throw new Error('Cadastro inválido.')
  return id
}
function weekPath(businessId: string, professionalId: string): ApiPath {
  return `${base(businessId)}/professionals/${checkedId(professionalId)}/working-intervals`
}
function weekGuard(professionalId: string): Guard<WeeklyAvailability> {
  return (value): value is WeeklyAvailability => isWeeklyAvailability(value) && value.professional_id === professionalId
}
function blockGuard(businessId: string, professionalId: string, id?: string): Guard<Block> {
  return (value): value is Block => isBlock(value) && value.business_id === businessId &&
    value.professional_id === professionalId && (id === undefined || value.id === id)
}
export async function getWeek(businessId: string, professionalId: string, signal: AbortSignal) {
  return (await request(weekPath(businessId, professionalId), weekGuard(professionalId), { signal })).data
}
export async function saveWeek(businessId: string, professionalId: string, version: number, intervals: WorkingInterval[], csrfToken: string, signal: AbortSignal) {
  return (await request(weekPath(businessId, professionalId), weekGuard(professionalId), {
    method: 'PUT', body: { expected_version: version, intervals: intervals.map(item => ({ ...item })) }, csrfToken, signal,
  })).data
}
export async function listBlocks(businessId: string, professionalId: string, cursor: string | undefined, signal: AbortSignal) {
  const query = new URLSearchParams({ professional_id: checkedId(professionalId), limit: '25' })
  if (cursor) query.set('cursor', cursor)
  return (await request(`${base(businessId)}/blocks`, isPage(blockGuard(businessId, professionalId)), { query, signal })).data
}
export async function getBlock(businessId: string, professionalId: string, id: string, signal: AbortSignal) {
  return (await request(`${base(businessId)}/blocks/${checkedId(id)}`, blockGuard(businessId, professionalId, id), { signal })).data
}
export async function saveBlock(businessId: string, professionalId: string, editing: Block | undefined, start: string, end: string, csrfToken: string, signal: AbortSignal) {
  const path: ApiPath = editing ? `${base(businessId)}/blocks/${checkedId(editing.id)}` : `${base(businessId)}/blocks`
  return (await request(path, blockGuard(businessId, professionalId, editing?.id), {
    method: editing ? 'PUT' : 'POST',
    body: editing ? { expected_version: editing.version, start, end } : { professional_id: checkedId(professionalId), start, end },
    csrfToken, signal,
  })).data
}
export async function deleteBlock(businessId: string, block: Block, csrfToken: string, signal: AbortSignal) {
  await requestNoContent(`${base(businessId)}/blocks/${checkedId(block.id)}`, {
    method: 'DELETE', body: { expected_version: block.version }, csrfToken, signal,
  })
}
export async function getAvailability(businessId: string, professionalId: string, serviceId: string, date: string, signal: AbortSignal, excludeAppointmentId?: string) {
  if (!isDate(date)) throw new Error('Data inválida.')
  const guard: Guard<AvailableIntervals> = (value): value is AvailableIntervals => isAvailableIntervals(value) &&
    value.professional_id === professionalId && value.service_id === serviceId && value.date === date
  const query = new URLSearchParams({ professional_id: checkedId(professionalId), service_id: checkedId(serviceId), date })
  if (excludeAppointmentId) query.set('exclude_appointment_id', checkedId(excludeAppointmentId))
  return (await request(`${base(businessId)}/availability`, guard, { query, signal })).data
}

/** Offset (em minutos) do fuso em um instante UTC. */
function zoneOffsetMinutes(utcMillis: number, timezone: string) {
  const parts = new Intl.DateTimeFormat('en-GB', {
    timeZone: timezone, year: 'numeric', month: '2-digit', day: '2-digit',
    hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23',
  }).formatToParts(new Date(utcMillis))
  const part = (name: string) => Number(parts.find(item => item.type === name)?.value ?? 0)
  const asUtc = Date.UTC(part('year'), part('month') - 1, part('day'), part('hour'), part('minute'), part('second'))
  return Math.round((asUtc - Math.floor(utcMillis / 1000) * 1000) / 60_000)
}

/**
 * Converte "AAAA-MM-DDTHH:mm" (relógio do negócio) em instante RFC3339 com o
 * offset real do fuso do negócio. Em horas repetidas, usa a primeira ocorrência;
 * horários inexistentes (salto de horário de verão) retornam ''.
 */
export function zonedInstant(local: string, timezone: string): string {
  const match = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})$/.exec(local)
  if (!match || !isTimezone(timezone)) return ''
  const [, y, mo, d, h, mi] = match.map(Number) as [number, number, number, number, number, number]
  const wall = Date.UTC(y, mo - 1, d, h, mi)
  if (!Number.isFinite(wall)) return ''
  const candidates = new Set([zoneOffsetMinutes(wall, timezone), zoneOffsetMinutes(wall - 86_400_000, timezone), zoneOffsetMinutes(wall + 86_400_000, timezone)])
  const valid = [...candidates].map(offset => wall - offset * 60_000)
    .filter(utc => utc + zoneOffsetMinutes(utc, timezone) * 60_000 === wall).sort((a, b) => a - b)
  const utc = valid[0]
  if (utc === undefined) return ''
  const offset = zoneOffsetMinutes(utc, timezone)
  const absolute = Math.abs(offset)
  return `${local}:00${offset < 0 ? '-' : '+'}${String(Math.floor(absolute / 60)).padStart(2, '0')}:${String(absolute % 60).padStart(2, '0')}`
}

/** Instante RFC3339 → "AAAA-MM-DDTHH:mm" no relógio do negócio. */
export function localInput(instant: string, timezone: string): string {
  if (!isInstant(instant) || !isTimezone(timezone)) return ''
  const utc = Date.parse(instant)
  const local = new Date(utc + zoneOffsetMinutes(utc, timezone) * 60_000).toISOString()
  return local.slice(0, 16)
}

/** Nome amigável do fuso, ex.: "horário de Brasília". */
export function zoneName(timezone: string) {
  try {
    const name = new Intl.DateTimeFormat('pt-BR', { timeZone: timezone, timeZoneName: 'longGeneric' })
      .formatToParts(new Date()).find(part => part.type === 'timeZoneName')?.value
    return name ? name.charAt(0).toLocaleLowerCase('pt-BR') + name.slice(1) : timezone
  } catch { return timezone }
}

/** Feriado ou folga do negócio inteiro: ninguém da equipe atende no período. */
export interface Closure { id: string; business_id: string; start: string; end: string; reason: string; version: number }
function closureGuard(businessId: string): Guard<Closure> {
  return (value): value is Closure => isRecord(value) && isID(value.id) && value.business_id === businessId &&
    isInstant(value.start) && isInstant(value.end) && Date.parse(value.start) < Date.parse(value.end) &&
    typeof value.reason === 'string' && isVersion(value.version)
}
export async function listClosures(businessId: string, signal: AbortSignal) {
  const guard = closureGuard(businessId)
  return (await request(`${base(businessId)}/closures`, (v): v is { items: Closure[] } => isRecord(v) &&
    Array.isArray(v.items) && v.items.every(item => guard(item)), { signal })).data.items
}
export async function createClosure(businessId: string, start: string, end: string, reason: string, csrfToken: string, signal: AbortSignal) {
  return (await request(`${base(businessId)}/closures`, closureGuard(businessId), {
    method: 'POST', body: { start, end, reason }, csrfToken, signal,
  })).data
}
export async function deleteClosure(businessId: string, closure: Closure, csrfToken: string, signal: AbortSignal) {
  await requestNoContent(`${base(businessId)}/closures/${checkedId(closure.id)}`, {
    method: 'DELETE', body: { expected_version: closure.version }, csrfToken, signal,
  })
}
