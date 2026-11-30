import { act, fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { isCancelledError, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import applicationSource from '../src/App.tsx?raw'
import { createQueryClient, businessQueryKey } from '../src/query'
import { isSession, type Session, type Workspace } from '../src/api/identity'

const session: Session = {
  id: '00000000-0000-4000-8000-000000000001',
  account: { id: '00000000-0000-4000-8000-000000000002', name: 'Ana', login: 'ana',
    active: true, administrator: false, password_change_required: false, version: 1 },
  expires_at: '2099-10-30T12:00:00Z', csrf_token: 'test-memory-only',
}
const business: Workspace = {
  id: '00000000-0000-4000-8000-000000000003', name: 'Salão Aurora', timezone: 'America/Sao_Paulo',
  active: true, version: 1, roles: ['owner'],
}
const other: Workspace = { ...business, id: '00000000-0000-4000-8000-000000000004', name: 'Outro salão' }
const operationalRoutes = ['agenda', 'team', 'services', 'availability', 'clients', 'clients/:clientId', 'crm', 'whatsapp', 'campaigns', 'reactivation', 'messages', 'booking', 'prospecting', 'results', 'results/relatorio', 'waitlist', 'finance']

function json(data: unknown, status = 200) {
  return new Response(JSON.stringify(data), { status, headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'test-request' } })
}
function problem(status: number) {
  return new Response(JSON.stringify({ type: 'about:blank', title: 'Erro', status, code: 'test',
    request_id: 'test-request' }), { status, headers: { 'Content-Type': 'application/problem+json', 'X-Request-ID': 'test-request' } })
}
function noContent() { return new Response(null, { status: 204, headers: { 'X-Request-ID': 'test-request' } }) }
type Handler = (path: string, init: RequestInit) => Response | Promise<Response>
function network(handler: Handler) {
  return vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => handler(String(input), init ?? {}))
}
function mount(path = '/') {
  const client = createQueryClient()
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[path]}><App /></MemoryRouter></QueryClientProvider>)
  return client
}
async function submitLogin() {
  const user = userEvent.setup()
  await screen.findByRole('form', { name: 'Entrar na conta' })
  await user.type(screen.getByLabelText('Login'), 'ana')
  await user.type(screen.getByLabelText('Senha'), 'test-password-not-real')
  await user.click(screen.getByRole('button', { name: 'Entrar' }))
  return user
}
afterEach(() => { vi.unstubAllGlobals() })

describe('real identity navigation (mock network boundary only)', () => {
  it('covers every declared operational route in the access matrix', () => {
    const declared = Array.from(applicationSource.matchAll(/<Route path="\/businesses\/:businessId\/([^"]+)"/g), match => match[1])
    expect(declared.sort()).toEqual([...operationalRoutes].sort())
  })

  it.each(operationalRoutes.flatMap(route =>
    ['administrative-only', 'unassigned-owner', 'unlinked-organizer'].map(profile => ({ route, profile })),
  ))('denies $profile direct access to $route before operational reads', async ({ route, profile }) => {
    const fetch = network(path => {
      const url = new URL(path)
      if (url.pathname.endsWith('/me')) return json({ ...session, account: {
        ...session.account, name: profile, administrator: profile === 'administrative-only',
      } })
      if (url.pathname === '/api/v1/businesses') return json({ items: [] })
      // Convites são da conta, não do negócio: podem ser consultados sem vínculo.
      if (url.pathname === '/api/v1/invitations') return json({ items: [] })
      throw new Error('A missing assignment must not initiate an operational request')
    })
    const cache = mount(`/businesses/${business.id}/${route.replace(':clientId', '00000000-0000-4000-8000-0000000000c1')}`)
    expect(await screen.findByRole('heading', { name: 'Negócio não disponível' })).toBeVisible()
    expect(screen.queryByRole('navigation', { name: 'Navegação do negócio' })).not.toBeInTheDocument()
    expect(fetch.mock.calls.map(([url]) => new URL(String(url)).pathname).filter(path => path !== '/api/v1/invitations' && path !== '/api/v1/auth/config').sort()).toEqual(['/api/v1/businesses', '/api/v1/me'])
    expect(cache.getQueryCache().getAll().every(query => query.queryKey[3] === '@selection')).toBe(true)
  })

  it('resolves /me before showing root login and offers self-service registration', async () => {
    const fetch = network(() => problem(401))
    mount('/businesses/not-authorized/agenda')
    await screen.findByRole('heading', { name: 'Entre na sua conta' })
    const calls = fetch.mock.calls.map(([url]) => String(url)).filter(url => !url.endsWith('/api/v1/auth/config'))
    expect(calls).toHaveLength(1)
    expect(calls[0]).toContain('/api/v1/me')
    expect(screen.getByRole('link', { name: 'Criar conta grátis' })).toHaveAttribute('href', '/cadastro')
    expect(screen.queryByRole('heading', { name: 'Não foi possível concluir a operação' })).not.toBeInTheDocument()
    expect(screen.queryByText(/Acesso não autorizado/)).not.toBeInTheDocument()
    expect(screen.getByLabelText('Login')).toBeEnabled()
    expect(screen.getByLabelText('Senha')).toBeEnabled()
    expect(screen.getByRole('main')).toHaveFocus()
  })

  it('uses cookie credentials for login, then confirms /me before workspace success', async () => {
    let signedIn = false
    const fetch = network((path) => {
      if (path.endsWith('/sessions')) { signedIn = true; return noContent() }
      if (path.endsWith('/me')) return signedIn ? json(session) : problem(401)
      const url = new URL(path)
      if (url.pathname.endsWith('/professionals')) return json({ items: [] })
      if (url.pathname.endsWith('/appointments')) return json({ date: url.searchParams.get('date'), timezone: business.timezone, items: [] })
      return json({ items: [business] })
    })
    mount()
    const user = await submitLogin()
    await screen.findByRole('heading', { name: 'Escolha um negócio' })
    const login = fetch.mock.calls.find(([path]) => String(path).endsWith('/sessions'))
    expect(login?.[1]?.credentials).toBe('same-origin')
    expect(login?.[1]?.body).toBe(JSON.stringify({ login: 'ana', password: 'test-password-not-real' }))
    expect(new Headers(login?.[1]?.headers).has('X-CSRF-Token')).toBe(false)
    await user.click(screen.getByRole('link', { name: /Salão Aurora/ }))
    expect(await screen.findByRole('heading', { name: 'Salão Aurora' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Agenda' })).toBeInTheDocument()
    const navigation = screen.getByRole('navigation', { name: 'Navegação do negócio' })
    for (const group of ['Trabalho', 'Negócio', 'CRM e marketing']) expect(navigation).toHaveTextContent(group)
    for (const item of ['Agenda', 'Clientes', 'Lista de espera', 'Prospecção', 'Resultados', 'Financeiro', 'Equipe', 'Serviços', 'Disponibilidade', 'Link de agendamento', 'Com a organizadora']) {
      expect(navigation).toHaveTextContent(item)
    }
    // CRM, campanhas, reativação, WhatsApp e comunicações são da organizadora de agendas.
    for (const item of ['Campanhas', 'WhatsApp', 'CRM e indicadores', 'Reativação', 'Comunicações']) expect(navigation).not.toHaveTextContent(item)
    expect(screen.getByRole('link', { name: 'Agenda' })).toHaveAttribute('aria-current', 'page')
    expect(navigation.querySelectorAll('[aria-current="page"]')).toHaveLength(1)
    expect(navigation.querySelectorAll('svg[aria-hidden="true"]')).toHaveLength(11)
    expect(localStorage.length).toBe(0)
    expect(sessionStorage.length).toBe(0)
  })

  it.each([401, 429, 403, 409])('keeps login input and reports HTTP %i without optimistic success', async (status) => {
    network((path) => path.endsWith('/me') ? problem(401) : problem(status))
    mount()
    await submitLogin()
    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(screen.getByLabelText('Login')).toBeEnabled()
    expect(screen.getByLabelText('Senha')).toBeEnabled()
    expect(screen.getByLabelText('Login')).toHaveValue('ana')
    expect(screen.getByLabelText('Senha')).toHaveValue('')
    expect(screen.queryByRole('heading', { name: 'Escolha um negócio' })).not.toBeInTheDocument()
  })

  it('shows network and malformed response errors instead of authenticated content', async () => {
    const fetch = network(() => { throw new TypeError('offline') })
    mount()
    expect(await screen.findByRole('alert')).toHaveTextContent('conexão')
    fetch.mockResolvedValue(json({ id: session.id }))
    await userEvent.click(screen.getByRole('button', { name: 'Tentar novamente' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('resposta do servidor é inválida')
  })

  it('does not trust a successful login when /me cannot identify a valid session', async () => {
    let attempted = false
    network((path) => {
      if (path.endsWith('/sessions')) { attempted = true; return noContent() }
      return attempted ? json({ account: session.account }) : problem(401)
    })

    mount()
    await submitLogin()
    expect(await screen.findByRole('alert')).toHaveTextContent('resposta do servidor é inválida')
    expect(screen.queryByText('Escolha um negócio')).not.toBeInTheDocument()
  })

  it('reports an unconfirmed login if the cookie does not identify a session', async () => {
    network((path) => path.endsWith('/sessions') ? noContent() : problem(401))
    mount()
    await submitLogin()
    await screen.findByText('Não foi possível confirmar a sessão após o login. Entre novamente.')
    expect(screen.getByLabelText('Login')).toHaveValue('ana')
    expect(screen.queryByText('Escolha um negócio')).not.toBeInTheDocument()
  })

  it('preserves non-secret login input through a post-login /me protocol failure and retry', async () => {
    let attempted = false
    let recover = false
    network((path) => {
      if (path.endsWith('/sessions')) { attempted = true; return noContent() }
      return attempted && !recover ? json({}) : problem(401)
    })
    mount()
    await submitLogin()
    await screen.findByRole('alert')
    recover = true
    await userEvent.click(screen.getByRole('button', { name: 'Tentar novamente' }))
    await screen.findByRole('form', { name: 'Entrar na conta' })
    expect(screen.getByLabelText('Login')).toHaveValue('ana')
  })

  it('restricts initial-password sessions even on a deep admin route and returns to login after change', async () => {
    const initial = { ...session, account: { ...session.account, administrator: true, password_change_required: true } }
    const fetch = network((path) => path.endsWith('/me') ? json(initial) : noContent())
    const client = mount('/admin')
    await screen.findByRole('heading', { name: 'Troque sua senha inicial' })
    expect(fetch.mock.calls.filter(([url]) => !String(url).endsWith('/api/v1/auth/config'))).toHaveLength(1)
    const user = userEvent.setup()
    await user.type(screen.getByLabelText('Senha atual'), 'initial-test-password')
    await user.type(screen.getByLabelText('Nova senha'), 'new-test-password')
    await user.type(screen.getByLabelText('Confirme a nova senha'), 'new-test-password')
    client.setQueryData(businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'private'), 'sensitive')
    await user.click(screen.getByRole('button', { name: 'Alterar senha' }))
    await screen.findByRole('heading', { name: 'Entre na sua conta' })
    expect(screen.getByRole('status')).toHaveTextContent('Senha alterada com sucesso')
    expect(client.getQueryCache().getAll()).toHaveLength(0)
    const call = fetch.mock.calls.find(([path]) => String(path).endsWith('/me/password'))
    expect(new Headers(call?.[1]?.headers).get('X-CSRF-Token')).toBe(session.csrf_token)
    expect(fetch.mock.calls.some(([path]) => String(path).endsWith('/businesses'))).toBe(false)
  })

  it('separates administrator authority from operational membership', async () => {
    network((path) => path.endsWith('/me')
      ? json({ ...session, account: { ...session.account, administrator: true } }) : json({ items: [] }))
    mount()
    await screen.findByRole('heading', { name: 'Administração', level: 1 })
    expect(screen.getByText(/não concede acesso operacional/)).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Agenda diária' })).not.toBeInTheDocument()
  })

  it('shows no workspace instead of granting administration to a member without active businesses', async () => {
    network((path) => path.endsWith('/me') ? json(session) : json({ items: [] }))
    mount()
    expect(await screen.findByRole('heading', { name: 'Você ainda não organiza nenhum negócio' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /oferecer meu serviço/i })).toHaveAttribute('href', '/convites')
    expect(screen.queryByRole('link', { name: 'Administração' })).not.toBeInTheDocument()
  })

  it('denies administrator routes to an operational account', async () => {
    network((path) => path.endsWith('/me') ? json(session) : json({ items: [business] }))
    mount('/admin')
    expect(await screen.findByRole('heading', { name: 'Acesso não autorizado' })).toBeInTheDocument()
  })

  it('does not trust an arbitrary business ID from the URL', async () => {
    network((path) => path.endsWith('/me') ? json(session) : json({ items: [business] }))
    mount(`/businesses/${other.id}/agenda`)
    expect(await screen.findByRole('heading', { name: 'Negócio não disponível' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Agenda diária' })).not.toBeInTheDocument()
  })

  it('follows authorized business pagination', async () => {
    network((path) => path.endsWith('/me') ? json(session) :
      path.includes('cursor=next') ? json({ items: [other] }) : json({ items: [business], next_cursor: 'next' }))
    mount()
    expect(await screen.findByRole('link', { name: /Outro salão/ })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Salão Aurora/ })).toBeInTheDocument()
  })

  it('filters the business list by name and vínculo and keeps keyboard selection', async () => {
    const organizer = { ...other, roles: ['organizer'] as const }
    network(path => {
      const url = new URL(path)
      if (url.pathname.endsWith('/me')) return json(session)
      if (url.pathname === '/api/v1/businesses') return json({ items: [business, organizer] })
      if (url.pathname.endsWith('/professionals')) return json({ items: [] })
      if (url.pathname.endsWith('/appointments')) return json({ date: url.searchParams.get('date'), timezone: business.timezone, items: [] })
      return json({ items: [] })
    })
    mount()
    const user = userEvent.setup()
    const owner = await screen.findByRole('link', { name: /Salão Aurora/ })
    expect(owner).toHaveAccessibleName('Salão Aurora Fuso: America/Sao_Paulo Administra a equipe Abrir')
    expect(owner).toHaveAccessibleName(/Administra a equipe/)
    expect(owner).toHaveAccessibleName(/Abrir/)
    expect(screen.getByRole('link', { name: /Outro salão/ })).toHaveAccessibleName(/Organiza a agenda/)
    expect(screen.queryByText(/área de trabalho/i)).not.toBeInTheDocument()
    expect(screen.queryByText(/O vínculo define/)).not.toBeInTheDocument()
    await user.selectOptions(screen.getByRole('combobox', { name: 'Vínculo' }), 'Agenda')
    expect(screen.queryByRole('link', { name: /Salão Aurora/ })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Outro salão/ })).toBeInTheDocument()
    await user.type(screen.getByRole('searchbox', { name: 'Nome' }), 'Aurora')
    expect(screen.getByRole('status')).toHaveTextContent('Nenhum negócio com esse vínculo.')
    await user.clear(screen.getByRole('searchbox', { name: 'Nome' }))
    await user.type(screen.getByRole('searchbox', { name: 'Nome' }), 'nenhum-nome')
    expect(screen.getByRole('status')).toHaveTextContent('Nenhum negócio com esse nome.')
    expect(screen.queryByRole('link', { name: /Outro salão/ })).not.toBeInTheDocument()
    await user.clear(screen.getByRole('searchbox', { name: 'Nome' }))
    await user.selectOptions(screen.getByRole('combobox', { name: 'Vínculo' }), 'Todos')
    const restored = screen.getByRole('link', { name: /Salão Aurora/ })
    expect(restored).toBeInTheDocument()
    restored.focus()
    await user.keyboard('{Enter}')
    expect(await screen.findByRole('heading', { name: 'Agenda' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Salão Aurora' })).toBeInTheDocument()
  })

  it.each(['owner', 'organizer'] as const)('cancels every data family and late response on a %s business switch', async role => {
    network(path => {
      const url = new URL(path)
      if (url.pathname.endsWith('/me')) return json(session)
      if (url.pathname === '/api/v1/businesses') return json({ items: [{ ...business, roles: [role] }, { ...other, roles: [role] }] })
      if (url.pathname.endsWith('/professionals')) return json({ items: [] })
      if (url.pathname.endsWith('/appointments')) return json({ date: url.searchParams.get('date'), timezone: business.timezone, items: [] })
      throw new Error('Unexpected request during workspace cancellation')
    })
    const client = mount()
    const user = userEvent.setup()
    await user.click(await screen.findByRole('link', { name: /Salão Aurora/ }))
    await screen.findByRole('heading', { name: business.name })
    await screen.findByRole('heading', { name: 'Nenhuma profissional cadastrada' })
    const input = screen.getByLabelText('Data da agenda')
    if (!(input instanceof HTMLInputElement)) throw new Error('Expected the actual agenda date input')
    const professional = '00000000-0000-4000-8000-000000000005'
    const parts = [
      ['catalog', 'professionals'], ['catalog', 'services'], ['clients', ''],
      ['agenda', 'professionals'], ['agenda', 'day', input.value, ''],
      ['availability', professional, 'week'], ['availability', professional, 'blocks'],
      ['availability', professional, 'preview', input.value, professional],
      ['crm', 'segment', { history: 'none' }], ['crm', 'indicators', { from: input.value, to: input.value }],
      ['messaging', 'channel'], ['messaging', 'reminders'], ['messaging', 'reactivation'],
      ['messaging', 'campaign-templates', professional, 1], ['campaigns'],
      ['communication-filters', 'clients', ''], ['communication-filters', 'campaigns'],
      ['communications', {}], ['communication-attempts', professional, 1],
    ] as const
    const keys = parts.map(part => businessQueryKey({ sessionKey: session.id, businessId: business.id }, ...part))
    const saved = { pages: [{ items: [], timezone: business.timezone }], pageParams: [undefined], business_id: business.id }
    await act(async () => { keys.forEach(key => client.setQueryData(key, saved)) })
    await client.getMutationCache().build(client, {
      mutationKey: businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'campaigns'),
      mutationFn: async () => ({ business_id: business.id }),
    }).execute(undefined)
    const aborted = new Set<number>()
    const late: Array<() => void> = []
    const settled = Promise.allSettled(keys.map((queryKey, index) => client.fetchQuery({
      queryKey, queryFn: ({ signal }) => new Promise(resolve => {
        signal.addEventListener('abort', () => { aborted.add(index) }, { once: true })
        late.push(() => resolve(saved))
      }),
    })))
    await user.click(screen.getByRole('link', { name: 'Trocar negócio' }))
    await user.click(await screen.findByRole('link', { name: /Outro salão/ }))
    await screen.findByRole('heading', { name: other.name })
    expect(aborted.size).toBe(keys.length)
    for (const result of await settled) {
      // Cancellation may resolve the previous cached snapshot before erasure.
      if (result.status === 'rejected') expect(isCancelledError(result.reason)).toBe(true)
      else expect(result.value).toEqual(saved)
    }
    await act(async () => { late.forEach(release => release()) })
    expect(keys.every(key => client.getQueryData(key) === undefined)).toBe(true)
    expect(client.getMutationCache().getAll()).toHaveLength(0)
    expect(client.getQueryData(businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'businesses'))).toBeDefined()
    expect(client.getQueryCache().getAll().every(query => query.queryKey[1] === session.id &&
      [other.id, '@selection'].includes(String(query.queryKey[3])))).toBe(true)
    expect(screen.queryByRole('heading', { name: business.name })).not.toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('clears local context before confirming server logout with CSRF', async () => {
    const fetch = network((path) => path.endsWith('/me') ? json(session) :
      path.endsWith('/sessions/current') ? noContent() : json({ items: [business] }))
    const client = mount()
    await screen.findByRole('heading', { name: 'Escolha um negócio' })
    client.setQueryData(['private'], 'secret')
    await userEvent.click(screen.getByRole('button', { name: 'Sair' }))
    await screen.findByRole('heading', { name: 'Entre na sua conta' })
    expect(client.getQueryCache().getAll()).toHaveLength(0)
    const call = fetch.mock.calls.find(([path]) => String(path).endsWith('/sessions/current'))
    expect(call?.[1]?.method).toBe('DELETE')
    expect(new Headers(call?.[1]?.headers).get('X-CSRF-Token')).toBe(session.csrf_token)
  })

  it('does not claim server logout success after a network failure', async () => {
    network((path) => {
      if (path.endsWith('/sessions/current')) throw new TypeError('offline')
      return path.endsWith('/me') ? json(session) : json({ items: [] })
    })
    mount()
    await screen.findByRole('heading', { name: 'Escolha um negócio' })
    await userEvent.click(screen.getByRole('button', { name: 'Sair' }))
    await screen.findByRole('heading', { name: 'Entre na sua conta' })
    expect(screen.getByRole('status')).toHaveTextContent('não foi possível confirmar a saída no servidor')
  })

  it('invalidates all cached data when protected business request returns 401 without retrying', async () => {
    const fetch = network((path) => path.endsWith('/me') ? json(session) : problem(401))
    const client = mount()
    client.setQueryData(['private'], 'secret')
    await screen.findByRole('heading', { name: 'Entre na sua conta' })
    expect(screen.getByRole('status')).toHaveTextContent('expirou ou foi revogada')
    expect(client.getQueryCache().getAll()).toHaveLength(0)
    expect(fetch.mock.calls.filter(([path]) => String(path).includes('/businesses'))).toHaveLength(1)
  })

  it('invalidates even a malformed 401 response without displaying stale data', async () => {
    network((path) => path.endsWith('/me') ? json(session) : new Response('Unauthorized', { status: 401 }))
    const client = mount()
    client.setQueryData(['private'], 'secret')
    await screen.findByRole('heading', { name: 'Entre na sua conta' })
    expect(client.getQueryCache().getAll()).toHaveLength(0)
    expect(screen.getByRole('status')).toHaveTextContent('expirou ou foi revogada')
  })

  it('clears authorization context when /me changes the session or account version', async () => {
    let changed = false
    network((path) => path.endsWith('/me')
      ? json(changed ? { ...session, account: { ...session.account, version: 2, password_change_required: true } } : session)
      : json({ items: [business] }))
    const client = mount()
    await screen.findByRole('heading', { name: 'Escolha um negócio' })
    client.setQueryData(['private'], 'secret')
    changed = true
    fireEvent.focus(window)
    await screen.findByRole('heading', { name: 'Troque sua senha inicial' })
    expect(client.getQueryCache().getAll()).toHaveLength(0)
    expect(screen.queryByRole('link', { name: 'Meus negócios' })).not.toBeInTheDocument()
  })

  it('revalidates on browser focus and hides data after a revocation', async () => {
    let revoked = false
    network((path) => path.endsWith('/me') ? revoked ? problem(401) : json(session) : json({ items: [business] }))
    const client = mount()
    await screen.findByRole('heading', { name: 'Escolha um negócio' })
    client.setQueryData(['private'], 'secret')
    revoked = true
    fireEvent.focus(window)
    await screen.findByRole('heading', { name: 'Entre na sua conta' })
    expect(client.getQueryCache().getAll()).toHaveLength(0)
    expect(screen.queryByText('Salão Aurora')).not.toBeInTheDocument()
  })

  it('expires the visible session at its server deadline', async () => {
    const soon = { ...session, expires_at: new Date(Date.now() + 4000).toISOString() }
    network((path) => path.endsWith('/me') ? json(soon) : json({ items: [] }))
    mount()
    await screen.findByRole('heading', { name: 'Escolha um negócio' })
    vi.useFakeTimers()
    // Trigger a refreshed /me after timers become controlled.
    await act(async () => { fireEvent.focus(window) })
    await act(async () => { vi.advanceTimersByTime(5000) })
    expect(screen.getByRole('heading', { name: 'Entre na sua conta' })).toBeInTheDocument()
    vi.useRealTimers()
  })

  it('guards all required identity properties rather than casting responses', () => {
    expect(isSession(session)).toBe(true)
    expect(isSession({ ...session, csrf_token: '' })).toBe(false)
    expect(isSession({ ...session, id: 'opaque-secret' })).toBe(false)
    expect(isSession({ ...session, account: { ...session.account, administrator: 'true' } })).toBe(false)
  })
})
