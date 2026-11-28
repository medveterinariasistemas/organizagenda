import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { createQueryClient } from '../src/query'
import { currentMonth, monthLabel, parsePercent, percentText, shiftMonth } from '../src/api/prospecting'

const id = (n: number) => `00000000-0000-4000-8000-${String(n).padStart(12, '0')}`
const business = { id: id(1), name: 'Studio Bella', timezone: 'America/Sao_Paulo', active: true, version: 1 }
const session = { id: id(5), csrf_token: 'unit-csrf', expires_at: '2099-01-01T12:00:00Z',
  account: { id: id(6), name: 'Ana Souza', login: 'ana', active: true, administrator: false, password_change_required: false, version: 1 } }
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status,
  headers: { 'Content-Type': status >= 400 ? 'application/problem+json' : 'application/json', 'X-Request-ID': 'prospecting-unit' } })
const problem = (status: number, code: string) => json({ type: 'about:blank', title: 'Erro', status, code, request_id: 'prospecting-unit' }, status)
type Handler = (url: URL, init: RequestInit) => Response | undefined
function mount(path: string, roles: Array<'owner' | 'organizer'>, handler: Handler) {
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init = {}) => {
    const url = new URL(String(input))
    const result = handler(url, init)
    if (result) return result
    if (url.pathname.endsWith('/me')) return json(session)
    if (url.pathname === '/api/v1/businesses') return json({ items: [{ ...business, roles }] })
    if (url.pathname.endsWith('/appointments')) return json({ date: url.searchParams.get('date'), timezone: business.timezone, items: [] })
    if (/\/(professionals|services|clients|blocks)$/.test(url.pathname)) return json({ items: [] })
    throw new Error(`Unexpected API path ${url.pathname}`)
  })
  render(<QueryClientProvider client={createQueryClient()}><MemoryRouter initialEntries={[path]}><App /></MemoryRouter></QueryClientProvider>)
  return fetch
}
afterEach(() => { vi.restoreAllMocks() })

const at = '2026-11-20T12:00:00Z'
const lead = (n: number, stage: string, extra: Record<string, unknown> = {}) => ({
  id: id(300 + n), business_id: business.id, name: `Lead ${n}`, source: 'instagram', stage, next_step: '', next_step_on: null, notes: '',
  lost_reason: '', client_id: null, created_by: id(6), created_by_name: 'Ana Souza', created_at: at, updated_at: at, converted_at: null, version: 1, ...extra,
})
const board = (items: ReturnType<typeof lead>[]) => ({ columns: ['contact', 'interested', 'booked', 'lost'].map(stage => {
  const column = items.filter(item => item.stage === stage)
  return { stage, total: column.length, items: column }
}) })
const metrics = (overrides: Record<string, number> = {}) => ({ created: 0, created_completed: 0, created_canceled: 0, reactivations: 0,
  leads_created: 0, leads_converted: 0, revenue_cents: 0, expected_cents: 0, unpriced: 0, commission_cents: 0, fee_due_cents: 0,
  business_revenue_cents: 0, ...overrides })

describe('prospecting helpers', () => {
  it('formats months and commission percentages', () => {
    expect(shiftMonth('2026-01', -1)).toBe('2025-12')
    expect(shiftMonth('2026-12', 1)).toBe('2027-01')
    expect(monthLabel('2026-11')).toBe('Novembro de 2026')
    expect(currentMonth('America/Sao_Paulo', new Date('2026-12-01T02:00:00Z'))).toBe('2026-11')
    expect(parsePercent('12,5')).toBe(1250)
    expect(parsePercent('100')).toBe(10000)
    expect(parsePercent('100,01')).toBeNull()
    expect(parsePercent('1,234')).toBeNull()
    expect(percentText(1250)).toBe('12,5%')
  })
})

describe('lead funnel', () => {
  it('shows the four stages, flags late next steps and creates a lead with a normalized phone', async () => {
    const posts: unknown[] = []
    mount(`/businesses/${business.id}/prospecting`, ['organizer'], (url, init) => {
      if (!url.pathname.endsWith('/leads')) return undefined
      if (init.method === 'POST') {
        posts.push(JSON.parse(String(init.body)))
        expect(new Headers(init.headers).get('X-CSRF-Token')).toBe('unit-csrf')
        return json(lead(9, 'contact', { name: 'Maria' }), 201)
      }
      return json(board([lead(1, 'contact', { next_step: 'Mandar preços', next_step_on: '2020-01-02' }), lead(2, 'interested'),
        lead(3, 'booked', { client_id: id(100), converted_at: at }), lead(4, 'lost', { lost_reason: 'Achou caro' })]))
    })
    for (const name of ['Contato', 'Interessado', 'Agendou', 'Perdido']) expect(await screen.findByRole('heading', { name: new RegExp(`^${name}`) })).toBeVisible()
    const summary = screen.getByLabelText('Resumo do funil')
    expect(within(summary).getByText('Próximos passos atrasados').nextSibling).toHaveTextContent('1')
    expect(within(summary).getByText('Taxa de conversão').nextSibling).toHaveTextContent('25%')
    expect(screen.getByText(/Atrasado/)).toBeVisible()
    expect(screen.getByText('Motivo: Achou caro')).toBeVisible()

    fireEvent.click(screen.getByRole('button', { name: 'Novo lead' }))
    const form = await screen.findByRole('form', { name: 'Cadastrar lead' })
    fireEvent.click(within(form).getByRole('button', { name: 'Cadastrar lead' }))
    expect(screen.getByText('Informe o nome.')).toBeVisible()
    fireEvent.change(within(form).getByLabelText('Nome'), { target: { value: 'Maria' } })
    fireEvent.change(within(form).getByLabelText('Telefone (opcional)'), { target: { value: '(27) 9' } })
    fireEvent.click(within(form).getByRole('button', { name: 'Cadastrar lead' }))
    expect(screen.getByText(/Use DDD e número/)).toBeVisible()
    fireEvent.change(within(form).getByLabelText('Telefone (opcional)'), { target: { value: '(27) 99800-1234' } })
    fireEvent.change(within(form).getByLabelText('Origem'), { target: { value: 'referral' } })
    fireEvent.change(within(form).getByLabelText('Próximo passo'), { target: { value: 'Ligar sexta' } })
    fireEvent.click(within(form).getByRole('button', { name: 'Cadastrar lead' }))
    await screen.findByText('Lead cadastrado.')
    expect(posts).toEqual([{ name: 'Maria', source: 'referral', stage: 'contact', phone: '+5527998001234', next_step: 'Ligar sexta' }])
  })

  it('converts a lead and opens the agenda with the client selected', async () => {
    const converts: unknown[] = []
    mount(`/businesses/${business.id}/prospecting`, ['organizer'], (url, init) => {
      if (url.pathname.endsWith('/convert')) {
        converts.push(JSON.parse(String(init.body)))
        return json({ lead: lead(2, 'booked', { client_id: id(100), converted_at: at, version: 2 }),
          client: { id: id(100), business_id: business.id, name: 'Lead 2', version: 1, destination_version: 1 }, client_created: true })
      }
      if (url.pathname.endsWith('/leads')) return json(board([lead(2, 'interested')]))
      return undefined
    })
    fireEvent.click(await screen.findByRole('button', { name: /^Lead 2, Interessado/ }))
    fireEvent.click(await screen.findByRole('button', { name: 'Converter em cliente e agendar' }))
    expect(await screen.findByLabelText('Cliente do agendamento')).toHaveValue(id(100))
    expect(screen.getByRole('option', { name: 'Lead 2 (selecionada)' })).toBeInTheDocument()
    expect(converts).toEqual([{ expected_version: 1 }])
  })

  it('explains a lead that already became a client', async () => {
    mount(`/businesses/${business.id}/prospecting`, ['owner'], (url, init) => {
      if (url.pathname.includes('/leads/') && init.method === 'PATCH') return problem(409, 'lead_state_conflict')
      if (url.pathname.endsWith('/leads')) return json(board([lead(1, 'contact')]))
      return undefined
    })
    fireEvent.click(await screen.findByRole('button', { name: /^Lead 1, Contato/ }))
    fireEvent.click(await screen.findByRole('button', { name: 'Marcar como perdido' }))
    fireEvent.click(screen.getByRole('button', { name: 'Confirmar perda' }))
    expect(await screen.findByText('Este lead já virou cliente e não muda mais de etapa.')).toBeVisible()
  })
})

describe('organizer results', () => {
  const month = currentMonth('America/Sao_Paulo')
  it('lets the owner see each organizer and set fee and commission', async () => {
    const puts: unknown[] = []
    mount(`/businesses/${business.id}/results`, ['owner'], (url, init) => {
      if (url.pathname.includes('/organizer-terms/')) { puts.push(JSON.parse(String(init.body))); return json({ monthly_fee_cents: 30000, commission_bps: 1250, version: 1 }) }
      if (!url.pathname.endsWith('/organizer-results')) return undefined
      expect(url.searchParams.get('month')).toBe(month)
      return json({ month, timezone: business.timezone, can_edit_terms: true, generated_at: at, items: [
        { account_id: id(41), account_name: 'Bruna', terms: { monthly_fee_cents: 0, commission_bps: 0, version: 0 },
          metrics: metrics({ created: 5, created_completed: 1, revenue_cents: 12000, business_revenue_cents: 48000, unpriced: 1 }) }] })
    })
    const card = (await screen.findByRole('heading', { name: 'Bruna' })).closest('li')!
    expect(within(card).getByText('25% da receita realizada do negócio')).toBeVisible()
    expect(within(card).getByText('1 realizado · 0 cancelados')).toBeVisible()
    expect(within(card).getByText(/1 atendimento realizado está sem preço/)).toBeVisible()
    fireEvent.click(within(card).getByRole('button', { name: 'Definir mensalidade e comissão' }))
    const form = within(card).getByRole('form', { name: 'Mensalidade e comissão de Bruna' })
    fireEvent.change(within(form).getByLabelText('Comissão (%)'), { target: { value: '120' } })
    fireEvent.click(within(form).getByRole('button', { name: 'Salvar valores' }))
    expect(within(form).getByText('Use de 0 a 100, com até duas casas.')).toBeVisible()
    fireEvent.change(within(form).getByLabelText('Mensalidade (R$)'), { target: { value: '300,00' } })
    fireEvent.change(within(form).getByLabelText('Comissão (%)'), { target: { value: '12,5' } })
    fireEvent.click(within(form).getByRole('button', { name: 'Salvar valores' }))
    await screen.findByText('Valores de Bruna salvos.')
    expect(puts).toEqual([{ monthly_fee_cents: 30000, commission_bps: 1250, expected_version: 0 }])
  })

  it('shows organizers only their own result, without editing', async () => {
    mount(`/businesses/${business.id}/results`, ['organizer'], url => url.pathname.endsWith('/organizer-results')
      ? json({ month, timezone: business.timezone, can_edit_terms: false, generated_at: at, items: [
        { account_id: id(6), account_name: 'Ana Souza', terms: { monthly_fee_cents: 20000, commission_bps: 1000, version: 3 },
          metrics: metrics({ revenue_cents: 50000, commission_cents: 5000, fee_due_cents: 25000 }) }] })
      : undefined)
    expect(await screen.findByRole('heading', { name: 'Meu resultado neste negócio' })).toBeVisible()
    expect((await screen.findByText(/de mensalidade/)).textContent?.replace(/\s/g, ' ')).toBe('R$ 200,00 de mensalidade + R$ 50,00 de comissão (10% de R$ 500,00)')
    expect(screen.queryByRole('button', { name: /mensalidade e comissão/ })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Mês anterior' }))
    await waitFor(() => expect(screen.getByText(monthLabel(shiftMonth(month, -1)))).toBeVisible())
    expect(screen.getByRole('button', { name: 'Próximo mês' })).toBeEnabled()
  })

  it('totals what the organizer has to receive across businesses', async () => {
    mount('/resultados', ['organizer'], url => url.pathname === '/api/v1/my-results'
      ? json({ month, totals: metrics({ fee_due_cents: 76200, revenue_cents: 412000, created: 46 }), items: [
        { ...business, roles: ['organizer'], terms: { monthly_fee_cents: 35000, commission_bps: 1000, version: 2 },
          metrics: metrics({ fee_due_cents: 76200, commission_cents: 41200, revenue_cents: 412000, created: 46, created_completed: 31 }) }] })
      : undefined)
    const totals = await screen.findByLabelText('Totais do mês')
    expect(within(totals).getByText('A receber no mês').nextSibling?.textContent?.replace(/\s/g, ' ')).toBe('R$ 762,00')
    const row = screen.getByRole('link', { name: 'Studio Bella' }).closest('tr')!
    expect(row).toHaveTextContent('31 realizados')
    expect(screen.getByRole('link', { name: 'Studio Bella' })).toHaveAttribute('href', `/businesses/${business.id}/results`)
  })
})
