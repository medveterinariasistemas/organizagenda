import { request, requestNoContent } from './client'
import { isRecord, type Guard } from './contracts'

/** Como o navegador autentica: Supabase Auth (produção) ou senha local (desenvolvimento e testes). */
export type AuthConfig =
  | { provider: 'password' }
  | { provider: 'supabase'; url: string; publishable_key: string }

export const isAuthConfig: Guard<AuthConfig> = (v): v is AuthConfig => isRecord(v) && (
  v.provider === 'password' ||
  (v.provider === 'supabase' && typeof v.url === 'string' && /^https?:\/\/[^/]+$/.test(v.url) &&
    typeof v.publishable_key === 'string' && v.publishable_key.length > 0))

export async function getAuthConfig(signal: AbortSignal) {
  return (await request('/auth/config', isAuthConfig, { signal })).data
}

/** Troca o token do Supabase pela sessão do app (cookie da API). */
export function exchangeSupabaseToken(accessToken: string, signal: AbortSignal) {
  return requestNoContent('/auth/supabase', { method: 'POST', authentication: 'public', body: { access_token: accessToken }, signal })
}
