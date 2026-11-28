import { isID, isInstant, isPage, isRecord, isVersion, type Guard } from './contracts'
import { ApiError, request, requestNoContent } from './client'

export interface Account {
  id: string
  name: string
  login: string
  active: boolean
  administrator: boolean
  password_change_required: boolean
  version: number
}

export interface Session {
  id: string
  account: Account
  expires_at: string
  csrf_token: string
}

export interface Business {
  id: string
  name: string
  timezone: string
  active: boolean
  version: number
}

export interface Workspace extends Business {
  roles: Array<'owner' | 'organizer'>
}

export const isWorkspace: Guard<Workspace> = (value): value is Workspace =>
  isBusiness(value) && isRecord(value) && Array.isArray(value.roles) && value.roles.length > 0 &&
  value.roles.every(role => role === 'owner' || role === 'organizer') && new Set(value.roles).size === value.roles.length

export const isAccount: Guard<Account> = (value): value is Account =>
  isRecord(value) && isID(value.id) && typeof value.name === 'string' &&
  typeof value.login === 'string' && typeof value.active === 'boolean' &&
  typeof value.administrator === 'boolean' && typeof value.password_change_required === 'boolean' &&
  isVersion(value.version)

export const isSession: Guard<Session> = (value): value is Session =>
  isRecord(value) && isID(value.id) && isAccount(value.account) &&
  isInstant(value.expires_at) && typeof value.csrf_token === 'string' && value.csrf_token.trim().length > 0

export const isBusiness: Guard<Business> = (value): value is Business =>
  isRecord(value) && isID(value.id) && typeof value.name === 'string' &&
  typeof value.timezone === 'string' && typeof value.active === 'boolean' && isVersion(value.version)

export async function identifySession(signal: AbortSignal) {
  return (await request('/me', isSession, { signal })).data
}

export function createSession(login: string, password: string, signal: AbortSignal) {
  return requestNoContent('/sessions', {
    method: 'POST', authentication: 'login', body: { login, password }, signal,
  })
}

export function revokeSession(csrfToken: string, signal: AbortSignal) {
  return requestNoContent('/sessions/current', { method: 'DELETE', csrfToken, signal })
}

export function changePassword(currentPassword: string, newPassword: string, csrfToken: string, signal: AbortSignal) {
  return requestNoContent('/me/password', {
    method: 'POST', csrfToken, signal,
    body: { current_password: currentPassword, new_password: newPassword },
  })
}

export async function listBusinesses(signal: AbortSignal): Promise<Workspace[]> {
  const businesses: Workspace[] = []
  const cursors = new Set<string>()
  let cursor: string | undefined
  do {
    const query = new URLSearchParams({ limit: '100' })
    if (cursor) query.set('cursor', cursor)
    const { data } = await request('/businesses', isPage(isWorkspace), { query, signal })
    businesses.push(...data.items.filter((business) => business.active))
    cursor = data.next_cursor
    if (cursor && cursors.has(cursor)) {
      throw new ApiError('protocol', 'A resposta do servidor contém uma paginação inválida.')
    }
    if (cursor) cursors.add(cursor)
  } while (cursor)
  return businesses
}
