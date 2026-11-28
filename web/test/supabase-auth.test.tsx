import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { createQueryClient } from '../src/query'

// O cliente do Supabase é substituído: o teste vê exatamente o que o app pede a ele.
const auth = {
  signInWithPassword: vi.fn(), signUp: vi.fn(), resetPasswordForEmail: vi.fn(),
  getSession: vi.fn(), updateUser: vi.fn(), signOut: vi.fn(),
}
vi.mock('@supabase/supabase-js', () => ({ createClient: vi.fn(() => ({ auth })) }))

const id = (n: number) => `00000000-0000-4000-8000-${String(n).padStart(12, '0')}`
const session = {
  id: id(1), csrf_token: 'csrf-supabase', expires_at: '2099-01-01T12:00:00Z',
  account: { id: id(2), name: 'Dona Nova', login: 'dona@exemplo.com', active: true, administrator: false, password_change_required: false, version: 1 },
}
const config = { provider: 'supabase', url: 'https://abcd.supabase.co', publishable_key: 'sb_publishable_x' }

function json(data: unknown, status = 200) {
  return new Response(JSON.stringify(data), { status, headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'sb' } })
}
function problem(status: number, code: string) {
  return new Response(JSON.stringify({ type: 'about:blank', title: 'Erro', status, code, request_id: 'sb' }),
    { status, headers: { 'Content-Type': 'application/problem+json', 'X-Request-ID': 'sb' } })
}
function network(options: { exchange?: () => Response } = {}) {
  let signedIn = false
  return vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init = {}) => {
    const url = new URL(String(input))
    if (url.pathname === '/api/v1/auth/config') return json(config)
    if (url.pathname === '/api/v1/auth/supabase') {
      const response = options.exchange?.() ?? new Response(null, { status: 204, headers: { 'X-Request-ID': 'sb' } })
      if (response.status === 204) signedIn = true
      return response
    }
    if (url.pathname === '/api/v1/me') return signedIn ? json(session) : problem(401, 'unauthenticated')
    if (url.pathname === '/api/v1/sessions/current' && init.method === 'DELETE') { signedIn = false; return new Response(null, { status: 204, headers: { 'X-Request-ID': 'sb' } }) }
    if (url.pathname === '/api/v1/businesses') return json({ items: [] })
    if (url.pathname === '/api/v1/invitations') return json({ items: [] })
    throw new Error(`Unexpected ${init.method ?? 'GET'} ${url.pathname}`)
  })
}
function mount(path = '/') {
  render(<QueryClientProvider client={createQueryClient()}><MemoryRouter initialEntries={[path]}><App /></MemoryRouter></QueryClientProvider>)
}
const token = { access_token: 'header.payload.signature' }

beforeEach(() => {
  for (const fn of Object.values(auth)) fn.mockReset()
  auth.getSession.mockResolvedValue({ data: { session: null }, error: null })
  auth.signOut.mockResolvedValue({ error: null })
})
afterEach(() => { vi.restoreAllMocks() })

describe('login with Supabase', () => {
  it('signs in with e-mail, trades the token for the app session and never sends the password to the API', async () => {
    const fetch = network()
    auth.signInWithPassword.mockResolvedValue({ data: { session: token }, error: null })
    mount()
    fireEvent.change(await screen.findByLabelText('E-mail'), { target: { value: ' Dona@Exemplo.com ' } })
    fireEvent.change(screen.getByLabelText('Senha'), { target: { value: 'senha-secreta-123' } })
    fireEvent.click(screen.getByRole('button', { name: 'Entrar' }))
    expect(await screen.findByText('Dona Nova')).toBeVisible()
    expect(auth.signInWithPassword).toHaveBeenCalledWith({ email: 'dona@exemplo.com', password: 'senha-secreta-123' })
    const exchange = fetch.mock.calls.find(([input]) => String(input).endsWith('/auth/supabase'))
    expect(JSON.parse(String(exchange?.[1]?.body))).toEqual({ access_token: token.access_token })
    expect(new Headers(exchange?.[1]?.headers).has('X-CSRF-Token')).toBe(false)
    expect(fetch.mock.calls.some(([, init]) => String(init?.body ?? '').includes('senha-secreta-123'))).toBe(false)

    fireEvent.click(screen.getByRole('button', { name: 'Sair' }))
    await screen.findByRole('heading', { name: 'Entre na sua conta' })
    expect(auth.signOut).toHaveBeenCalledWith({ scope: 'local' })
  })

  it('explains wrong passwords and e-mails without access', async () => {
    network({ exchange: () => problem(403, 'account_not_found') })
    auth.signInWithPassword.mockResolvedValueOnce({ data: { session: null }, error: { code: 'invalid_credentials', message: 'Invalid login credentials' } })
    mount()
    fireEvent.change(await screen.findByLabelText('E-mail'), { target: { value: 'x@exemplo.com' } })
    fireEvent.change(screen.getByLabelText('Senha'), { target: { value: 'errada' } })
    fireEvent.click(screen.getByRole('button', { name: 'Entrar' }))
    expect(await screen.findByText('E-mail ou senha inválidos. Confira os dados e tente novamente.')).toBeVisible()

    auth.signInWithPassword.mockResolvedValueOnce({ data: { session: token }, error: null })
    fireEvent.change(screen.getByLabelText('Senha'), { target: { value: 'certa' } })
    fireEvent.click(screen.getByRole('button', { name: 'Entrar' }))
    expect(await screen.findByText(/ainda não tem acesso ao Ganiza/)).toBeVisible()
    expect(auth.signOut).toHaveBeenCalled()
  })

  it('sends the reset link to the set-password page', async () => {
    network()
    auth.resetPasswordForEmail.mockResolvedValue({ data: {}, error: null })
    mount()
    fireEvent.click(await screen.findByRole('button', { name: 'Esqueci minha senha' }))
    fireEvent.change(screen.getByLabelText('E-mail'), { target: { value: 'Dona@Exemplo.com' } })
    fireEvent.click(screen.getByRole('button', { name: 'Enviar link' }))
    expect(await screen.findByText(/enviamos um link para criar uma nova senha/)).toBeVisible()
    expect(auth.resetPasswordForEmail).toHaveBeenCalledWith('dona@exemplo.com', { redirectTo: `${window.location.origin}/redefinir-senha` })
  })
})

describe('signup with Supabase', () => {
  it('keeps the business data in the Supabase user and asks to confirm the e-mail', async () => {
    const fetch = network()
    auth.signUp.mockResolvedValue({ data: { session: null, user: { id: 'u' } }, error: null })
    mount('/cadastro')
    await screen.findByRole('heading', { name: 'Crie sua conta' })
    fireEvent.change(screen.getByLabelText('Seu nome'), { target: { value: 'Dona Nova' } })
    fireEvent.change(screen.getByLabelText('Nome do negócio'), { target: { value: 'Studio Nova' } })
    fireEvent.change(screen.getByLabelText('E-mail'), { target: { value: 'Dona@Exemplo.com' } })
    fireEvent.change(screen.getByLabelText('Senha'), { target: { value: 'senha-bem-longa-1' } })
    fireEvent.change(screen.getByLabelText('Confirme a senha'), { target: { value: 'senha-bem-longa-1' } })
    fireEvent.click(screen.getByRole('checkbox'))
    fireEvent.click(screen.getByRole('button', { name: 'Criar conta' }))
    expect(await screen.findByRole('heading', { name: 'Confirme seu e-mail' })).toBeVisible()
    expect(screen.getByText('dona@exemplo.com')).toBeVisible()
    const call = auth.signUp.mock.calls[0]![0] as { email: string; password: string; options: { emailRedirectTo: string; data: { signup: unknown } } }
    expect(call.email).toBe('dona@exemplo.com')
    expect(call.options.emailRedirectTo).toBe(`${window.location.origin}/entrar`)
    expect(call.options.data.signup).toMatchObject({ kind: 'owner', name: 'Dona Nova', business_name: 'Studio Nova', accept_terms: true })
    expect(fetch.mock.calls.some(([input]) => String(input).endsWith('/signup'))).toBe(false)
  })
})

describe('invite and recovery links', () => {
  it('lets the person choose a password and enters the app', async () => {
    const fetch = network()
    auth.getSession.mockResolvedValue({ data: { session: token }, error: null })
    auth.updateUser.mockResolvedValue({ data: {}, error: null })
    mount('/redefinir-senha')
    await screen.findByRole('heading', { name: 'Crie sua senha' })
    fireEvent.change(screen.getByLabelText('Nova senha'), { target: { value: 'curta' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar e entrar' }))
    expect(screen.getByText('Use ao menos 12 caracteres.')).toBeVisible()
    fireEvent.change(screen.getByLabelText('Nova senha'), { target: { value: 'nova-senha-longa-1' } })
    fireEvent.change(screen.getByLabelText('Confirme a nova senha'), { target: { value: 'nova-senha-longa-1' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar e entrar' }))
    expect(await screen.findByText('Dona Nova')).toBeVisible()
    expect(auth.updateUser).toHaveBeenCalledWith({ password: 'nova-senha-longa-1' })
    await waitFor(() => expect(fetch.mock.calls.some(([input]) => String(input).endsWith('/auth/supabase'))).toBe(true))
  })

  it('says when the link expired', async () => {
    network()
    mount('/redefinir-senha')
    expect(await screen.findByRole('heading', { name: 'Link inválido ou expirado' })).toBeVisible()
  })
})
