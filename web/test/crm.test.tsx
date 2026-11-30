import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { periodPresets } from '../src/format'
import { describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { createQueryClient } from '../src/query'
import { businessDate } from '../src/api/agenda'
import { isAttendance, isDate, isDays, isIndicators, isSegmentPage } from '../src/api/crm'

const bid = '00000000-0000-4000-8000-000000000001'
const id = '00000000-0000-4000-8000-000000000002'
const sid = '00000000-0000-4000-8000-000000000003'
const timezone = 'America/Sao_Paulo'
const client = { id, business_id: bid, name: 'Lia', phone: '+5511999999999', version: 1, destination_version: 1,
  has_completed_attendance: true, last_visit: '2025-01-15T13:00:00Z', last_appointment_id: sid }
const noHistory = { ...client, id: sid, name: 'Eva', has_completed_attendance: false, last_visit: null, last_appointment_id: null }
const counts = { scheduled: 2, confirmed: 1, completed: 3, canceled: 4, no_show: 5 }
const json = (v: unknown) => new Response(JSON.stringify(v), { headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'crm-unit' } })
type Handler = (url: URL) => Response | undefined
function mount(handler: Handler = () => undefined, route = 'crm', role: 'owner' | 'organizer' = 'organizer') {
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async input => {
    const url = new URL(String(input))
    const result = handler(url); if (result) return result
    if (url.pathname.endsWith('/me')) return json({ id: sid, csrf_token: 'csrf', expires_at: '2099-01-01T00:00:00Z',
      account: { id: sid, name: 'Ana', login: 'ana', administrator: false, password_change_required: false, active: true, version: 1 } })
    if (url.pathname === '/api/v1/businesses') return json({ items: [{ id: bid, name: 'Salão', timezone, active: true, version: 1, roles: [role] }] })
    if (url.pathname.endsWith('/services')) return json({ items: [{ id: sid, business_id: bid, name: 'Corte atual', active: false, version: 2, duration_minutes: 30 }] })
    if (url.pathname.endsWith('/client-segments')) return json({ timezone, as_of: '2026-01-01T13:00:00Z', items: [client, noHistory] })
    if (url.pathname.endsWith('/indicators')) return json({ from: url.searchParams.get('from'), to: url.searchParams.get('to'), timezone, counts,
      services: [{ service_id: sid, service_name: 'Corte atual', completed: 3 }] })
    if (url.pathname.endsWith('/clients')) return json({ items: [client, noHistory] })
    if (url.pathname.endsWith('/relationship')) return json({ ...client, client_id: id, timezone })
    if (url.pathname.endsWith('/consents')) return json({ client_id: id, destination: client.phone, destination_version: 1,
      permissions: ['campaign', 'reminder'].map(purpose => ({ purpose, state: 'not_granted', version: 0, last_event: null })) })
    return json({ items: [] })
  })
  render(<QueryClientProvider client={createQueryClient()}><MemoryRouter initialEntries={[`/businesses/${bid}/${route}`]}><App /></MemoryRouter></QueryClientProvider>)
  return fetch
}

describe('CRM guards', () => {
  it('requires explicit nulls for no history and complete references for a completed visit', () => {
    expect(isAttendance(client)).toBe(true)
    expect(isAttendance(noHistory)).toBe(true)
    expect(isAttendance({ ...noHistory, last_visit: client.last_visit })).toBe(false)
    expect(isAttendance({ ...client, last_appointment_id: null })).toBe(false)
  })
  it('validates positive int32 inactivity and real local dates', () => {
    for (const days of ['1', '2147483647']) expect(isDays(days)).toBe(true)
    for (const days of ['0', '-1', '1.5', '2147483648', '1e2', '']) expect(isDays(days)).toBe(false)
    expect(isDate('2024-02-29')).toBe(true)
    expect(isDate('2025-02-29')).toBe(false)
    expect(isDate('0000-01-01')).toBe(false)
    expect(businessDate(new Date('2025-01-16T02:00:00Z'), timezone)).toBe('2025-01-15')
  })
  it('requires all explicit nonnegative counts, service labels and response period', () => {
    const value = { from: '2025-01-15', to: '2025-01-16', timezone, counts, services: [] }
    expect(isIndicators(value)).toBe(true)
    expect(isIndicators({ ...value, counts: { completed: 1 } })).toBe(false)
    expect(isIndicators({ ...value, counts: { ...counts, canceled: -1 } })).toBe(false)
    expect(isIndicators({ ...value, to: value.from })).toBe(false)
    expect(isSegmentPage({ timezone, as_of: '2026-01-01T00:00:00Z', items: [client, noHistory] })).toBe(true)
  })
})
describe('CRM and operational indicators', () => {
  it('shows the owner the organizer area instead of CRM data', async () => {
    const fetch = mount(() => undefined, 'crm', 'owner')
    expect(await screen.findByText(/CRM, campanhas e WhatsApp ficam com a organizadora/)).toBeVisible()
    expect(screen.getByRole('link', { name: 'Com a organizadora' })).toHaveAttribute('aria-current', 'page')
    expect(fetch.mock.calls.some(([input]) => /client-segments|indicators/.test(String(input)))).toBe(false)
  })
  it.each(['organizer'] as const)('shows a completed visit to the %s without inferring either WhatsApp permission', async role => {
    const fetch = mount(() => undefined, 'crm', role)
    fireEvent.click(await screen.findByRole('button', { name: 'Ver perfil de Lia' }))
    const profile = await screen.findByRole('region', { name: 'Perfil da cliente' })
    expect(await within(profile).findByTitle('15/01/2025, 10:00')).toHaveTextContent(/^15\/01\/2025/)
    expect(await within(profile).findAllByText('Não autorizado')).toHaveLength(2)
    expect(within(profile).queryByText('Autorizado')).not.toBeInTheDocument()
    expect(fetch.mock.calls.every(([, init]) => !init?.method || init.method === 'GET')).toBe(true)
  })

  it.each([
    ['client-segments', 'server'], ['client-segments', 'timezone'],
    ['indicators', 'server'], ['indicators', 'period'],
  ] as const)('does not replace a failed %s %s read with an empty segment or zero counts and supports explicit retry', async (resource, failure) => {
    let fail = true
    const fetch = mount(url => {
      if (!url.pathname.endsWith(`/${resource}`) || !fail) return
      if (failure === 'server') return new Response(JSON.stringify({
        type: 'about:blank', title: 'Erro', code: 'internal_error', status: 500, request_id: 'crm-unit',
      }), { status: 500, headers: { 'Content-Type': 'application/problem+json', 'X-Request-ID': 'crm-unit' } })
      return resource === 'client-segments' ? json({ timezone: 'UTC', as_of: '2026-01-01T13:00:00Z', items: [client] }) :
        json({ from: '2025-01-15', to: '2025-01-16', timezone, counts, services: [] })
    })
    await screen.findByRole('alert')
    if (resource === 'client-segments') {
      expect(screen.queryByRole('button', { name: 'Ver perfil de Lia' })).not.toBeInTheDocument()
      expect(screen.queryByText('Nenhuma cliente no segmento')).not.toBeInTheDocument()
    } else {
      const panel = screen.getByRole('region', { name: 'Indicadores operacionais' })
      expect(within(panel).queryByText('Agendado')).not.toBeInTheDocument()
      expect(within(panel).queryByText('Nenhum atendimento concluído neste período.')).not.toBeInTheDocument()
    }
    fail = false
    fireEvent.click(screen.getByRole('button', { name: 'Tentar novamente' }))
    if (resource === 'client-segments') expect(await screen.findByRole('button', { name: 'Ver perfil de Lia' })).toBeVisible()
    else expect(await within(screen.getByRole('region', { name: 'Indicadores operacionais' })).findByText('Corte atual')).toBeVisible()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(fetch.mock.calls.every(([, init]) => !init?.method || init.method === 'GET')).toBe(true)
  })

  it('distinguishes latest visit from no-history and includes inactive consumed services', async () => {
    mount()
    await screen.findByText('Última visita concluída: 15/01/2025, 10:00')
    expect(screen.getByText('Sem atendimento concluído — fora da reativação por inatividade')).toBeVisible()
    expect(screen.getByRole('option', { name: 'Corte atual (inativo)' })).toBeInTheDocument()
    expect(screen.getByText(/Ex.: 30 para quem não volta há 30 dias ou mais/)).toBeVisible()
  })
  it('intersects service, inactivity and history filters without allowing nonpositive days', async () => {
    const fetch = mount()
    await screen.findByRole('button', { name: 'Ver perfil de Lia' })
    fireEvent.change(screen.getByLabelText('Serviço consumido'), { target: { value: sid } })
    fireEvent.change(screen.getByLabelText('Dias sem retornar'), { target: { value: '0' } })
    fireEvent.click(screen.getByRole('button', { name: 'Aplicar segmento' }))
    expect(screen.getByText('Informe um número inteiro de dias, a partir de 1.')).toBeVisible()
    fireEvent.change(screen.getByLabelText('Dias sem retornar'), { target: { value: '30' } })
    fireEvent.change(screen.getByLabelText('Histórico de atendimento'), { target: { value: 'completed' } })
    fireEvent.click(screen.getByRole('button', { name: 'Aplicar segmento' }))
    await waitFor(() => expect(fetch.mock.calls.some(([url]) => String(url).includes(`service_id=${sid}`) && String(url).includes('inactive_days=30') && String(url).includes('history=completed'))).toBe(true))
  })
  it('uses explicit history=none and renders an empty segment', async () => {
    mount(url => url.pathname.endsWith('/client-segments') && url.searchParams.get('history') === 'none' ?
      json({ timezone, as_of: '2026-01-01T00:00:00Z', items: [] }) : undefined)
    await screen.findByRole('button', { name: 'Ver perfil de Lia' })
    fireEvent.change(screen.getByLabelText('Histórico de atendimento'), { target: { value: 'none' } })
    fireEvent.click(screen.getByRole('button', { name: 'Aplicar segmento' }))
    await screen.findByText('Nenhuma cliente no segmento')
    expect(screen.queryByRole('button', { name: 'Ver perfil de Lia' })).not.toBeInTheDocument()
  })
  it('paginates segments and preserves all filters', async () => {
    mount(url => url.pathname.endsWith('/client-segments') ? json({ timezone, as_of: '2026-01-01T00:00:00Z',
      items: url.searchParams.has('cursor') ? [noHistory] : [client], ...(url.searchParams.has('cursor') ? {} : { next_cursor: 'next' }) }) : undefined)
    fireEvent.click(await screen.findByRole('button', { name: 'Mais clientes do segmento' }))
    await screen.findByRole('button', { name: 'Ver perfil de Eva' })
    expect(screen.getByRole('button', { name: 'Ver perfil de Lia' })).toBeVisible()
  })
  it('shows all current state counts and current service names for the queried local exclusive period', async () => {
    const fetch = mount()
    const panel = await screen.findByRole('region', { name: 'Indicadores operacionais' })
    await within(panel).findByText('Corte atual')
    for (const label of ['Agendado', 'Confirmado', 'Realizado', 'Cancelado', 'Não compareceu']) expect(within(panel).getByText(label)).toBeVisible()
    fireEvent.change(screen.getByLabelText('De'), { target: { value: '2025-01-15' } })
    fireEvent.change(screen.getByLabelText('Até'), { target: { value: '2025-01-14' } })
    fireEvent.click(screen.getByRole('button', { name: 'Consultar indicadores' }))
    expect(screen.getByText('A data final não pode ser antes da inicial.')).toBeVisible()
    // "Até" é inclusivo na tela; a API continua recebendo o limite exclusivo (dia seguinte).
    fireEvent.change(screen.getByLabelText('Até'), { target: { value: '2025-01-15' } })
    fireEvent.click(screen.getByRole('button', { name: 'Consultar indicadores' }))
    await waitFor(() => expect(fetch.mock.calls.some(([url]) => String(url).includes('from=2025-01-15&to=2025-01-16'))).toBe(true))
    await screen.findByText('Período: 15/01/2025 a 15/01/2025')
  })
  it('opens on the current month and switches periods with the quick buttons', async () => {
    const fetch = mount()
    const presets = periodPresets(businessDate(new Date(), timezone))
    const next = (day: string) => new Date(Date.parse(`${day}T12:00:00Z`) + 86_400_000).toISOString().slice(0, 10)
    const asked = (range: { from: string; to: string }) => fetch.mock.calls.some(([url]) => String(url).includes(`from=${range.from}&to=${next(range.to)}`))
    await waitFor(() => expect(asked(presets.month)).toBe(true))
    expect(screen.getByRole('button', { name: 'Este mês' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByLabelText('De')).toHaveValue(presets.month.from)
    expect(screen.getByLabelText('Até')).toHaveValue(presets.month.to)
    fireEvent.click(screen.getByRole('button', { name: 'Mês passado' }))
    await waitFor(() => expect(asked(presets.previous)).toBe(true))
    expect(screen.getByRole('button', { name: 'Mês passado' })).toHaveAttribute('aria-pressed', 'true')
    fireEvent.click(screen.getByRole('button', { name: 'Hoje' }))
    await waitFor(() => expect(asked(presets.today)).toBe(true))
  })
  it('renders explicit zero counts and no consumption without hiding states', async () => {
    mount(url => url.pathname.endsWith('/indicators') ? json({ from: url.searchParams.get('from'), to: url.searchParams.get('to'), timezone,
      counts: { scheduled: 0, confirmed: 0, completed: 0, canceled: 0, no_show: 0 }, services: [] }) : undefined)
    const panel = await screen.findByRole('region', { name: 'Indicadores operacionais' })
    await within(panel).findByText('Nenhum atendimento concluído neste período.')
    expect(within(panel).getAllByText('0')).toHaveLength(5)
  })
  it('shows revenue cards and the unpriced caveat when the server reports revenue', async () => {
    mount(url => url.pathname.endsWith('/indicators') ? json({ from: url.searchParams.get('from'), to: url.searchParams.get('to'), timezone, counts,
      services: [], revenue: { expected_cents: 45000, completed_cents: 128000, no_show_cents: 9000, deposits_paid_cents: 6000, unpriced: 2 } }) : undefined)
    const panel = await screen.findByRole('region', { name: 'Indicadores operacionais' })
    await within(panel).findByText('Faturamento do período')
    expect(within(panel).getByText('Previsto (agendado e confirmado)').nextElementSibling).toHaveTextContent(/450,00/)
    expect(within(panel).getByText('Perdido com faltas').nextElementSibling).toHaveTextContent(/90,00/)
    expect(within(panel).getByText('Sinais recebidos').nextElementSibling).toHaveTextContent(/60,00/)
    expect(within(panel).getByText(/2 agendamentos sem preço registrado ficaram de fora/)).toBeVisible()
  })
  it('opens the actual profile and queries the latest completed relationship', async () => {
    mount()
    fireEvent.click(await screen.findByRole('button', { name: 'Ver perfil de Lia' }))
    const profile = await screen.findByRole('region', { name: 'Perfil da cliente' })
    await within(profile).findByTitle('15/01/2025, 10:00')
  })
  it('rejects cross-business segment records rather than exposing their names', async () => {
    mount(url => url.pathname.endsWith('/client-segments') ? json({ timezone, as_of: '2026-01-01T00:00:00Z',
      items: [{ ...client, business_id: sid, name: 'Segredo alheio' }] }) : undefined)
    await screen.findByText('Não foi possível confirmar o resultado: a resposta do servidor é inválida.')
    expect(screen.queryByText('Segredo alheio')).not.toBeInTheDocument()
  })
})
