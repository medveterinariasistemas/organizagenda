import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useLocation, useNavigate } from 'react-router'
import { ApiError } from './api/client'
import { changePassword, createSession, identifySession, revokeSession, type Session } from './api/identity'
import { clearContext } from './query'
import { signup as createAccount, type SignupInput, type SignupResult } from './api/growth'
import { exchangeSupabaseToken, getAuthConfig, type AuthConfig } from './api/auth'
import { supabaseClient, supabaseErrorText } from './supabase'

type AuthState =
  | { status: 'checking' }
  | { status: 'ending' }
  | { status: 'signed-out'; message: string }
  | { status: 'failed'; error: unknown }
  | { status: 'authenticated'; session: Session }

/** Erro do Supabase Auth já traduzido para a pessoa. */
export class AuthFailure extends Error {}

/** Cadastro pelo Supabase: sem a senha na API, com os dados que criam a conta no primeiro login. */
export interface EmailSignupInput {
  kind: 'owner' | 'organizer'; name: string; email: string; password: string; business_name: string; timezone: string
}

/** Tipo do link de e-mail com que a página abriu (#type=signup|invite|recovery…), lido antes do Supabase limpar a URL. */
function readEmailLink(): { type: string; error: string } | null {
  if (typeof window === 'undefined' || !window.location.hash) return null
  const params = new URLSearchParams(window.location.hash.slice(1))
  const type = params.get('type') ?? ''
  const error = params.get('error_code') ?? params.get('error') ?? ''
  return type || error ? { type, error } : null
}

interface AuthContextValue {
  state: AuthState
  /** Carregando (null), senha local ou Supabase. */
  provider: AuthConfig['provider'] | null
  emailLogin: (email: string, password: string) => Promise<void>
  emailSignup: (input: EmailSignupInput) => Promise<'signed-in' | 'confirm-email'>
  requestPasswordReset: (email: string) => Promise<void>
  /** Há uma sessão do Supabase aberta por link de convite ou de nova senha? */
  hasRecoverySession: () => Promise<boolean>
  setNewPassword: (password: string) => Promise<void>
  login: (login: string, password: string) => Promise<void>
  signup: (input: SignupInput) => Promise<SignupResult>
  password: (current: string, next: string) => Promise<void>
  logout: () => Promise<void>
  refresh: () => Promise<void>
  protectedCall: <T>(operation: () => Promise<T>) => Promise<T>
}

const AuthContext = createContext<AuthContextValue | null>(null)

/** Páginas abertas sem sessão. */
export const publicPaths = new Set(['/cadastro', '/entrar', '/redefinir-senha'])

export function errorMessage(error: unknown, login = false): string {
  if (error instanceof AuthFailure) return error.message
  if (error instanceof ApiError && error.problem?.code === 'account_not_found') {
    return 'Seu e-mail ainda não tem acesso ao Ganiza. Crie sua conta ou peça um convite à administração.'
  }
  if (error instanceof ApiError && error.problem?.code === 'email_not_confirmed') {
    return 'Confirme seu e-mail antes de entrar. Procure a mensagem que enviamos (veja também o spam).'
  }
  if (!(error instanceof ApiError)) return 'Não foi possível concluir a operação. Tente novamente.'
  if (error.kind === 'network' || error.kind === 'protocol') return error.message
  if (error.status === 401) return login
    ? 'Login ou senha inválidos. Confira os dados e tente novamente.'
    : 'Sua sessão expirou ou foi revogada. Entre novamente.'
  if (error.status === 409 && error.problem?.code === 'duplicate_login') return 'Esse login já está em uso. Escolha outro.'
  if (error.status === 429) return 'Muitas tentativas. Aguarde alguns minutos antes de tentar novamente.'
  if (error.status === 403) return 'Acesso não autorizado. Sua permissão ou proteção da sessão pode ter mudado.'
  if (error.status === 409 || error.status === 412) return 'Os dados foram alterados por outra operação. Atualize antes de tentar novamente.'
  if (error.status === 400 || error.status === 422) return 'Confira os dados informados. A senha deve atender aos requisitos indicados.'
  return 'O servidor não pôde concluir a operação. Tente novamente.'
}

export function AuthProvider({ children }: { children: ReactNode }) {
  const client = useQueryClient()
  const navigate = useNavigate()
  const navigator = useRef(navigate)
  navigator.current = navigate
  // A página de cadastro é pública: sem sessão, ela não é trocada pelo login.
  const { pathname } = useLocation()
  const place = useRef(pathname)
  place.current = pathname
  const [state, setState] = useState<AuthState>({ status: 'checking' })
  const current = useRef<Session | null>(null)
  const generation = useRef(0)
  const identification = useRef(0)
  const requests = useRef(new Set<AbortController>())
  const emailLink = useRef(readEmailLink())
  const [config, setConfig] = useState<AuthConfig | null>(null)
  const supabase = config?.provider === 'supabase' ? supabaseClient(config.url, config.publishable_key) : null

  const tracked = useCallback(async <T,>(operation: (signal: AbortSignal) => Promise<T>) => {
    const controller = new AbortController()
    requests.current.add(controller)
    try { return await operation(controller.signal) }
    finally { requests.current.delete(controller) }
  }, [])

  const erase = useCallback(async (hide = true) => {
    generation.current++
    current.current = null
    for (const controller of requests.current) controller.abort()
    requests.current.clear()
    if (hide) setState({ status: 'checking' })
    await clearContext(client)
  }, [client])

  const invalidate = useCallback(async (message: string) => {
    await erase()
    if (!publicPaths.has(place.current)) navigator.current('/', { replace: true })
    setState({ status: 'signed-out', message })
  }, [erase])

  const protectedCall = useCallback(async <T,>(operation: () => Promise<T>): Promise<T> => {
    const epoch = generation.current
    try {
      const result = await operation()
      if (epoch !== generation.current) throw new DOMException('Contexto encerrado.', 'AbortError')
      return result
    }
    catch (error) {
      if (epoch === generation.current && error instanceof ApiError && error.status === 401) {
        await invalidate('Sua sessão expirou ou foi revogada. Entre novamente.')
      }
      throw error
    }
  }, [invalidate])

  const refresh = useCallback(async () => {
    const epoch = generation.current
    const sequence = ++identification.current
    try {
      const session = await tracked(identifySession)
      if (epoch !== generation.current || sequence !== identification.current) return
      if (!session.account.active || Date.parse(session.expires_at) <= Date.now()) {
        await invalidate('Sua sessão expirou ou foi revogada. Entre novamente.')
        return
      }
      const old = current.current
      if (old && (old.id !== session.id || old.account.version !== session.account.version)) {
        const nextEpoch = generation.current + 1
        await erase()
        if (generation.current !== nextEpoch || sequence !== identification.current) return
        navigator.current('/', { replace: true })
      }
      current.current = session
      setState({ status: 'authenticated', session })
    } catch (error) {
      if (epoch !== generation.current || sequence !== identification.current) return
      if (error instanceof ApiError && error.status === 401) {
        await invalidate(current.current ? errorMessage(error) : '')
      } else {
        await erase()
        setState({ status: 'failed', error })
      }
    }
  }, [erase, invalidate, tracked])

  useEffect(() => {
    void refresh()
    return () => {
      generation.current++
      for (const controller of requests.current) controller.abort()
      requests.current.clear()
    }
  }, [refresh])

  // Como autenticar vem da API; sem resposta (desenvolvimento, testes), vale a senha local.
  useEffect(() => {
    const controller = new AbortController()
    getAuthConfig(controller.signal).then(setConfig).catch(() => {
      if (!controller.signal.aborted) setConfig({ provider: 'password' })
    })
    return () => controller.abort()
  }, [])

  /** Abre a sessão do app com o token do Supabase. */
  const enter = useCallback(async (accessToken: string) => {
    await erase(false)
    const epoch = generation.current
    try {
      await tracked((signal) => exchangeSupabaseToken(accessToken, signal))
      if (epoch === generation.current) await refresh()
    } catch (error) {
      if (epoch === generation.current) setState({ status: 'signed-out', message: '' })
      throw error
    }
  }, [erase, refresh, tracked])

  // Volta dos e-mails do Supabase: confirmação de cadastro entra direto; convite e
  // "esqueci minha senha" seguem para a definição da senha.
  useEffect(() => {
    const link = emailLink.current
    if (!supabase || !link) return
    emailLink.current = null
    if (link.error) {
      setState({ status: 'signed-out', message: supabaseErrorText({ code: link.error }) })
      return
    }
    void supabase.auth.getSession().then(async ({ data }) => {
      if (!data.session) return
      if (link.type === 'recovery' || link.type === 'invite') {
        navigator.current('/redefinir-senha', { replace: true })
        return
      }
      try { await enter(data.session.access_token); navigator.current('/', { replace: true }) }
      catch (error) { setState({ status: 'signed-out', message: errorMessage(error) }) }
    })
  }, [supabase, enter])

  useEffect(() => {
    if (state.status !== 'authenticated') return
    const recheck = () => { if (document.visibilityState === 'visible') void refresh() }
    window.addEventListener('focus', recheck)
    document.addEventListener('visibilitychange', recheck)
    const delay = Math.min(2_147_483_647, Math.max(0, Date.parse(state.session.expires_at) - Date.now()))
    const timer = window.setTimeout(() => {
      if (Date.parse(state.session.expires_at) <= Date.now()) {
        void invalidate('Sua sessão expirou. Entre novamente.')
      } else {
        void refresh()
      }
    }, delay)
    return () => {
      window.removeEventListener('focus', recheck)
      document.removeEventListener('visibilitychange', recheck)
      window.clearTimeout(timer)
    }
  }, [state, refresh, invalidate])

  const login = async (loginName: string, password: string) => {
    await erase(false)
    const epoch = generation.current
    try {
      await tracked((signal) => createSession(loginName, password, signal))
      if (epoch === generation.current) {
        await refresh()
        if (!current.current && generation.current !== epoch) {
          setState((latest) => latest.status === 'signed-out'
            ? { status: 'signed-out', message: 'Não foi possível confirmar a sessão após o login. Entre novamente.' }
            : latest)
        }
      }
    } catch (error) {
      if (epoch === generation.current) setState({ status: 'signed-out', message: '' })
      throw error
    }
  }

  /** Cadastro self-service: a API cria a conta e já abre a sessão. */
  const signup = async (input: SignupInput) => {
    await erase(false)
    const result = await tracked((signal) => createAccount(input, signal))
    await refresh()
    return result
  }

  const requireSupabase = () => {
    if (!supabase) throw new AuthFailure('O login por e-mail não está disponível agora. Atualize a página.')
    return supabase
  }

  const emailLogin = async (email: string, password: string) => {
    const auth = requireSupabase()
    const { data, error } = await auth.auth.signInWithPassword({ email: email.trim().toLowerCase(), password })
    if (error || !data.session) throw new AuthFailure(supabaseErrorText(error))
    try { await enter(data.session.access_token) }
    catch (failure) { await auth.auth.signOut({ scope: 'local' }).catch(() => undefined); throw failure }
  }

  const emailSignup = async (input: EmailSignupInput): Promise<'signed-in' | 'confirm-email'> => {
    const auth = requireSupabase()
    const { data, error } = await auth.auth.signUp({
      email: input.email.trim().toLowerCase(), password: input.password,
      options: {
        emailRedirectTo: `${window.location.origin}/entrar`,
        data: {
          name: input.name,
          signup: { kind: input.kind, name: input.name, business_name: input.business_name, timezone: input.timezone, accept_terms: true },
        },
      },
    })
    if (error) throw new AuthFailure(supabaseErrorText(error))
    if (!data.session) return 'confirm-email'
    await enter(data.session.access_token)
    return 'signed-in'
  }

  const requestPasswordReset = async (email: string) => {
    const { error } = await requireSupabase().auth.resetPasswordForEmail(email.trim().toLowerCase(), {
      redirectTo: `${window.location.origin}/redefinir-senha`,
    })
    if (error) throw new AuthFailure(supabaseErrorText(error))
  }

  const hasRecoverySession = useCallback(async () => {
    if (!supabase) return false
    const { data } = await supabase.auth.getSession()
    return Boolean(data.session)
  }, [supabase])

  const setNewPassword = async (password: string) => {
    const auth = requireSupabase()
    const { error } = await auth.auth.updateUser({ password })
    if (error) throw new AuthFailure(supabaseErrorText(error))
    const { data } = await auth.auth.getSession()
    if (!data.session) throw new AuthFailure('O link expirou. Peça um novo e-mail de acesso.')
    await enter(data.session.access_token)
  }

  const password = async (currentPassword: string, next: string) => {
    const session = current.current
    if (!session) return
    await protectedCall(() => tracked((signal) => changePassword(currentPassword, next, session.csrf_token, signal)))
    await invalidate('Senha alterada com sucesso. Entre novamente com a nova senha.')
  }

  const logout = async () => {
    const session = current.current
    await erase()
    setState({ status: 'ending' })
    if (supabase) await supabase.auth.signOut({ scope: 'local' }).catch(() => undefined)
    let message = 'Você saiu da sua conta.'
    try {
      if (session) await tracked((signal) => revokeSession(session.csrf_token, signal))
    } catch (error) {
      if (!(error instanceof ApiError && error.status === 401)) {
        message = `Dados locais removidos, mas não foi possível confirmar a saída no servidor. ${errorMessage(error)}`
      }
    }
    navigate('/', { replace: true })
    setState({ status: 'signed-out', message })
  }

  return <AuthContext.Provider value={{ state, provider: config?.provider ?? null, emailLogin, emailSignup, requestPasswordReset, hasRecoverySession, setNewPassword, login, signup, password, logout, refresh, protectedCall }}>{children}</AuthContext.Provider>
}

export function useAuth() {
  const auth = useContext(AuthContext)
  if (!auth) throw new Error('O contexto de autenticação está indisponível.')
  return auth
}
