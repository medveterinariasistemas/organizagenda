import { request, type ApiPath } from './client'
import { isID, isInstant, isRecord, isVersion, type Guard } from './contracts'
import { isClient, type Client } from './clients'
import { isWorkspace, type Workspace } from './identity'
import { isCount, isDate } from './crm'

// Funil de prospecção, resultado da organizadora e mensalidade/comissão.

export type LeadStage = 'contact' | 'interested' | 'booked' | 'lost'
export type LeadSource = 'instagram' | 'whatsapp' | 'referral' | 'google' | 'walk_in' | 'other'
export const leadStages: LeadStage[] = ['contact', 'interested', 'booked', 'lost']
export const stageLabels: Record<LeadStage, string> = { contact: 'Contato', interested: 'Interessado', booked: 'Agendou', lost: 'Perdido' }
export const sourceLabels: Record<LeadSource, string> = {
  instagram: 'Instagram', whatsapp: 'WhatsApp', referral: 'Indicação', google: 'Google', walk_in: 'Passou na porta', other: 'Outro',
}

export interface Lead {
  id: string; business_id: string; name: string; phone?: string; source: LeadSource; stage: LeadStage
  next_step: string; next_step_on: string | null; notes: string; lost_reason: string; client_id: string | null
  created_by: string; created_by_name: string; created_at: string; updated_at: string; converted_at: string | null; version: number
}
export interface LeadColumn { stage: LeadStage; total: number; items: Lead[] }
export interface LeadBoard { columns: LeadColumn[] }
export interface LeadConversion { lead: Lead; client: Client; client_created: boolean }

export interface Terms { monthly_fee_cents: number; commission_bps: number; version: number }
export interface Metrics {
  created: number; created_completed: number; created_canceled: number; reactivations: number
  leads_created: number; leads_converted: number; revenue_cents: number; expected_cents: number; unpriced: number
  commission_cents: number; fee_due_cents: number; business_revenue_cents: number
}
export interface OrganizerResult { account_id: string; account_name: string; terms: Terms; metrics: Metrics }
export interface OrganizerResults { month: string; timezone: string; can_edit_terms: boolean; items: OrganizerResult[]; generated_at: string }
export interface BusinessResult extends Workspace { terms: Terms; metrics: Metrics }
export interface MyResults { month: string; items: BusinessResult[]; totals: Metrics }

const isStage = (v: unknown): v is LeadStage => typeof v === 'string' && (leadStages as string[]).includes(v)
const isSource = (v: unknown): v is LeadSource => typeof v === 'string' && v in sourceLabels
export const isLead: Guard<Lead> = (v): v is Lead => isRecord(v) && isID(v.id) && isID(v.business_id) &&
  typeof v.name === 'string' && v.name.trim().length > 0 &&
  (v.phone === undefined || (typeof v.phone === 'string' && /^\+[1-9][0-9]{1,14}$/.test(v.phone))) &&
  isSource(v.source) && isStage(v.stage) && typeof v.next_step === 'string' &&
  (v.next_step_on === null || (typeof v.next_step_on === 'string' && isDate(v.next_step_on))) &&
  typeof v.notes === 'string' && typeof v.lost_reason === 'string' && (v.client_id === null || isID(v.client_id)) &&
  isID(v.created_by) && typeof v.created_by_name === 'string' && isInstant(v.created_at) && isInstant(v.updated_at) &&
  (v.converted_at === null || isInstant(v.converted_at)) && isVersion(v.version) &&
  (v.stage !== 'booked' || (v.client_id !== null && v.converted_at !== null))
const isLeadBoard = (businessId: string): Guard<LeadBoard> => (v): v is LeadBoard => isRecord(v) && Array.isArray(v.columns) &&
  v.columns.length === 4 && v.columns.every((column, index) => isRecord(column) && column.stage === leadStages[index] &&
    isCount(column.total) && Array.isArray(column.items) && column.items.length <= column.total &&
    column.items.every(item => isLead(item) && item.business_id === businessId && item.stage === column.stage))

const metricKeys: Array<keyof Metrics> = ['created', 'created_completed', 'created_canceled', 'reactivations', 'leads_created',
  'leads_converted', 'revenue_cents', 'expected_cents', 'unpriced', 'commission_cents', 'fee_due_cents', 'business_revenue_cents']
export const isMetrics: Guard<Metrics> = (v): v is Metrics => isRecord(v) && metricKeys.every(key => isCount(v[key]))
export const isTerms: Guard<Terms> = (v): v is Terms => isRecord(v) && isCount(v.monthly_fee_cents) &&
  isCount(v.commission_bps) && Number(v.commission_bps) <= 10000 && isCount(v.version)
export const isMonth = (v: unknown): v is string => typeof v === 'string' && /^\d{4}-(0[1-9]|1[0-2])$/.test(v)
const isOrganizerResults = (month: string): Guard<OrganizerResults> => (v): v is OrganizerResults => isRecord(v) &&
  v.month === month && typeof v.timezone === 'string' && typeof v.can_edit_terms === 'boolean' && isInstant(v.generated_at) &&
  Array.isArray(v.items) && v.items.every(item => isRecord(item) && isID(item.account_id) && typeof item.account_name === 'string' &&
    isTerms(item.terms) && isMetrics(item.metrics))
const isMyResults = (month: string): Guard<MyResults> => (v): v is MyResults => isRecord(v) && v.month === month &&
  isMetrics(v.totals) && Array.isArray(v.items) &&
  v.items.every(item => isWorkspace(item) && isRecord(item) && isTerms(item.terms) && isMetrics(item.metrics))

function leadsPath(businessId: string, leadId?: string, suffix = ''): ApiPath {
  if (!isID(businessId) || (leadId !== undefined && !isID(leadId))) throw new Error('Lead ou negócio inválido.')
  return `/businesses/${businessId}/leads${leadId ? `/${leadId}` : ''}${suffix}`
}

export async function listLeads(businessId: string, search: string, signal: AbortSignal) {
  const query = new URLSearchParams()
  if (search.trim()) query.set('q', search.trim())
  return (await request(leadsPath(businessId), isLeadBoard(businessId), { query, signal })).data
}

export interface LeadFields {
  name: string; phone: string; source: LeadSource; next_step: string; next_step_on: string; notes: string
}
export async function createLead(businessId: string, input: LeadFields & { stage: 'contact' | 'interested' }, csrf: string, signal: AbortSignal) {
  const body: Record<string, string> = { name: input.name, source: input.source, stage: input.stage }
  for (const key of ['phone', 'next_step', 'next_step_on', 'notes'] as const) if (input[key]) body[key] = input[key]
  return (await request(leadsPath(businessId), (v): v is Lead => isLead(v) && v.business_id === businessId,
    { method: 'POST', body, csrfToken: csrf, signal })).data
}
export type LeadChanges = Partial<LeadFields & { stage: Exclude<LeadStage, 'booked'>; lost_reason: string }>
export async function updateLead(businessId: string, lead: Lead, changes: LeadChanges, csrf: string, signal: AbortSignal) {
  return (await request(leadsPath(businessId, lead.id), (v): v is Lead => isLead(v) && v.id === lead.id && v.business_id === businessId,
    { method: 'PATCH', body: { ...changes, expected_version: lead.version }, csrfToken: csrf, signal })).data
}
export async function convertLead(businessId: string, lead: Lead, csrf: string, signal: AbortSignal) {
  return (await request(leadsPath(businessId, lead.id, '/convert'), (v): v is LeadConversion => isRecord(v) &&
    isLead(v.lead) && v.lead.id === lead.id && v.lead.stage === 'booked' && isClient(v.client) && v.client.business_id === businessId &&
    v.lead.client_id === v.client.id && typeof v.client_created === 'boolean',
  { method: 'POST', body: { expected_version: lead.version }, csrfToken: csrf, signal })).data
}

export async function getOrganizerResults(businessId: string, month: string, signal: AbortSignal) {
  if (!isID(businessId) || !isMonth(month)) throw new Error('Negócio ou mês inválido.')
  return (await request(`/businesses/${businessId}/organizer-results`, isOrganizerResults(month),
    { query: new URLSearchParams({ month }), signal })).data
}
export async function setOrganizerTerms(businessId: string, accountId: string, terms: { monthly_fee_cents: number; commission_bps: number },
  version: number, csrf: string, signal: AbortSignal) {
  if (!isID(businessId) || !isID(accountId)) throw new Error('Negócio ou organizadora inválida.')
  return (await request(`/businesses/${businessId}/organizer-terms/${accountId}`, isTerms,
    { method: 'PUT', body: { ...terms, expected_version: version }, csrfToken: csrf, signal })).data
}
export async function getMyResults(month: string, signal: AbortSignal) {
  if (!isMonth(month)) throw new Error('Mês inválido.')
  return (await request('/my-results', isMyResults(month), { query: new URLSearchParams({ month }), signal })).data
}

/** "2026-11" do instante atual no fuso informado. */
export function currentMonth(timezone?: string, now = new Date()) {
  const parts = new Intl.DateTimeFormat('en-CA', { year: 'numeric', month: '2-digit', ...(timezone ? { timeZone: timezone } : {}) }).formatToParts(now)
  return `${parts.find(p => p.type === 'year')?.value}-${parts.find(p => p.type === 'month')?.value}`
}
export function shiftMonth(month: string, delta: number) {
  const [year, value] = month.split('-').map(Number) as [number, number]
  const index = year * 12 + (value - 1) + delta
  return `${Math.floor(index / 12)}-${String(index % 12 + 1).padStart(2, '0')}`
}
const monthFormatter = new Intl.DateTimeFormat('pt-BR', { month: 'long', year: 'numeric', timeZone: 'UTC' })
export function monthLabel(month: string) {
  const text = monthFormatter.format(new Date(`${month}-01T12:00:00Z`))
  return text.replace(/^./, letter => letter.toLocaleUpperCase('pt-BR'))
}
/** 1250 → "12,5%". */
export function percentText(bps: number) {
  return `${(bps / 100).toLocaleString('pt-BR', { maximumFractionDigits: 2 })}%`
}
/** "12,5" → 1250; aceita até duas casas, de 0 a 100. */
export function parsePercent(text: string): number | null {
  const clean = text.trim().replace('%', '').replace(',', '.').trim()
  if (!/^\d{1,3}(?:\.\d{1,2})?$/.test(clean)) return null
  const value = Math.round(Number(clean) * 100)
  return value <= 10000 ? value : null
}

export interface ReportAppointment {
  id: string; start: string; client_name: string; service_name: string; professional_name: string
  status: 'scheduled' | 'confirmed' | 'canceled' | 'completed' | 'no_show'; price_cents: number | null; reason: 'created' | 'reactivation'
}
export interface OrganizerReport {
  month: string; timezone: string; can_edit_terms: boolean; generated_at: string; business_name: string
  organizer: OrganizerResult; appointments: ReportAppointment[]
}
const isReport = (month: string, accountId: string): Guard<OrganizerReport> => (v): v is OrganizerReport => isRecord(v) &&
  v.month === month && typeof v.timezone === 'string' && typeof v.business_name === 'string' && isInstant(v.generated_at) &&
  isRecord(v.organizer) && v.organizer.account_id === accountId && typeof v.organizer.account_name === 'string' &&
  isTerms(v.organizer.terms) && isMetrics(v.organizer.metrics) && Array.isArray(v.appointments) &&
  v.appointments.every(item => isRecord(item) && isID(item.id) && isInstant(item.start) &&
    ['client_name', 'service_name', 'professional_name', 'status'].every(key => typeof item[key] === 'string') &&
    (item.price_cents === null || isCount(item.price_cents)) && (item.reason === 'created' || item.reason === 'reactivation'))
/** Relatório mensal de uma organizadora (para imprimir ou salvar em PDF). */
export async function getOrganizerReport(businessId: string, accountId: string, month: string, signal: AbortSignal) {
  if (!isID(businessId) || !isID(accountId) || !isMonth(month)) throw new Error('Relatório inválido.')
  return (await request(`/businesses/${businessId}/organizer-results/${accountId}/report`, isReport(month, accountId),
    { query: new URLSearchParams({ month }), signal })).data
}

export interface ProfessionalTotals { completed: number; no_show: number; revenue_cents: number; unpriced: number; commission_cents: number }
export interface ProfessionalResult extends ProfessionalTotals {
  professional_id: string; name: string; active: boolean; commission_bps: number; version: number
}
export interface ProfessionalResults { month: string; items: ProfessionalResult[]; totals: ProfessionalTotals }
const totalKeys: Array<keyof ProfessionalTotals> = ['completed', 'no_show', 'revenue_cents', 'unpriced', 'commission_cents']
const isTotals = (v: unknown): v is ProfessionalTotals => isRecord(v) && totalKeys.every(key => isCount(v[key]))
/** Somente a responsável: atendimentos, receita e comissão de cada profissional no mês. */
export async function getProfessionalResults(businessId: string, month: string, signal: AbortSignal) {
  if (!isID(businessId) || !isMonth(month)) throw new Error('Negócio ou mês inválido.')
  const guard: Guard<ProfessionalResults> = (v): v is ProfessionalResults => isRecord(v) && v.month === month && isTotals(v.totals) &&
    Array.isArray(v.items) && v.items.every(item => isTotals(item) && isRecord(item) && isID(item.professional_id) &&
      typeof item.name === 'string' && typeof item.active === 'boolean' && isCount(item.commission_bps) && isVersion(item.version))
  return (await request(`/businesses/${businessId}/professional-results`, guard, { query: new URLSearchParams({ month }), signal })).data
}
