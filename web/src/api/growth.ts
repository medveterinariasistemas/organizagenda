import { ApiError, request, requestNoContent, type ApiPath } from './client'
import { isID, isInstant, isRecord, isVersion, type Guard } from './contracts'
import { isCount, isDate } from './crm'

// ---------- Cadastro self-service ----------

export type SignupKind = 'owner' | 'organizer'
export interface SignupInput {
  kind: SignupKind; name: string; login: string; password: string
  business_name: string; timezone: string; accept_terms: true
}
export interface SignupResult { account_id: string; business_id?: string }
const isSignupResult: Guard<SignupResult> = (v): v is SignupResult => isRecord(v) && isID(v.account_id) &&
  (v.business_id === undefined || isID(v.business_id))
/** Cria a conta (e o negócio, para a responsável) e já abre a sessão pelo cookie. */
export async function signup(input: SignupInput, signal: AbortSignal) {
  return (await request('/signup', isSignupResult, { method: 'POST', authentication: 'public', body: { ...input }, signal })).data
}

// ---------- Convites e contratação da organizadora ----------

export interface Person { id: string; name: string; login: string }
export type InvitationDirection = 'owner_invite' | 'organizer_offer'
export type InvitationStatus = 'pending' | 'accepted' | 'declined' | 'canceled' | 'countered'
export interface Invitation {
  id: string; direction: InvitationDirection; business_id: string | null; business_name: string | null
  owner: Person; organizer: Person; monthly_fee_cents: number; commission_bps: number; message: string
  status: InvitationStatus; created_at: string; responded_at: string | null; version: number; incoming: boolean
}
export interface InvitationInput {
  direction: InvitationDirection; business_id: string; counterpart_login: string
  monthly_fee_cents: number; commission_bps: number; message: string
}
export interface Terms { monthly_fee_cents?: number; commission_bps?: number; message?: string; business_id?: string; expected_version: number }
export type InvitationAction = 'accept' | 'decline' | 'counter' | 'cancel'
export interface ActiveOrganizer extends Person { monthly_fee_cents: number; commission_bps: number }

const isPerson: Guard<Person> = (v): v is Person => isRecord(v) && isID(v.id) && typeof v.name === 'string' && typeof v.login === 'string'
const isBps = (v: unknown): v is number => isCount(v) && v <= 10000
export const isInvitation: Guard<Invitation> = (v): v is Invitation => isRecord(v) && isID(v.id) &&
  (v.direction === 'owner_invite' || v.direction === 'organizer_offer') &&
  (v.business_id === null || isID(v.business_id)) && (v.business_name === null || typeof v.business_name === 'string') &&
  isPerson(v.owner) && isPerson(v.organizer) && isCount(v.monthly_fee_cents) && isBps(v.commission_bps) &&
  typeof v.message === 'string' && ['pending', 'accepted', 'declined', 'canceled', 'countered'].includes(v.status as string) &&
  isInstant(v.created_at) && (v.responded_at === null || isInstant(v.responded_at)) && isVersion(v.version) &&
  typeof v.incoming === 'boolean'
const isActiveOrganizer: Guard<ActiveOrganizer> = (v): v is ActiveOrganizer => isPerson(v) && isRecord(v) &&
  isCount(v.monthly_fee_cents) && isBps(v.commission_bps)

export async function listInvitations(signal: AbortSignal) {
  return (await request('/invitations', (v): v is { items: Invitation[] } => isRecord(v) && Array.isArray(v.items) &&
    v.items.every(isInvitation), { signal })).data.items
}
export async function createInvitation(input: InvitationInput, csrf: string, signal: AbortSignal) {
  return (await request('/invitations', isInvitation, { method: 'POST', csrfToken: csrf, body: { ...input }, signal })).data
}
export async function respondInvitation(id: string, action: InvitationAction, terms: Terms, csrf: string, signal: AbortSignal) {
  if (!isID(id)) throw new ApiError('protocol', 'Convite inválido.')
  return (await request(`/invitations/${id}/${action}`, isInvitation, { method: 'POST', csrfToken: csrf, body: { ...terms }, signal })).data
}

function businessPath(bid: string, suffix: string): ApiPath {
  if (!isID(bid)) throw new ApiError('protocol', 'Negócio inválido.')
  return `/businesses/${bid}/${suffix}`
}
export async function listOrganizers(bid: string, signal: AbortSignal) {
  return (await request(businessPath(bid, 'organizers'), (v): v is { items: ActiveOrganizer[] } => isRecord(v) &&
    Array.isArray(v.items) && v.items.every(isActiveOrganizer), { signal })).data.items
}
export async function endOrganizer(bid: string, accountId: string, csrf: string, signal: AbortSignal) {
  if (!isID(accountId)) throw new ApiError('protocol', 'Organizadora inválida.')
  await requestNoContent(businessPath(bid, `organizers/${accountId}`), { method: 'DELETE', csrfToken: csrf, signal })
}

// ---------- Lista de espera ----------

export interface WaitlistEntry {
  id: string; client_id: string; client_name: string; client_phone: string; service_id: string; service_name: string
  professional_id: string | null; professional_name: string | null; earliest_date: string; latest_date: string
  note: string; status: 'waiting' | 'booked' | 'removed'; created_at: string; version: number
}
export interface WaitlistOffer { token: string; entry_id: string; client_name: string; client_phone: string }
export interface WaitlistOpening {
  id: string; professional_id: string; professional_name: string; service_id: string; service_name: string
  start: string; end: string; status: 'open' | 'filled' | 'closed'
  /** Nome da cliente da lista que ficou com a vaga. */
  filled_by: string | null; created_at: string
  offers: WaitlistOffer[]
}
export interface Waitlist { entries: WaitlistEntry[]; openings: WaitlistOpening[] }
export interface WaitlistInput {
  client_id: string; service_id: string; professional_id: string; earliest_date: string; latest_date: string; note: string
}
const validToken = (v: unknown): v is string => typeof v === 'string' && /^[a-z0-9]{24}$/.test(v)
const isEntry: Guard<WaitlistEntry> = (v): v is WaitlistEntry => isRecord(v) &&
  isID(v.id) && isID(v.client_id) && isID(v.service_id) &&
  ['client_name', 'client_phone', 'service_name', 'note'].every(k => typeof v[k] === 'string') &&
  (v.professional_id === null || isID(v.professional_id)) &&
  (v.professional_name === null || typeof v.professional_name === 'string') &&
  typeof v.earliest_date === 'string' && isDate(v.earliest_date) && typeof v.latest_date === 'string' && isDate(v.latest_date) &&
  (v.status === 'waiting' || v.status === 'booked' || v.status === 'removed') && isInstant(v.created_at) && isVersion(v.version)
const isOffer: Guard<WaitlistOffer> = (v): v is WaitlistOffer => isRecord(v) && validToken(v.token) && isID(v.entry_id) &&
  typeof v.client_name === 'string' && typeof v.client_phone === 'string'
const isOpening: Guard<WaitlistOpening> = (v): v is WaitlistOpening => isRecord(v) && isID(v.id) &&
  isID(v.professional_id) && isID(v.service_id) && typeof v.professional_name === 'string' && typeof v.service_name === 'string' &&
  isInstant(v.start) && isInstant(v.end) && (v.status === 'open' || v.status === 'filled' || v.status === 'closed') &&
  (v.filled_by === null || typeof v.filled_by === 'string') && isInstant(v.created_at) && Array.isArray(v.offers) && v.offers.every(isOffer)
export const isWaitlist: Guard<Waitlist> = (v): v is Waitlist => isRecord(v) &&
  Array.isArray(v.entries) && v.entries.every(isEntry) && Array.isArray(v.openings) && v.openings.every(isOpening)

export async function getWaitlist(bid: string, signal: AbortSignal) {
  return (await request(businessPath(bid, 'waitlist'), isWaitlist, { signal })).data
}
export async function addToWaitlist(bid: string, input: WaitlistInput, csrf: string, signal: AbortSignal) {
  return (await request(businessPath(bid, 'waitlist'), isEntry, { method: 'POST', csrfToken: csrf, body: { ...input }, signal })).data
}
export async function removeFromWaitlist(bid: string, entry: WaitlistEntry, csrf: string, signal: AbortSignal) {
  await requestNoContent(businessPath(bid, `waitlist/${entry.id}`), {
    method: 'DELETE', csrfToken: csrf, body: { expected_version: entry.version }, signal,
  })
}

export interface WaitlistClaim {
  business_name: string; timezone: string; service_name: string; professional_name: string; client_first_name: string
  start: string; end: string; state: 'open' | 'taken' | 'expired' | 'booked'; manage_token: string | null
}
const isClaim: Guard<WaitlistClaim> = (v): v is WaitlistClaim => isRecord(v) &&
  ['business_name', 'timezone', 'service_name', 'professional_name', 'client_first_name'].every(k => typeof v[k] === 'string') &&
  isInstant(v.start) && isInstant(v.end) && ['open', 'taken', 'expired', 'booked'].includes(v.state as string) &&
  (v.manage_token === null || validToken(v.manage_token))
export function waitlistUrl(token: string) { return `${window.location.origin}/vaga/${token}` }
export async function getWaitlistClaim(token: string, signal: AbortSignal) {
  if (!validToken(token)) throw new ApiError('http', 'Link inválido.', 404)
  return (await request(`/public/waitlist/${token}`, isClaim, { signal })).data
}
export async function claimWaitlist(token: string, signal: AbortSignal) {
  if (!validToken(token)) throw new ApiError('http', 'Link inválido.', 404)
  return (await request(`/public/waitlist/${token}/claim`, isClaim, { method: 'POST', authentication: 'public', body: {}, signal })).data
}

// ---------- Financeiro ----------

export interface FinanceDay {
  date: string; completed: number; revenue_cents: number; expected_cents: number; deposits_cents: number; no_show: number; canceled: number
}
export interface FinanceGroup { id: string; name: string; completed: number; revenue_cents: number }
export interface FinanceDeposit { appointment_id: string; client_name: string; service_name: string; start: string; paid_at: string; amount_cents: number }
export interface Finance {
  month: string; timezone: string; days: FinanceDay[]; totals: FinanceDay; ticket_cents: number; unpriced: number
  pending_deposit_cents: number; months: Array<{ month: string; completed: number; revenue_cents: number }>
  services: FinanceGroup[]; professionals: FinanceGroup[]; deposits: FinanceDeposit[]
}
const dayKeys = ['completed', 'revenue_cents', 'expected_cents', 'deposits_cents', 'no_show', 'canceled'] as const
const isDay: Guard<FinanceDay> = (v): v is FinanceDay => isRecord(v) && typeof v.date === 'string' && dayKeys.every(k => isCount(v[k]))
const isGroup: Guard<FinanceGroup> = (v): v is FinanceGroup => isRecord(v) && isID(v.id) && typeof v.name === 'string' &&
  isCount(v.completed) && isCount(v.revenue_cents)
const isDeposit: Guard<FinanceDeposit> = (v): v is FinanceDeposit => isRecord(v) && isID(v.appointment_id) &&
  typeof v.client_name === 'string' && typeof v.service_name === 'string' && isInstant(v.start) && isInstant(v.paid_at) && isCount(v.amount_cents)
export const isFinance: Guard<Finance> = (v): v is Finance => isRecord(v) && typeof v.month === 'string' && /^\d{4}-\d{2}$/.test(v.month) &&
  typeof v.timezone === 'string' && Array.isArray(v.days) && v.days.every(isDay) && isDay(v.totals) &&
  isCount(v.ticket_cents) && isCount(v.unpriced) && isCount(v.pending_deposit_cents) &&
  Array.isArray(v.months) && v.months.every(m => isRecord(m) && typeof m.month === 'string' && isCount(m.completed) && isCount(m.revenue_cents)) &&
  Array.isArray(v.services) && v.services.every(isGroup) && Array.isArray(v.professionals) && v.professionals.every(isGroup) &&
  Array.isArray(v.deposits) && v.deposits.every(isDeposit)

export async function getFinance(bid: string, month: string, signal: AbortSignal) {
  return (await request(businessPath(bid, 'finance'), (v): v is Finance => isFinance(v) && v.month === month,
    { signal, query: new URLSearchParams({ month }) })).data
}
/** Baixa a planilha do mês (CSV que abre direto no Excel e no Planilhas Google). */
export async function downloadFinance(bid: string, month: string, signal: AbortSignal) {
  const url = new URL(`/api/v1${businessPath(bid, 'finance/export')}`, window.location.origin)
  url.search = new URLSearchParams({ month }).toString()
  let response: Response
  try {
    response = await fetch(url, { credentials: 'same-origin', mode: 'same-origin', redirect: 'error', cache: 'no-store', signal })
  } catch (cause) {
    if (signal.aborted) throw cause
    throw new ApiError('network', 'Não foi possível baixar a planilha. Verifique sua conexão.', undefined, undefined, undefined, { cause })
  }
  if (!response.ok || !response.headers.get('Content-Type')?.startsWith('text/csv')) {
    throw new ApiError('http', 'Não foi possível gerar a planilha.', response.status, response.headers.get('X-Request-ID') ?? undefined)
  }
  const blob = await response.blob()
  const link = document.createElement('a')
  link.href = URL.createObjectURL(blob)
  link.download = `financeiro-${month}.csv`
  document.body.append(link)
  link.click()
  link.remove()
  window.setTimeout(() => URL.revokeObjectURL(link.href), 1000)
}
