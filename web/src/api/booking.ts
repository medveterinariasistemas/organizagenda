import { request, type ApiPath } from './client'
import { isID, isInstant, isRecord, type Guard } from './contracts'
import { isAvailableIntervals, isTimezone, type AvailableIntervals } from './availability'
import { isDuration } from './catalog'

// Link público de agendamento (sem login) e sua configuração pela equipe.

/** cutoff_hours: até quantas horas antes a cliente pode remarcar ou cancelar pelo link pessoal. */
/** contact_phone: WhatsApp do negócio (E.164) mostrado às clientes; vazio = não mostrar. */
export interface BookingLink { enabled: boolean; slug?: string; cutoff_hours?: number; contact_phone?: string }
const isContact = (v: unknown) => v === undefined || (typeof v === 'string' && (v === '' || /^\+[1-9][0-9]{7,14}$/.test(v)))
const isCutoff = (v: unknown): v is number => typeof v === 'number' && Number.isInteger(v) && v >= 0 && v <= 168
export const isBookingLink: Guard<BookingLink> = (v): v is BookingLink => isRecord(v) && typeof v.enabled === 'boolean' &&
  (v.slug === undefined || (typeof v.slug === 'string' && /^[a-z0-9]{10,32}$/.test(v.slug))) && (!v.enabled || v.slug !== undefined) &&
  (v.cutoff_hours === undefined || isCutoff(v.cutoff_hours)) && isContact(v.contact_phone)

export interface PublicService { id: string; name: string; duration_minutes: number; price_cents: number | null; deposit_cents: number | null }
export interface PublicBusiness {
  name: string; timezone: string; lead_minutes: number; horizon_days: number
  services: PublicService[]; professionals: PublicProfessional[]; contact_phone?: string
}
/** weekdays: dias da semana padrão com expediente (0 = domingo, relógio do negócio). */
export interface PublicProfessional { id: string; name: string; weekdays: number[]; service_ids?: string[] }
export interface PublicBooking {
  id: string; business_name: string; timezone: string; service_name: string; professional_name: string
  start: string; end: string; status: 'scheduled'; price_cents: number | null; deposit_cents: number | null
  /** Link pessoal da cliente (/reserva/{token}) para remarcar ou cancelar. */
  manage_token?: string; cutoff_hours?: number; contact_phone?: string
}
export type ClientAction = 'rescheduled' | 'canceled'
export interface ClientAppointment {
  business_name: string; timezone: string; service_name: string; professional_name: string; client_name: string
  start: string; end: string; status: 'scheduled' | 'confirmed' | 'canceled' | 'completed' | 'no_show'
  price_cents: number | null; deposit_cents: number | null
  cutoff_hours: number; deadline: string; can_change: boolean; client_action: ClientAction | null; contact_phone?: string
}

const nullableCents = (v: unknown) => v === null || (typeof v === 'number' && Number.isInteger(v) && v >= 0)
export const isPublicBusiness: Guard<PublicBusiness> = (v): v is PublicBusiness => isRecord(v) &&
  typeof v.name === 'string' && isTimezone(v.timezone) && typeof v.lead_minutes === 'number' && typeof v.horizon_days === 'number' &&
  Array.isArray(v.services) && v.services.every(s => isRecord(s) && isID(s.id) && typeof s.name === 'string' &&
    isDuration(s.duration_minutes) && nullableCents(s.price_cents) && nullableCents(s.deposit_cents)) &&
  Array.isArray(v.professionals) && v.professionals.every(p => isRecord(p) && isID(p.id) && typeof p.name === 'string' &&
    Array.isArray(p.weekdays) && p.weekdays.length > 0 && p.weekdays.every(day => Number.isInteger(day) && day >= 0 && day <= 6) &&
    (p.service_ids === undefined || (Array.isArray(p.service_ids) && p.service_ids.every(id => isID(id))))) && isContact(v.contact_phone)
export const isPublicBooking: Guard<PublicBooking> = (v): v is PublicBooking => isRecord(v) && isID(v.id) &&
  ['business_name', 'service_name', 'professional_name'].every(k => typeof v[k] === 'string') && isTimezone(v.timezone) &&
  isInstant(v.start) && isInstant(v.end) && v.status === 'scheduled' && nullableCents(v.price_cents) && nullableCents(v.deposit_cents) &&
  (v.manage_token === undefined || (typeof v.manage_token === 'string' && validManageToken(v.manage_token))) &&
  (v.cutoff_hours === undefined || isCutoff(v.cutoff_hours)) && isContact(v.contact_phone)
export const isClientAppointment: Guard<ClientAppointment> = (v): v is ClientAppointment => isRecord(v) &&
  ['business_name', 'service_name', 'professional_name', 'client_name'].every(k => typeof v[k] === 'string') && isTimezone(v.timezone) &&
  isInstant(v.start) && isInstant(v.end) && typeof v.status === 'string' &&
  ['scheduled', 'confirmed', 'canceled', 'completed', 'no_show'].includes(v.status) &&
  nullableCents(v.price_cents) && nullableCents(v.deposit_cents) && isCutoff(v.cutoff_hours) && isInstant(v.deadline) &&
  typeof v.can_change === 'boolean' && (v.client_action === null || v.client_action === 'rescheduled' || v.client_action === 'canceled') &&
  isContact(v.contact_phone)

export const validSlug = (slug: string) => /^[a-z0-9]{10,32}$/.test(slug)
export function validManageToken(token: string) { return /^[a-z0-9]{24}$/.test(token) }
function clientPath(token: string, suffix = ''): ApiPath {
  if (!validManageToken(token)) throw new Error('Link inválido.')
  return `/public/appointments/${token}${suffix}`
}
/** Endereço completo do link pessoal, para enviar à cliente. */
export function manageUrl(token: string) { return `${window.location.origin}/reserva/${token}` }
function publicPath(slug: string, suffix = ''): ApiPath {
  if (!validSlug(slug)) throw new Error('Link inválido.')
  return `/public/booking/${slug}${suffix}`
}
function linkPath(businessId: string): ApiPath {
  if (!isID(businessId)) throw new Error('Negócio inválido.')
  return `/businesses/${businessId}/booking-link`
}

export async function getBookingLink(businessId: string, signal: AbortSignal) {
  return (await request(linkPath(businessId), isBookingLink, { signal })).data
}
export async function setBookingLink(businessId: string, enabled: boolean, regenerate: boolean, csrfToken: string, signal: AbortSignal, cutoffHours?: number, contactPhone?: string) {
  return (await request(linkPath(businessId), isBookingLink, {
    method: 'PUT', body: { enabled, regenerate, ...(cutoffHours === undefined ? {} : { cutoff_hours: cutoffHours }),
      ...(contactPhone === undefined ? {} : { contact_phone: contactPhone }) }, csrfToken, signal,
  })).data
}
export async function getPublicBusiness(slug: string, signal: AbortSignal) {
  return (await request(publicPath(slug), isPublicBusiness, { signal })).data
}
export async function getPublicAvailability(slug: string, serviceId: string, professionalId: string, date: string, signal: AbortSignal) {
  const query = new URLSearchParams({ date, professional_id: professionalId, service_id: serviceId })
  return (await request(publicPath(slug, '/availability'), (v): v is AvailableIntervals => isAvailableIntervals(v) &&
    v.service_id === serviceId && v.professional_id === professionalId && v.date === date, { query, signal })).data
}
export async function createPublicBooking(slug: string, input: { service_id: string; professional_id: string; start: string; name: string; phone: string }, signal: AbortSignal) {
  return (await request(publicPath(slug, '/requests'), isPublicBooking, { method: 'POST', authentication: 'public', body: input, signal })).data
}

/** Horários oferecidos ao público: a cada 15 minutos dentro dos intervalos livres. */
export function publicSlots(intervals: AvailableIntervals['intervals'], step = 15) {
  const slots: string[] = []
  const stepMs = step * 60_000
  for (const interval of intervals) {
    const first = Math.ceil(Date.parse(interval.start) / stepMs) * stepMs
    for (let time = first; time <= Date.parse(interval.latest_start); time += stepMs) slots.push(new Date(time).toISOString())
  }
  return [...new Set(slots)].sort()
}

export async function getClientAppointment(token: string, signal: AbortSignal) {
  return (await request(clientPath(token), isClientAppointment, { signal })).data
}
export async function getClientAvailability(token: string, date: string, signal: AbortSignal) {
  return (await request(clientPath(token, '/availability'), (v): v is AvailableIntervals => isAvailableIntervals(v) && v.date === date,
    { query: new URLSearchParams({ date }), signal })).data
}
export async function cancelClientAppointment(token: string, signal: AbortSignal) {
  return (await request(clientPath(token, '/cancel'), isClientAppointment, { method: 'POST', authentication: 'public', body: {}, signal })).data
}
export async function rescheduleClientAppointment(token: string, start: string, signal: AbortSignal) {
  return (await request(clientPath(token, '/reschedule'), isClientAppointment, { method: 'POST', authentication: 'public', body: { start }, signal })).data
}
