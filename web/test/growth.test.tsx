import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, Route, Routes } from 'react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { createQueryClient } from '../src/query'
import type { Session } from '../src/api/identity'
import type { Finance, Invitation, Waitlist } from '../src/api/growth'
import { parsePercent, percentText, termsText } from '../src/growth/Invitations'
import { shiftMonth } from '../src/growth/Finance'
import { WaitlistClaim } from '../src/public/WaitlistClaim'

const id = (n: number) => `00000000-0000-4000-8000-${String(n).padStart(12, '0')}`
const session: Session = {
  id: id(1), csrf_token: 'growth-csrf', expires_at: '2099-01-01T12:00:00Z',
  account: { id: id(2), name: 'Ana Dona', login: 'ana', active: true, administrator: false, password_change_required: false, version: 1 },
}
const salon = { id: id(3), name: 'Salão Aurora', timezone: 'America/Sao_Paulo', active: true, version: 1, roles: ['owner'] }
const studio = { id: id(4), name: 'Estúdio Lua', timezone: 'America/Sao_Paulo', active: true, version: 1, roles: ['owner'] }
const token = 'abcdefghijklmnopqrstuvwx'

function json(data: unknown, status = 200) {
  return new Response(JSON.stringify(data), { status, headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'growth' } })
}
function problem(status: number, code: string) {
  return new Response(JSON.stringify({ type: 'about:blank', title: 'Erro', status, code, request_id: 'growth' }),
    { status, headers: { 'Content-Type': 'application/problem+json', 'X-Request-ID': 'growth' } })
}
type Handler = (url: URL, init: RequestInit) => Response | undefined
function network(handler: Handler) {
  return vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init = {}) => {
    const url = new URL(String(input))
    const result = handler(url, init)
    if (result) return result
    throw new Error(`Unexpected ${init.method ?? 'GET'} ${url.pathname}`)
  })
}
function mount(path: string, element = <App />) {
  const client = createQueryClient()
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[path]}>
    {path.startsWith('/vaga/') ? <Routes><Route path="/vaga/:token" element={element} /></Routes> : element}
  </MemoryRouter></QueryClientProvider>)
}
afterEach(() => { vi.restoreAllMocks() })

describe('terms helpers', () => {
  it('parses percentages into basis points and formats terms', () => {
    expect(parsePercent('10')).toBe(1000)
    expect(parsePercent('7,5')).toBe(750)
    expect(parsePercent('100')).toBe(10000)
    expect(parsePercent('101')).toBeNull()
    expect(parsePercent('abc')).toBeNull()
    expect(percentText(1250)).toBe('12,5%')
    expect(termsText({ monthly_fee_cents: 30000, commission_bps: 1000 })).toMatch(/R\$\s?300,00 por mês \+ 10% do faturamento/)
    expect(termsText({ monthly_fee_cents: 0, commission_bps: 0 })).toBe('Sem valor combinado')
    expect(shiftMonth('2026-01', -1)).toBe('2025-12')
    expect(shiftMonth('2026-12', 1)).toBe('2027-01')
  })
})

describe('self-service signup', () => {
  it('creates an organizer account without CSRF, opens the session and lands on invitations', async () => {
    let signedIn = false
    const fetch = network((url, init) => {
      if (url.pathname === '/api/v1/me') return signedIn ? json(session) : problem(401, 'unauthenticated')
      if (url.pathname === '/api/v1/signup' && init.method === 'POST') { signedIn = true; return json({ account_id: session.account.id }, 201) }
      if (url.pathname === '/api/v1/businesses') return json({ items: [] })
      if (url.pathname === '/api/v1/invitations') return json({ items: [] })
      return undefined
    })
    mount('/cadastro')
    const user = userEvent.setup()
    await screen.findByRole('heading', { name: 'Crie sua conta' })
    await user.click(screen.getByRole('radio', { name: /Sou organizadora de agendas/ }))
    expect(screen.queryByLabelText('Nome do negócio')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Criar conta' }))
    expect(screen.getByText('Informe seu nome.')).toBeVisible()
    expect(fetch.mock.calls.some(([input]) => String(input).includes('/signup'))).toBe(false)
    await user.type(screen.getByLabelText('Seu nome'), 'Bruna Organiza')
    await user.type(screen.getByLabelText('Login'), 'Bruna@Exemplo.com')
    await user.type(screen.getByLabelText('Senha'), 'senha-bem-longa-1')
    await user.type(screen.getByLabelText('Confirme a senha'), 'senha-bem-longa-1')
    await user.click(screen.getByRole('checkbox'))
    await user.click(screen.getByRole('button', { name: 'Criar conta' }))
    expect(await screen.findByRole('heading', { name: 'Convites e contratação' })).toBeVisible()
    const post = fetch.mock.calls.find(([input]) => String(input).endsWith('/signup'))
    expect(new Headers(post?.[1]?.headers).has('X-CSRF-Token')).toBe(false)
    expect(JSON.parse(String(post?.[1]?.body))).toMatchObject({
      kind: 'organizer', name: 'Bruna Organiza', login: 'bruna@exemplo.com', password: 'senha-bem-longa-1', business_name: '', accept_terms: true,
    })
    expect(screen.getByRole('heading', { name: 'Oferecer meu serviço' })).toBeVisible()
  })

  it('reports a duplicate login and keeps the form', async () => {
    network(url => {
      if (url.pathname === '/api/v1/me') return problem(401, 'unauthenticated')
      if (url.pathname === '/api/v1/signup') return problem(409, 'duplicate_login')
      return undefined
    })
    mount('/cadastro')
    const user = userEvent.setup()
    await screen.findByRole('heading', { name: 'Crie sua conta' })
    await user.type(screen.getByLabelText('Seu nome'), 'Ana')
    await user.type(screen.getByLabelText('Nome do negócio'), 'Salão Aurora')
    await user.type(screen.getByLabelText('Login'), 'ana')
    await user.type(screen.getByLabelText('Senha'), 'senha-bem-longa-1')
    await user.type(screen.getByLabelText('Confirme a senha'), 'senha-bem-longa-1')
    await user.click(screen.getByRole('checkbox'))
    await user.click(screen.getByRole('button', { name: 'Criar conta' }))
    expect(await screen.findByText('Esse login já está em uso. Escolha outro.')).toBeVisible()
    expect(screen.getByLabelText('Nome do negócio')).toHaveValue('Salão Aurora')
  })
})

const offer: Invitation = {
  id: id(10), direction: 'organizer_offer', business_id: null, business_name: null,
  owner: { id: session.account.id, name: 'Ana Dona', login: 'ana' }, organizer: { id: id(11), name: 'Bruna', login: 'bruna' },
  monthly_fee_cents: 25000, commission_bps: 500, message: 'Cuido das confirmações.', status: 'pending',
  created_at: '2026-11-20T12:00:00Z', responded_at: null, version: 1, incoming: true,
}

describe('organizer invitations', () => {
  it('lets the owner pick which business when accepting an organizer offer', async () => {
    const writes: Array<{ path: string; body: unknown; csrf: string | null }> = []
    network((url, init) => {
      if (url.pathname === '/api/v1/me') return json(session)
      if (url.pathname === '/api/v1/businesses') return json({ items: [salon, studio] })
      if (url.pathname === '/api/v1/invitations' && init.method === 'GET') return json({ items: writes.length ? [{ ...offer, status: 'accepted', incoming: false }] : [offer] })
      if (url.pathname.endsWith('/accept')) {
        writes.push({ path: url.pathname, body: JSON.parse(String(init.body)), csrf: new Headers(init.headers).get('X-CSRF-Token') })
        return json({ ...offer, status: 'accepted', business_id: studio.id, business_name: studio.name, version: 2 })
      }
      if (url.pathname.endsWith('/organizers')) return json({ items: [] })
      if (url.pathname === '/api/v1/notifications') return json({ pending: 0, invitations: 0, items: [], as_of: '2026-11-25T12:00:00Z' })
      return undefined
    })
    mount('/convites')
    const card = (await screen.findByRole('heading', { name: 'Bruna ofereceu o serviço de organizadora' })).closest('article')!
    expect(within(card).getByText(/250,00 por mês \+ 5% do faturamento/)).toBeVisible()
    fireEvent.click(within(card).getByRole('button', { name: 'Aceitar' }))
    fireEvent.change(within(card).getByLabelText('Para qual negócio?'), { target: { value: studio.id } })
    fireEvent.click(within(card).getByRole('button', { name: 'Aceitar e liberar acesso' }))
    expect(await screen.findByText('Combinado! O acesso da organizadora foi liberado.')).toBeVisible()
    expect(writes).toEqual([{ path: `/api/v1/invitations/${offer.id}/accept`, body: { expected_version: 1, business_id: studio.id }, csrf: 'growth-csrf' }])
  })

  it('sends an owner invite with fee and commission', async () => {
    let body: unknown
    network((url, init) => {
      if (url.pathname === '/api/v1/me') return json(session)
      if (url.pathname === '/api/v1/businesses') return json({ items: [salon] })
      if (url.pathname === '/api/v1/invitations' && init.method === 'POST') {
        body = JSON.parse(String(init.body))
        return json({ ...offer, direction: 'owner_invite', business_id: salon.id, business_name: salon.name, incoming: false }, 201)
      }
      if (url.pathname === '/api/v1/invitations') return json({ items: [] })
      if (url.pathname.endsWith('/organizers')) return json({ items: [] })
      if (url.pathname === '/api/v1/notifications') return json({ pending: 0, items: [], as_of: '2026-11-25T12:00:00Z' })
      return undefined
    })
    mount('/convites')
    await screen.findByRole('heading', { name: 'Convidar uma organizadora' })
    fireEvent.change(screen.getByLabelText('Login da organizadora'), { target: { value: 'Bruna' } })
    fireEvent.change(screen.getByLabelText('Mensalidade (R$)'), { target: { value: '300' } })
    fireEvent.change(screen.getByLabelText('Comissão sobre o faturamento (%)'), { target: { value: '10' } })
    fireEvent.click(screen.getByRole('button', { name: 'Enviar convite' }))
    expect(await screen.findByText(/Convite enviado/)).toBeVisible()
    expect(body).toEqual({ direction: 'owner_invite', business_id: salon.id, counterpart_login: 'bruna', monthly_fee_cents: 30000, commission_bps: 1000, message: '' })
  })
})

describe('waitlist', () => {
  it('shows open slots with a WhatsApp offer carrying the claim link', async () => {
    const list: Waitlist = {
      entries: [{ id: id(20), client_id: id(21), client_name: 'Carla Souza', client_phone: '+5527999990000', service_id: id(22), service_name: 'Corte',
        professional_id: null, professional_name: null, earliest_date: '2026-11-25', latest_date: '2026-12-05', note: 'Só à tarde',
        status: 'waiting', created_at: '2026-11-20T12:00:00Z', version: 1 }],
      openings: [{ id: id(23), professional_id: id(24), professional_name: 'Bia', service_id: id(22), service_name: 'Corte',
        start: '2026-11-27T17:00:00Z', end: '2026-11-27T18:00:00Z', status: 'open', filled_by: null, created_at: '2026-11-25T11:00:00Z',
        offers: [{ token, entry_id: id(20), client_name: 'Carla Souza', client_phone: '+5527999990000' }] },
      { id: id(25), professional_id: id(24), professional_name: 'Bia', service_id: id(22), service_name: 'Corte',
        start: '2026-11-28T17:00:00Z', end: '2026-11-28T18:00:00Z', status: 'filled', filled_by: 'Dora Lima', created_at: '2026-11-24T11:00:00Z', offers: [] }],
    }
    network(url => {
      if (url.pathname === '/api/v1/me') return json(session)
      if (url.pathname === '/api/v1/businesses') return json({ items: [salon] })
      if (url.pathname.endsWith('/waitlist')) return json(list)
      if (url.pathname === '/api/v1/invitations') return json({ items: [] })
      if (url.pathname === '/api/v1/notifications') return json({ pending: 0, items: [], as_of: '2026-11-25T12:00:00Z' })
      return undefined
    })
    mount(`/businesses/${salon.id}/waitlist`)
    const link = await screen.findByRole('link', { name: 'Oferecer no WhatsApp' })
    const href = new URL(link.getAttribute('href')!)
    expect(href.hostname).toBe('wa.me')
    expect(href.pathname).toBe('/5527999990000')
    expect(href.searchParams.get('text')).toContain(`/vaga/${token}`)
    expect(href.searchParams.get('text')).toContain('Carla')
    expect(screen.getByText('Só à tarde')).toBeVisible()
    expect(screen.getByRole('heading', { name: 'Esperando (1)' })).toBeVisible()
    expect(screen.getByText(/ficou com Dora Lima/)).toBeVisible()
  })
})

describe('public waitlist claim', () => {
  const claim = { business_name: 'Salão Aurora', timezone: 'America/Sao_Paulo', service_name: 'Corte', professional_name: 'Bia',
    client_first_name: 'Carla', start: '2026-11-27T17:00:00Z', end: '2026-11-27T18:00:00Z', state: 'open', manage_token: null }
  it('books the slot without CSRF and links to the personal reservation page', async () => {
    const fetch = network((url, init) => {
      if (url.pathname === `/api/v1/public/waitlist/${token}/claim` && init.method === 'POST') return json({ ...claim, state: 'booked', manage_token: 'zyxwvutsrqponmlkjihgfedc' })
      if (url.pathname === `/api/v1/public/waitlist/${token}`) return json(claim)
      return undefined
    })
    mount(`/vaga/${token}`, <WaitlistClaim />)
    fireEvent.click(await screen.findByRole('button', { name: 'Quero este horário' }))
    expect(await screen.findByText(/O horário é seu/)).toBeVisible()
    expect(screen.getByRole('link', { name: 'Ver, remarcar ou cancelar' })).toHaveAttribute('href', '/reserva/zyxwvutsrqponmlkjihgfedc')
    const post = fetch.mock.calls.find(([, init]) => init?.method === 'POST')
    expect(new Headers(post?.[1]?.headers).has('X-CSRF-Token')).toBe(false)
  })
  it('explains when someone else took the slot first', async () => {
    network((url, init) => {
      if (init.method === 'POST') return problem(409, 'opening_taken')
      if (url.pathname === `/api/v1/public/waitlist/${token}`) return json(claim)
      return undefined
    })
    mount(`/vaga/${token}`, <WaitlistClaim />)
    fireEvent.click(await screen.findByRole('button', { name: 'Quero este horário' }))
    expect(await screen.findByText(/outra pessoa confirmou este horário antes/i)).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Quero este horário' })).not.toBeInTheDocument()
  })
})

describe('finance', () => {
  const finance = (month: string): Finance => ({
    month, timezone: 'America/Sao_Paulo',
    days: [{ date: `${month}-03`, completed: 2, revenue_cents: 15000, expected_cents: 0, deposits_cents: 3000, no_show: 1, canceled: 0 }],
    totals: { date: '', completed: 2, revenue_cents: 15000, expected_cents: 8000, deposits_cents: 3000, no_show: 1, canceled: 0 },
    ticket_cents: 7500, unpriced: 1, pending_deposit_cents: 2000,
    months: [{ month, completed: 2, revenue_cents: 15000 }],
    services: [{ id: id(30), name: 'Corte', completed: 2, revenue_cents: 15000 }],
    professionals: [{ id: id(31), name: 'Bia', completed: 2, revenue_cents: 15000 }],
    deposits: [{ appointment_id: id(32), client_name: 'Carla', service_name: 'Corte', start: `${month}-03T13:00:00Z`, paid_at: `${month}-01T13:00:00Z`, amount_cents: 3000 }],
  })
  it('shows totals for the owner and downloads the month spreadsheet', async () => {
    const months: string[] = []
    const fetch = network(url => {
      if (url.pathname === '/api/v1/me') return json(session)
      if (url.pathname === '/api/v1/businesses') return json({ items: [salon] })
      if (url.pathname.endsWith('/finance')) { months.push(url.searchParams.get('month')!); return json(finance(url.searchParams.get('month')!)) }
      if (url.pathname.endsWith('/finance/export')) return new Response('﻿Data;Hora\n', { headers: { 'Content-Type': 'text/csv; charset=utf-8', 'X-Request-ID': 'growth' } })
      if (url.pathname === '/api/v1/invitations') return json({ items: [] })
      if (url.pathname === '/api/v1/notifications') return json({ pending: 0, items: [], as_of: '2026-11-25T12:00:00Z' })
      return undefined
    })
    URL.createObjectURL = vi.fn(() => 'blob:finance')
    URL.revokeObjectURL = vi.fn()
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    mount(`/businesses/${salon.id}/finance`)
    const kpis = await screen.findByText('Receita realizada')
    expect(kpis.closest('div')).toHaveTextContent(/150,00/)
    expect(screen.getByText(/1 atendimento concluído não tem preço/)).toBeVisible()
    fireEvent.click(screen.getByRole('button', { name: 'Mês anterior' }))
    await waitFor(() => expect(months).toHaveLength(2))
    expect(months[1]).toBe(shiftMonth(months[0]!, -1))
    fireEvent.click(screen.getByRole('button', { name: /Exportar planilha/ }))
    await waitFor(() => expect(click).toHaveBeenCalled())
    const exportCall = fetch.mock.calls.find(([input]) => String(input).includes('/finance/export'))
    expect(new URL(String(exportCall?.[0])).searchParams.get('month')).toBe(months[1])
  })
  it('is reserved to the owner', async () => {
    network(url => {
      if (url.pathname === '/api/v1/me') return json(session)
      if (url.pathname === '/api/v1/businesses') return json({ items: [{ ...salon, roles: ['organizer'] }] })
      if (url.pathname === '/api/v1/invitations') return json({ items: [] })
      if (url.pathname === '/api/v1/notifications') return json({ pending: 0, items: [], as_of: '2026-11-25T12:00:00Z' })
      return undefined
    })
    mount(`/businesses/${salon.id}/finance`)
    expect(await screen.findByRole('heading', { name: 'Somente a responsável' })).toBeVisible()
    const navigation = screen.getByRole('navigation', { name: 'Navegação do negócio' })
    expect(navigation).not.toHaveTextContent('Financeiro')
    expect(navigation).toHaveTextContent('Lista de espera')
  })
})
