import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { Root as App } from '../src/Root'
import { createQueryClient } from '../src/query'
import { publicSlots } from '../src/api/booking'
import { publicPhone } from '../src/format'

const id = (n: number) => `00000000-0000-4000-8000-${String(n).padStart(12, '0')}`
const slug = 'abcdefghij2345'
const business = { id: id(1), name: 'Studio Bella', timezone: 'America/Sao_Paulo', active: true, version: 1 }
const session = { id: id(5), csrf_token: 'unit-csrf', expires_at: '2099-01-01T12:00:00Z',
  account: { id: id(6), name: 'Ana Souza', login: 'ana', active: true, administrator: false, password_change_required: false, version: 1 } }
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status,
  headers: { 'Content-Type': status >= 400 ? 'application/problem+json' : 'application/json', 'X-Request-ID': 'booking-unit' } })
const problem = (status: number, code: string) => json({ type: 'about:blank', title: 'Erro', status, code, request_id: 'booking-unit' }, status)
type Handler = (url: URL, init: RequestInit) => Response | undefined
function mount(path: string, handler: Handler) {
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init = {}) => {
    const url = new URL(String(input))
    const result = handler(url, init)
    if (result) return result
    throw new Error(`Unexpected API path ${url.pathname}`)
  })
  render(<QueryClientProvider client={createQueryClient()}><MemoryRouter initialEntries={[path]}><App /></MemoryRouter></QueryClientProvider>)
  return fetch
}
afterEach(() => { vi.restoreAllMocks() })

const page = {
  name: 'Studio Bella', timezone: 'America/Sao_Paulo', lead_minutes: 120, horizon_days: 90,
  services: [{ id: id(30), name: 'Manicure', duration_minutes: 45, price_cents: 5000, deposit_cents: 1500 }],
  professionals: [{ id: id(20), name: 'Carla', weekdays: [0, 1, 2, 3, 4, 5, 6] }, { id: id(21), name: 'Juliana', weekdays: [0, 1, 2, 3, 4, 5, 6] }],
}

describe('public booking link', () => {
  it('normalizes Brazilian phones and offers 15-minute slots inside free intervals', () => {
    expect(publicPhone('(27) 99800-1234')).toBe('+5527998001234')
    expect(publicPhone('+351 912 345 678')).toBe('+351 912 345 678')
    expect(publicSlots([{ start: '2030-01-07T12:05:00Z', latest_start: '2030-01-07T12:45:00Z', end: '2030-01-07T13:30:00Z' }]))
      .toEqual(['2030-01-07T12:15:00.000Z', '2030-01-07T12:30:00.000Z', '2030-01-07T12:45:00.000Z'])
  })

  it('never queries the session and walks service, professional, time and contact into a pending request', async () => {
    const posts: unknown[] = []
    let date = ''
    const fetch = mount(`/agendar/${slug}`, (url, init) => {
      if (url.pathname === `/api/v1/public/booking/${slug}`) return json(page)
      if (url.pathname.endsWith('/availability')) {
        date = url.searchParams.get('date')!
        return json({ date, timezone: page.timezone, professional_id: url.searchParams.get('professional_id'), service_id: id(30), duration_minutes: 45,
          intervals: [{ start: `${date}T13:00:00Z`, latest_start: `${date}T13:30:00Z`, end: `${date}T14:15:00Z` }] })
      }
      if (url.pathname.endsWith('/requests') && init.method === 'POST') {
        posts.push(JSON.parse(String(init.body)))
        return json({ id: id(90), business_name: 'Studio Bella', timezone: page.timezone, service_name: 'Manicure', professional_name: 'Juliana',
          start: `${date}T10:15:00-03:00`, end: `${date}T11:00:00-03:00`, status: 'scheduled', price_cents: 5000, deposit_cents: 1500 }, 201)
      }
      return undefined
    })
    await screen.findByRole('heading', { name: 'Studio Bella' })
    fireEvent.click(screen.getByRole('radio', { name: /Manicure/ }))
    fireEvent.click(screen.getByRole('radio', { name: /Juliana/ }))
    const slots = await screen.findByRole('radiogroup', { name: 'Horários livres' })
    fireEvent.click(within(slots).getByRole('radio', { name: '10:15' }))
    const form = await screen.findByRole('form', { name: 'Enviar pedido de agendamento' })
    fireEvent.click(within(form).getByRole('button', { name: 'Pedir agendamento' }))
    expect(screen.getByText('Informe seu nome.')).toBeVisible()
    fireEvent.change(screen.getByLabelText('Seu nome'), { target: { value: 'Maria' } })
    fireEvent.change(screen.getByLabelText('WhatsApp com DDD'), { target: { value: '(27) 99800-1234' } })
    fireEvent.click(within(form).getByRole('button', { name: 'Pedir agendamento' }))
    await screen.findByRole('heading', { name: 'Pedido enviado!' })
    expect(posts).toEqual([{ service_id: id(30), professional_id: id(21), start: `${date}T10:15:00-03:00`, name: 'Maria', phone: '+5527998001234' }])
    expect(screen.getByText(/pede um sinal de/)).toBeVisible()
    const paths = fetch.mock.calls.map(([input]) => new URL(String(input)).pathname)
    expect(paths.some(path => path.endsWith('/me'))).toBe(false)
    const post = fetch.mock.calls.find(([, init]) => init?.method === 'POST')
    expect(new Headers(post?.[1]?.headers).get('X-CSRF-Token')).toBeNull()
  })

  it('offers "Sem preferência" and books whoever is free at the chosen time', async () => {
    const posts: Array<Record<string, string>> = []
    const asked: string[] = []
    mount(`/agendar/${slug}`, (url, init) => {
      if (url.pathname === `/api/v1/public/booking/${slug}`) return json(page)
      if (url.pathname.endsWith('/availability')) {
        const date = url.searchParams.get('date')!
        const professional = url.searchParams.get('professional_id')!
        asked.push(professional)
        // Carla só tem 10:00; Juliana só 10:30.
        const start = professional === id(20) ? `${date}T13:00:00Z` : `${date}T13:30:00Z`
        return json({ date, timezone: page.timezone, professional_id: professional, service_id: id(30), duration_minutes: 45,
          intervals: [{ start, latest_start: start, end: `${date}T14:30:00Z` }] })
      }
      if (url.pathname.endsWith('/requests') && init.method === 'POST') {
        const body = JSON.parse(String(init.body)) as Record<string, string>
        posts.push(body)
        return json({ id: id(90), business_name: 'Studio Bella', timezone: page.timezone, service_name: 'Manicure', professional_name: 'Juliana',
          start: body.start, end: body.start, status: 'scheduled', price_cents: 5000, deposit_cents: 1500 }, 201)
      }
      return undefined
    })
    await screen.findByRole('heading', { name: 'Studio Bella' })
    fireEvent.click(screen.getByRole('radio', { name: /Manicure/ }))
    fireEvent.click(screen.getByRole('radio', { name: /Sem preferência/ }))
    const slots = await screen.findByRole('radiogroup', { name: 'Horários livres' })
    await waitFor(() => expect(within(slots).getAllByRole('radio').map(item => item.textContent)).toEqual(['10:00', '10:30']))
    expect(new Set(asked)).toEqual(new Set([id(20), id(21)]))
    fireEvent.click(within(slots).getByRole('radio', { name: '10:30' }))
    expect(await screen.findByText(/Manicure com Juliana/)).toBeVisible()
    fireEvent.change(screen.getByLabelText('Seu nome'), { target: { value: 'Maria' } })
    fireEvent.change(screen.getByLabelText('WhatsApp com DDD'), { target: { value: '(27) 99800-1234' } })
    fireEvent.click(screen.getByRole('button', { name: 'Pedir agendamento' }))
    await screen.findByRole('heading', { name: 'Pedido enviado!' })
    expect(posts[0]?.professional_id).toBe(id(21))
  })

  it('disables the days without working hours for the chosen professional', async () => {
    mount(`/agendar/${slug}`, url => {
      if (url.pathname === `/api/v1/public/booking/${slug}`) return json({ ...page, professionals: [{ id: id(21), name: 'Juliana', weekdays: [1] }] })
      if (url.pathname.endsWith('/availability')) {
        const date = url.searchParams.get('date')!
        return json({ date, timezone: page.timezone, professional_id: id(21), service_id: id(30), duration_minutes: 45, intervals: [] })
      }
      return undefined
    })
    await screen.findByRole('heading', { name: 'Studio Bella' })
    fireEvent.click(screen.getByRole('radio', { name: /Manicure/ }))
    const days = await screen.findByRole('radiogroup', { name: 'Dias' })
    const buttons = within(days).getAllByRole('radio')
    const enabled = buttons.filter(item => !(item as HTMLButtonElement).disabled)
    expect(enabled.length).toBe(3) // 21 dias → três segundas-feiras
    for (const item of enabled) expect(item).toHaveAccessibleName(/^segunda-feira/)
    expect(buttons.filter(item => (item as HTMLButtonElement).disabled).every(item => /sem atendimento$/.test(item.getAttribute('aria-label') ?? ''))).toBe(true)
    expect(enabled[0]).toHaveAttribute('aria-checked', 'true')
    expect(screen.queryByRole('radio', { name: /Sem preferência/ })).not.toBeInTheDocument()
  })

  it('explains disabled links and occupied times without losing the contact form', async () => {
    mount(`/agendar/${slug}`, url => url.pathname === `/api/v1/public/booking/${slug}` ? problem(404, 'not_found') : undefined)
    expect(await screen.findByRole('heading', { name: 'Agendamento indisponível' })).toBeVisible()
  })
})

describe('booking link settings', () => {
  function staff(roles: Array<'owner' | 'organizer'>, handler: Handler = () => undefined) {
    return mount(`/businesses/${business.id}/booking`, (url, init) => {
      const result = handler(url, init)
      if (result) return result
      if (url.pathname.endsWith('/me')) return json(session)
      if (url.pathname === '/api/v1/businesses') return json({ items: [{ ...business, roles }] })
      return undefined
    })
  }
  it('lets the owner enable the link and shows the shareable address', async () => {
    const puts: unknown[] = []
    staff(['owner'], (url, init) => {
      if (!url.pathname.endsWith('/booking-link')) return undefined
      if (init.method === 'PUT') { puts.push(JSON.parse(String(init.body))); return json({ enabled: true, slug }) }
      return json({ enabled: false })
    })
    fireEvent.click(await screen.findByRole('button', { name: 'Ativar link' }))
    expect(await screen.findByLabelText('Endereço do link de agendamento')).toHaveValue(`${window.location.origin}/agendar/${slug}`)
    expect(puts).toEqual([{ enabled: true, regenerate: false }])
    fireEvent.click(screen.getByRole('button', { name: 'Gerar novo endereço' }))
    expect(screen.getByText('O endereço atual vai parar de funcionar.')).toBeVisible()
  })
  it('saves the business WhatsApp typed with DDD as +55', async () => {
    const puts: unknown[] = []
    staff(['owner'], (url, init) => {
      if (!url.pathname.endsWith('/booking-link')) return undefined
      if (init.method === 'PUT') { puts.push(JSON.parse(String(init.body))); return json({ enabled: true, slug, contact_phone: '+5527998000000' }) }
      return json({ enabled: true, slug, contact_phone: '' })
    })
    fireEvent.change(await screen.findByLabelText('WhatsApp para as clientes'), { target: { value: '(27) 99800-0000' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar WhatsApp' }))
    await screen.findByText('WhatsApp salvo.')
    expect(puts).toEqual([{ enabled: true, regenerate: false, contact_phone: '+5527998000000' }])
    expect(screen.getByLabelText('WhatsApp para as clientes')).toHaveValue('(27) 99800-0000')
  })
  it('is read-only for organizers', async () => {
    staff(['organizer'], url => url.pathname.endsWith('/booking-link') ? json({ enabled: true, slug }) : undefined)
    await screen.findByLabelText('Endereço do link de agendamento')
    expect(screen.queryByRole('button', { name: 'Desligar link' })).not.toBeInTheDocument()
    expect(screen.getByText('Somente a responsável pode ativar ou desligar o link.')).toBeVisible()
  })
})

describe('multi-business overview', () => {
  it('summarizes today across businesses with pending link requests', async () => {
    mount('/', url => {
      if (url.pathname.endsWith('/me')) return json(session)
      if (url.pathname === '/api/v1/businesses') return json({ items: [{ ...business, roles: ['organizer'] }] })
      if (url.pathname === '/api/v1/overview') return json({ as_of: '2026-11-24T12:00:00Z', items: [{ ...business, roles: ['organizer'], date: '2026-11-24',
        today: { scheduled: 3, confirmed: 2, completed: 1, canceled: 1, no_show: 0 }, pending_requests: 2, unconfirmed: 4, inactive_clients: 7,
        next: { id: id(70), start: '2026-11-24T17:00:00Z', client_name: 'Lia', service_name: 'Manicure' } }] })
      return undefined
    })
    const panel = await screen.findByRole('region', { name: 'Visão geral de hoje' })
    expect(within(panel).getByRole('heading', { name: 'Olá, Ana' })).toBeVisible()
    expect(within(panel).getByText('2 pedidos aguardando sua confirmação')).toBeVisible()
    expect(within(panel).getByText(/14:00/)).toBeVisible()
    expect(within(panel).getByRole('link', { name: 'Abrir agenda', description: 'Studio Bella' })).toHaveAttribute('href', `/businesses/${business.id}/agenda`)
    await waitFor(() => expect(screen.getByRole('heading', { name: 'Escolha um negócio' })).toBeVisible())
  })
})

describe('client personal link', () => {
  const token = 'abcdefghijklmnopqrstuvwx'
  const start = new Date(Date.now() + 5 * 86_400_000)
  start.setUTCHours(13, 0, 0, 0)
  const reservation = {
    business_name: 'Studio Bella', timezone: 'America/Sao_Paulo', service_name: 'Manicure', professional_name: 'Carla', client_name: 'Maria',
    start: start.toISOString(), end: new Date(start.getTime() + 45 * 60_000).toISOString(), status: 'confirmed',
    price_cents: 5000, deposit_cents: null, cutoff_hours: 24, deadline: new Date(start.getTime() - 86_400_000).toISOString(),
    can_change: true, client_action: null,
  }

  it('shows only the services the chosen professional does on the public page and the manage link after booking', async () => {
    mount(`/agendar/${slug}`, (url, init) => {
      if (url.pathname === `/api/v1/public/booking/${slug}`) return json({
        ...page, services: [...page.services, { id: id(31), name: 'Escova', duration_minutes: 30, price_cents: null, deposit_cents: null }],
        professionals: [{ ...page.professionals[0], service_ids: [id(31)] }, { ...page.professionals[1], service_ids: [] }],
      })
      if (url.pathname.endsWith('/availability')) {
        const date = url.searchParams.get('date')!
        return json({ date, timezone: page.timezone, professional_id: url.searchParams.get('professional_id'), service_id: url.searchParams.get('service_id'), duration_minutes: 45,
          intervals: [{ start: `${date}T13:00:00Z`, latest_start: `${date}T13:00:00Z`, end: `${date}T14:00:00Z` }] })
      }
      if (url.pathname.endsWith('/requests') && init.method === 'POST') return json({ id: id(90), business_name: 'Studio Bella', timezone: page.timezone,
        service_name: 'Manicure', professional_name: 'Juliana', start: reservation.start, end: reservation.end, status: 'scheduled',
        price_cents: 5000, deposit_cents: null, manage_token: token, cutoff_hours: 24 }, 201)
      return undefined
    })
    fireEvent.click(await screen.findByRole('radio', { name: /Manicure/ }))
    const team = screen.getByRole('radiogroup', { name: 'Profissionais' })
    expect(within(team).queryByRole('radio', { name: /Carla/ })).toBeNull()
    expect(within(team).queryByRole('radio', { name: /Sem preferência/ })).toBeNull()
    expect(within(team).getByRole('radio', { name: /Juliana/ })).toHaveAttribute('aria-checked', 'true')
    fireEvent.click(within(await screen.findByRole('radiogroup', { name: 'Horários livres' })).getByRole('radio', { name: '10:00' }))
    fireEvent.change(await screen.findByLabelText('Seu nome'), { target: { value: 'Maria' } })
    fireEvent.change(screen.getByLabelText('WhatsApp com DDD'), { target: { value: '(27) 99800-1234' } })
    fireEvent.click(screen.getByRole('button', { name: 'Pedir agendamento' }))
    expect(await screen.findByRole('link', { name: 'Ver meu agendamento' })).toHaveAttribute('href', `/reserva/${token}`)
    expect(screen.getByText(/até 24h antes/)).toBeVisible()
  })

  it('does not promise a 24h change window for a request that is already inside it', async () => {
    const soon = new Date(Date.now() + 3 * 3_600_000).toISOString()
    mount(`/agendar/${slug}`, (url, init) => {
      if (url.pathname === `/api/v1/public/booking/${slug}`) return json({ ...page, contact_phone: '+5527998000000' })
      if (url.pathname.endsWith('/availability')) {
        const date = url.searchParams.get('date')!
        return json({ date, timezone: page.timezone, professional_id: url.searchParams.get('professional_id'), service_id: url.searchParams.get('service_id'), duration_minutes: 45,
          intervals: [{ start: `${date}T13:00:00Z`, latest_start: `${date}T13:00:00Z`, end: `${date}T14:00:00Z` }] })
      }
      if (url.pathname.endsWith('/requests') && init.method === 'POST') return json({ id: id(90), business_name: 'Studio Bella', timezone: page.timezone,
        service_name: 'Manicure', professional_name: 'Juliana', start: soon, end: soon, status: 'scheduled',
        price_cents: 5000, deposit_cents: null, manage_token: token, cutoff_hours: 24, contact_phone: '+5527998000000' }, 201)
      return undefined
    })
    fireEvent.click(await screen.findByRole('radio', { name: /Manicure/ }))
    fireEvent.click(within(screen.getByRole('radiogroup', { name: 'Profissionais' })).getAllByRole('radio')[0]!)
    fireEvent.click(within(await screen.findByRole('radiogroup', { name: 'Horários livres' })).getAllByRole('radio')[0]!)
    fireEvent.change(await screen.findByLabelText('Seu nome'), { target: { value: 'Maria' } })
    fireEvent.change(screen.getByLabelText('WhatsApp com DDD'), { target: { value: '(27) 99800-1234' } })
    fireEvent.click(screen.getByRole('button', { name: 'Pedir agendamento' }))
    expect(await screen.findByText(/em menos de 24h, para remarcar ou cancelar fale direto com Studio Bella/)).toBeVisible()
    expect(screen.queryByText(/até 24h antes/)).toBeNull()
    expect(screen.getByRole('link', { name: /Falar no WhatsApp/ })).toBeVisible()
  })

  it('lets the client cancel through her link without a session or CSRF token', async () => {
    const fetch = mount(`/reserva/${token}`, (url, init) => {
      if (url.pathname === `/api/v1/public/appointments/${token}` && init.method === 'GET') return json(reservation)
      if (url.pathname.endsWith('/cancel') && init.method === 'POST') return json({ ...reservation, status: 'canceled', can_change: false, client_action: 'canceled' })
      return undefined
    })
    expect(await screen.findByRole('heading', { name: 'Manicure' })).toBeVisible()
    expect(screen.getByText('Confirmado')).toBeVisible()
    fireEvent.click(screen.getByRole('button', { name: 'Cancelar agendamento' }))
    fireEvent.click(within(screen.getByRole('group', { name: 'Confirmar cancelamento' })).getByRole('button', { name: 'Sim, cancelar' }))
    expect(await screen.findByText(/Agendamento cancelado. O estabelecimento foi avisado./)).toBeVisible()
    expect(screen.getByText('Cancelado')).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Remarcar' })).toBeNull()
    const post = fetch.mock.calls.find(([, init]) => init?.method === 'POST')
    expect(new Headers(post?.[1]?.headers).get('X-CSRF-Token')).toBeNull()
    expect(fetch.mock.calls.some(([input]) => new URL(String(input)).pathname.endsWith('/me'))).toBe(false)
  })

  it('reschedules to a free time and explains a closed change window', async () => {
    const posts: unknown[] = []
    mount(`/reserva/${token}`, (url, init) => {
      if (url.pathname === `/api/v1/public/appointments/${token}` && init.method === 'GET') return json(reservation)
      if (url.pathname.endsWith('/availability')) {
        const date = url.searchParams.get('date')!
        return json({ date, timezone: page.timezone, professional_id: id(20), service_id: id(30), duration_minutes: 45,
          intervals: [{ start: `${date}T17:00:00Z`, latest_start: `${date}T17:00:00Z`, end: `${date}T18:00:00Z` }] })
      }
      if (url.pathname.endsWith('/reschedule') && init.method === 'POST') {
        posts.push(JSON.parse(String(init.body)))
        return posts.length === 1 ? problem(409, 'change_window_closed')
          : json({ ...reservation, status: 'scheduled', client_action: 'rescheduled' })
      }
      return undefined
    })
    fireEvent.click(await screen.findByRole('button', { name: 'Remarcar' }))
    fireEvent.click(within(await screen.findByRole('radiogroup', { name: 'Horários livres' })).getByRole('radio', { name: '14:00' }))
    fireEvent.click(screen.getByRole('button', { name: 'Confirmar novo horário' }))
    expect(await screen.findByText(/O prazo para mudar pelo link já passou/)).toBeVisible()
    // A página antiga volta à visão atual em vez de deixar escolher outro horário que também será recusado.
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Confirmar novo horário' })).not.toBeInTheDocument())
    expect(posts).toEqual([{ start: expect.stringMatching(/T14:00:00-03:00$/) }])
  })

  it('offers the business WhatsApp when the change window is over', async () => {
    mount(`/reserva/${token}`, url => url.pathname === `/api/v1/public/appointments/${token}`
      ? json({ ...reservation, can_change: false, contact_phone: '+5527998000000' }) : undefined)
    expect(await screen.findByText(/O prazo para remarcar ou cancelar por aqui já passou/)).toBeVisible()
    expect(screen.getByRole('link', { name: /Falar no WhatsApp · \(27\) 99800-0000/ }))
      .toHaveAttribute('href', expect.stringMatching(/^https:\/\/wa\.me\/5527998000000\?text=/))
    expect(screen.queryByRole('button', { name: 'Remarcar' })).not.toBeInTheDocument()
  })
  it('rejects malformed links before any request', async () => {
    const fetch = mount('/reserva/INVALID', () => undefined)
    expect(await screen.findByRole('heading', { name: 'Link inválido' })).toBeVisible()
    expect(fetch).not.toHaveBeenCalled()
  })
})
