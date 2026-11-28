import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { beforeAll, describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { createQueryClient } from '../src/query'
import type { Account, Business, Session } from '../src/api/identity'
import { isInitialCredential, isMembership } from '../src/api/administration'

const admin: Account = {
  id: '00000000-0000-4000-8000-000000000001', name: 'Admin', login: 'admin',
  active: true, administrator: true, password_change_required: false, version: 1,
}
const account: Account = { ...admin, id: '00000000-0000-4000-8000-000000000002', name: 'Ana', login: 'ana', administrator: false }
const business: Business = {
  id: '00000000-0000-4000-8000-000000000003', name: 'Salão Aurora', timezone: 'America/Sao_Paulo', active: true, version: 1,
}
const session: Session = { id: '00000000-0000-4000-8000-000000000004', account: admin, csrf_token: 'memory-csrf', expires_at: '2099-01-01T12:00:00Z' }
const secret = 'unit-one-time-secret'
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), {
  status, headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'unit-request' },
})
const problem = (code: string, status = 409) => new Response(JSON.stringify({
  type: 'about:blank', title: 'Erro', status, code, request_id: 'unit-request',
}), { status, headers: { 'Content-Type': 'application/problem+json', 'X-Request-ID': 'unit-request' } })

type Handler = (url: URL, init: RequestInit) => Response | Promise<Response> | undefined
function mount(handler: Handler = () => undefined, identity = session) {
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init = {}) => {
    const url = new URL(String(input))
    const overridden = handler(url, init)
    if (overridden) return overridden
    if (url.pathname.endsWith('/me')) return json(identity)
    if (url.pathname.endsWith('/admin/accounts')) return json({ items: [admin, account] })
    if (url.pathname.endsWith('/admin/businesses')) return json({ items: [business] })
    return json({ items: [] })
  })
  const client = createQueryClient()
  const view = render(<QueryClientProvider client={client}><MemoryRouter initialEntries={['/admin']}><App /></MemoryRouter></QueryClientProvider>)
  return { client, fetch, ...view }
}

beforeAll(() => {
  HTMLDialogElement.prototype.showModal = function () { this.setAttribute('open', '') }
})

async function fillAccount() {
  await screen.findByRole('form', { name: 'Criar conta' })
  fireEvent.change(screen.getByLabelText('Nome da conta'), { target: { value: 'Nova pessoa' } })
  fireEvent.change(screen.getByLabelText('Login da conta'), { target: { value: '  NOVA.PESSOA  ' } })
  fireEvent.click(screen.getByRole('button', { name: 'Criar conta' }))
}

describe('restricted administration', () => {
  it('denies non-admin navigation and never requests administration data', async () => {
    const { fetch } = mount(undefined, { ...session, account })
    await screen.findByRole('heading', { name: 'Acesso não autorizado' })
    expect(screen.queryByRole('link', { name: 'Administração' })).not.toBeInTheDocument()
    expect(fetch.mock.calls.some(([url]) => String(url).includes('/admin/'))).toBe(false)
  })

  it('shows committed credentials once, with CSRF and normalized login, without caching or storage', async () => {
    let input: RequestInit | undefined
    const { client } = mount((url, init) => {
      if (url.pathname.endsWith('/admin/accounts') && init.method === 'POST') {
        input = init
        return json({ account, initial_password: secret }, 201)
      }
      return undefined
    })
    await fillAccount()
    expect(await screen.findByRole('dialog')).toHaveTextContent(secret)
    expect(JSON.parse(String(input?.body))).toEqual({ name: 'Nova pessoa', login: 'nova.pessoa', administrator: false })
    expect(new Headers(input?.headers).get('X-CSRF-Token')).toBe('memory-csrf')
    await waitFor(() => expect(screen.getByText('Conta criada com sucesso.')).toBeVisible())
    expect(JSON.stringify(client.getQueryCache().getAll().map(query => query.state.data))).not.toContain(secret)
    expect(client.getMutationCache().getAll()).toHaveLength(0)
    expect(localStorage.length).toBe(0)
    expect(sessionStorage.length).toBe(0)
    await userEvent.click(screen.getByRole('button', { name: 'Fechar e descartar senha' }))
    expect(screen.queryByText(secret)).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Redefinir senha de ana' }))
    expect(screen.getByRole('dialog')).not.toHaveTextContent(secret)
  })

  it('preserves non-secret inputs on duplicate login and never displays invented credentials', async () => {
    mount((url, init) => url.pathname.endsWith('/admin/accounts') && init.method === 'POST'
      ? problem('duplicate_login') : undefined)
    await fillAccount()
    expect(await screen.findByRole('alert')).toHaveTextContent('Este login já está em uso')
    expect(screen.getByLabelText('Nome da conta')).toHaveValue('Nova pessoa')
    expect(screen.getByLabelText('Login da conta')).toHaveValue('  NOVA.PESSOA  ')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(screen.queryByText('Conta criada com sucesso.')).not.toBeInTheDocument()
  })

  it('distinguishes pending from committed success and ignores secret responses after unmount', async () => {
    let finish!: (value: Response) => void
    const { unmount, client } = mount((url, init) => url.pathname.endsWith('/admin/accounts') && init.method === 'POST'
      ? new Promise<Response>(resolve => { finish = resolve }) : undefined)
    await fillAccount()
    expect(screen.getByRole('form', { name: 'Criar conta' })).toHaveAttribute('aria-busy', 'true')
    expect(screen.getByText('Confirmando operação administrativa…')).toBeVisible()
    expect(screen.queryByText('Conta criada com sucesso.')).not.toBeInTheDocument()
    unmount()
    await act(async () => { finish(json({ account, initial_password: secret }, 201)) })
    expect(screen.queryByText(secret)).not.toBeInTheDocument()
    expect(JSON.stringify(client.getQueryCache().getAll().map(query => query.state.data))).not.toContain(secret)
  })

  it('uses versioned reset only after confirmation and dismisses its sensitive response', async () => {
    let body: unknown
    mount((url, init) => {
      if (url.pathname.endsWith('/reset-password')) {
        body = JSON.parse(String(init.body))
        return json({ account: { ...account, version: 2 }, initial_password: secret })
      }
      return undefined
    })
    await screen.findByRole('button', { name: 'Redefinir senha de ana' })
    await userEvent.click(screen.getByRole('button', { name: 'Redefinir senha de ana' }))
    expect(body).toBeUndefined()
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Confirmar' }))
    expect(await screen.findByLabelText('Senha inicial')).toHaveTextContent(secret)
    expect(body).toEqual({ expected_version: 1 })
    fireEvent(screen.getByRole('dialog'), new Event('cancel', { bubbles: true, cancelable: true }))
    expect(screen.queryByText(secret)).not.toBeInTheDocument()
  })

  it('reports version conflicts and refreshes lists without a false success', async () => {
    const { fetch } = mount((url, init) => url.pathname.endsWith(`/accounts/${account.id}`) && init.method === 'PATCH'
      ? problem('version_conflict') : undefined)
    await screen.findByRole('button', { name: 'Desativar conta ana' })
    await userEvent.click(screen.getByRole('button', { name: 'Desativar conta ana' }))
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Confirmar' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('As listas foram atualizadas')
    const call = fetch.mock.calls.find(([, init]) => init?.method === 'PATCH')
    expect(JSON.parse(String(call?.[1]?.body))).toEqual({ active: false, expected_version: 1 })
    await waitFor(() => expect(fetch.mock.calls.filter(([url, init]) => String(url).includes('/admin/accounts?') && init?.method === 'GET').length).toBeGreaterThan(1))
    expect(screen.queryByText('Operação confirmada com sucesso.')).not.toBeInTheDocument()
  })

  it('loads later picker pages, filters inactive choices and keeps their list metadata', async () => {
    const inactive = { ...account, active: false }
    const later = { ...account, id: '00000000-0000-4000-8000-000000000005', name: 'Página dois', login: 'segunda' }
    const { client } = mount((url) => {
      if (!url.pathname.endsWith('/admin/accounts')) return undefined
      return url.searchParams.get('cursor') === 'next'
        ? json({ items: [later] })
        : json({ items: [{ ...inactive, initial_password: secret }], next_cursor: 'next' })
    })
    await screen.findByRole('button', { name: 'Carregar mais contas' })
    expect(within(screen.getByLabelText('Conta do vínculo')).queryByRole('option', { name: 'Ana (ana)' })).not.toBeInTheDocument()
    expect(screen.getByText('ana · Inativa')).toBeVisible()
    await userEvent.click(screen.getByRole('button', { name: 'Carregar mais contas' }))
    expect(await screen.findByRole('option', { name: 'Página dois (segunda)' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Carregar mais contas' })).not.toBeInTheDocument()
    expect(JSON.stringify(client.getQueryCache().getAll().map(query => query.state.data))).not.toContain(secret)
  })

  it('does not trust malformed credential or membership responses', () => {
    expect(isInitialCredential({ account, initial_password: '' })).toBe(false)
    expect(isInitialCredential({ account })).toBe(false)
    expect(isMembership({ id: account.id, business_id: business.id, account_id: account.id, role: 'administrator', active: true, version: 1 })).toBe(false)
  })

  it('handles forbidden mutations explicitly and refreshes current permissions', async () => {
    const { fetch } = mount((url, init) => url.pathname.endsWith('/admin/accounts') && init.method === 'POST'
      ? problem('forbidden', 403) : undefined)
    await fillAccount()
    expect(await screen.findByRole('alert')).toHaveTextContent('Acesso não autorizado')
    await waitFor(() => expect(fetch.mock.calls.filter(([url]) => String(url).endsWith('/me')).length).toBeGreaterThan(1))
    expect(screen.getByLabelText('Nome da conta')).toHaveValue('Nova pessoa')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('does not display credentials or success for an unconfirmed malformed creation response', async () => {
    mount((url, init) => url.pathname.endsWith('/admin/accounts') && init.method === 'POST'
      ? json({ account, initial_password: '' }, 201) : undefined)
    await fillAccount()
    expect(await screen.findByRole('alert')).toHaveTextContent('resposta do servidor é inválida')
    expect(screen.getByLabelText('Nome da conta')).toHaveValue('Nova pessoa')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(screen.queryByText('Conta criada com sucesso.')).not.toBeInTheDocument()
  })

  it('clears the credential when leaving administration for a business route', async () => {
    mount((url, init) => url.pathname.endsWith('/admin/accounts') && init.method === 'POST'
      ? json({ account, initial_password: secret }, 201) : undefined)
    await fillAccount()
    await screen.findByRole('dialog')
    fireEvent.click(screen.getByRole('link', { name: 'Meus negócios' }))
    await waitFor(() => expect(screen.queryByText(secret)).not.toBeInTheDocument())
  })
})
