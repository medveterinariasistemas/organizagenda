import { request, requestNoContent, type ApiPath } from './client'
import { isID, isPage, isRecord, isVersion, type Guard } from './contracts'
import { isAccount, isBusiness, type Account, type Business } from './identity'

export interface Membership {
  id: string
  business_id: string
  account_id: string
  role: 'owner' | 'organizer'
  active: boolean
  version: number
}

export interface InitialCredential {
  account: Account
  initial_password: string
  /** "email": com o Supabase, a pessoa recebe convite ou link de nova senha por e-mail. */
  delivery?: 'password' | 'email'
  email_sent?: boolean
}

export const isMembership: Guard<Membership> = (value): value is Membership =>
  isRecord(value) && isID(value.id) && isID(value.business_id) && isID(value.account_id) &&
  (value.role === 'owner' || value.role === 'organizer') && typeof value.active === 'boolean' &&
  isVersion(value.version)

export const isInitialCredential: Guard<InitialCredential> = (value): value is InitialCredential =>
  isRecord(value) && isAccount(value.account) && typeof value.initial_password === 'string' && (
    value.delivery === 'email'
      ? typeof value.email_sent === 'boolean'
      : (value.delivery === undefined || value.delivery === 'password') && value.initial_password.trim().length > 0)

// Project safe fields before returning data to the query cache.
const safeAccount = ({ id, name, login, active, administrator, password_change_required, version }: Account): Account =>
  ({ id, name, login, active, administrator, password_change_required, version })
const safeBusiness = ({ id, name, timezone, active, version }: Business): Business =>
  ({ id, name, timezone, active, version })
const safeMembership = ({ id, business_id, account_id, role, active, version }: Membership): Membership =>
  ({ id, business_id, account_id, role, active, version })

async function page<T>(path: ApiPath, guard: Guard<T>, safe: (value: T) => T, cursor: string | undefined, signal: AbortSignal) {
  const query = new URLSearchParams({ limit: '25' })
  if (cursor) query.set('cursor', cursor)
  const { data } = await request(path, isPage(guard), { query, signal })
  return { items: data.items.map(safe), ...(data.next_cursor ? { next_cursor: data.next_cursor } : {}) }
}

export const listAccounts = (cursor: string | undefined, signal: AbortSignal) =>
  page('/admin/accounts', isAccount, safeAccount, cursor, signal)
export const listAdminBusinesses = (cursor: string | undefined, signal: AbortSignal) =>
  page('/admin/businesses', isBusiness, safeBusiness, cursor, signal)
export const listMemberships = (cursor: string | undefined, signal: AbortSignal) =>
  page('/admin/memberships', isMembership, safeMembership, cursor, signal)

export async function provisionAccount(input: { name: string; login: string; administrator: boolean }, csrfToken: string, signal: AbortSignal) {
  return (await request('/admin/accounts', isInitialCredential, { method: 'POST', body: input, csrfToken, signal })).data
}

export async function resetAccount(account: Account, csrfToken: string, signal: AbortSignal) {
  return (await request(`/admin/accounts/${account.id}/reset-password`, isInitialCredential, {
    method: 'POST', body: { expected_version: account.version }, csrfToken, signal,
  })).data
}

export async function createBusiness(name: string, timezone: string, csrfToken: string, signal: AbortSignal) {
  await request('/admin/businesses', isBusiness, { method: 'POST', body: { name, timezone }, csrfToken, signal })
}

export async function deactivate(kind: 'accounts' | 'businesses', item: Account | Business, csrfToken: string, signal: AbortSignal) {
  const guard: Guard<Account | Business> = kind === 'accounts' ? isAccount : isBusiness
  await request(`/admin/${kind}/${item.id}`, guard, {
    method: 'PATCH', body: { active: false, expected_version: item.version }, csrfToken, signal,
  })
}

export async function assign(input: { business_id: string; account_id: string; role: Membership['role'] }, csrfToken: string, signal: AbortSignal) {
  await request('/admin/memberships', isMembership, { method: 'POST', body: input, csrfToken, signal })
}

export async function removeMembership(item: Membership, csrfToken: string, signal: AbortSignal) {
  await requestNoContent(`/admin/memberships/${item.id}`, {
    method: 'DELETE', body: { expected_version: item.version }, csrfToken, signal,
  })
}
