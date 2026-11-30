import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { createQueryClient } from '../src/query'
import { isAudience, isCampaign, isCampaignPreview, isFutureCampaignTime, type Campaign } from '../src/api/campaigns'

const bid = '00000000-0000-4000-8000-000000000001', sid = '00000000-0000-4000-8000-000000000002'
const cid = '00000000-0000-4000-8000-000000000003', tid = '00000000-0000-4000-8000-000000000004'
const id = '00000000-0000-4000-8000-000000000005', clientId = '00000000-0000-4000-8000-000000000006'
const business = { id: bid, name: 'Salão Aurora', timezone: 'America/Sao_Paulo', active: true, version: 1, roles: ['organizer'] }
const template = { id: tid, business_id: bid, channel_id: cid, provider_id: '333', name: 'convite_revisado', language: 'pt_BR',
  category: 'MARKETING', purpose: 'campaign', approval_status: 'APPROVED', parameter_format: 'NAMED', variables: ['business_name'],
  eligible: true, blocked_reason: '', version: 1 }
const channel = { id: cid, business_id: bid, waba_id: '111', phone_number_id: '222', display_phone_number: '+5511999999999',
  verified_name: 'Aurora', enabled: true, provider_status: 'CONNECTED', verification_status: 'VERIFIED', active: true,
  blocked_reason: '', synced_at: '2026-11-02T10:00:00Z', version: 1, template_issues: [] }
const campaign: Campaign = { id, business_id: bid, channel_id: cid, authorizer_id: sid, template_id: tid, template_name: template.name,
  template_language: 'pt_BR', template_version: 1, audience: { mode: 'segment', history: 'all' },
  send_at: '2099-01-15T13:00:00Z', status: 'scheduled', recipient_count: 3, version: 1, timezone: business.timezone }
const preview = { as_of: '2026-11-02T10:00:00Z', matched: 3, eligible: 1,
  exclusions: [{ reason: 'consent_required', count: 1 }, { reason: 'campaign_frequency', count: 1 }] }
const instant = '2099-01-15T10:00:00-03:00'
const localInstant = '2099-01-15T10:00'
const json = (data: unknown) => new Response(JSON.stringify(data), { headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'campaign-test' } })
const problem = (status: number, code: string) => new Response(JSON.stringify({
  type: 'about:blank', title: 'Erro', status, code, request_id: 'campaign-test',
}), { status, headers: { 'Content-Type': 'application/problem+json', 'X-Request-ID': 'campaign-test' } })
type Handler = (url: URL, init: RequestInit) => Response | Promise<Response> | undefined
function mount(handler: Handler = () => undefined, initial: Campaign[] = []) {
  let records = initial
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const url = new URL(String(input)), options = init ?? {}
    const result = handler(url, options); if (result) return result
    if (url.pathname.endsWith('/me')) return json({ id: sid, csrf_token: 'csrf', expires_at: '2099-01-01T00:00:00Z',
      account: { id: sid, name: 'Ana', login: 'ana', active: true, administrator: false, password_change_required: false, version: 1 } })
    if (url.pathname === '/api/v1/businesses') return json({ items: [business] })
    if (url.pathname.endsWith('/whatsapp-channel')) return json(channel)
    if (url.pathname.endsWith('/message-templates')) return json({ items: [template] })
    if (url.pathname.endsWith('/services')) return json({ items: [] })
    if (url.pathname.endsWith('/clients')) return json({ items: [{ id: clientId, business_id: bid, name: 'Beatriz', version: 1, destination_version: 1 }] })
    if (url.pathname.endsWith('/campaigns/preview')) {
      const input = JSON.parse(String(options.body))
      if (input.audience.mode === 'clients') return json({ ...preview, matched: input.audience.client_ids.length, eligible: input.audience.client_ids.length, exclusions: [] })
      return json(preview)
    }
    if (url.pathname.endsWith('/cancel')) {
      const updated = { ...campaign, status: 'canceled' as const, version: 2 }
      records = [updated]; return json(updated)
    }
    if (url.pathname.endsWith(`/campaigns/${id}`)) return json(records[0])
    if (url.pathname.endsWith('/campaigns')) {
      if (options.method === 'POST') { records = [campaign]; return json(campaign) }
      return json({ items: records })
    }
    throw new Error(`Unexpected campaign request: ${url.pathname}`)
  })
  render(<QueryClientProvider client={createQueryClient()}><MemoryRouter initialEntries={[`/businesses/${bid}/campaigns`]}><App /></MemoryRouter></QueryClientProvider>)
  return fetch
}
async function fill() {
  await screen.findByRole('option', { name: 'convite_revisado · pt_BR' })
  fireEvent.change(screen.getByLabelText('Modelo de marketing'), { target: { value: tid } })
  fireEvent.change(screen.getByLabelText('Data e hora do envio'), { target: { value: localInstant } })
}
async function review() {
  await fill()
  fireEvent.click(screen.getByRole('button', { name: 'Consultar prévia' }))
  return screen.findByRole('region', { name: 'Revisar campanha' })
}
describe('campaign contracts', () => {
  it('accepts valid scoped records and exact preview totals, not success-shaped malformed data', () => {
    expect(isCampaign(campaign)).toBe(true)
    expect(isCampaign({ ...campaign, recipient_count: 0 })).toBe(false)
    expect(isCampaign({ ...campaign, status: 'delivered' })).toBe(false)
    expect(isCampaignPreview(preview)).toBe(true)
    for (const value of [{ ...preview, matched: 4 }, { ...preview, eligible: -1 }, { ...preview, exclusions: [{ reason: '', count: 2 }] },
      { ...preview, exclusions: [{ reason: 'consent_required', count: 1 }, { reason: 'consent_required', count: 1 }] }]) expect(isCampaignPreview(value)).toBe(false)
    expect(isAudience({ mode: 'clients', history: 'all', client_ids: [clientId, clientId] })).toBe(false)
    expect(isAudience({ mode: 'clients', history: 'all', client_ids: [] })).toBe(false)
  })
  it('uses the exact future boundary and rejects missing zones, calendar errors and unsupported precision', () => {
    const now = Date.parse('2030-01-01T00:00:00Z')
    expect(isFutureCampaignTime('2030-01-01T00:00:00Z', now)).toBe(false)
    expect(isFutureCampaignTime('2030-01-01T00:00:00.001Z', now)).toBe(true)
    for (const value of ['2030-01-01T01:00:00', '2030-02-30T01:00:00Z', '2030-01-01T00:00:00.1234567Z', '0000-01-01T00:00:00Z']) expect(isFutureCampaignTime(value, now)).toBe(false)
  })
})
describe('scheduled campaign workspace', () => {
  it.each(['completed', 'canceled'] as const)('opens the %s campaign history with its exact filter without treating processing as delivery', async status => {
    const terminal: Campaign = { ...campaign, send_at: '2026-11-01T13:00:00Z', status, version: 2 }
    const fetch = mount(url => url.pathname.endsWith('/messages') ? json({ items: [] }) : undefined, [terminal])
    const records = await screen.findByRole('region', { name: 'Campanhas registradas' })
    expect(await within(records).findByText('Estado de processamento, não comprovação de entrega.')).toBeVisible()
    expect(within(records).queryByRole('button', { name: /Cancelar campanha/ })).not.toBeInTheDocument()
    fireEvent.click(within(records).getByRole('link', { name: 'Consultar comunicações da campanha' }))
    expect(await screen.findByText('Nenhuma comunicação registrada')).toBeVisible()
    expect(screen.getByLabelText('Campanha das comunicações')).toHaveValue(id)
    expect(screen.getByText(/Isso não comprova envio, entrega ou falha/)).toBeVisible()
    const calls = fetch.mock.calls.filter(([url]) => new URL(String(url)).pathname.endsWith('/messages'))
    expect(calls).toHaveLength(1)
    expect(new URL(String(calls[0]?.[0])).searchParams.get('campaign_id')).toBe(id)
    expect(screen.queryByRole('article')).not.toBeInTheDocument()
    expect(fetch.mock.calls.every(([, init]) => !init?.method || init.method === 'GET')).toBe(true)
  })

  it('allows an organizer to review criteria, model, zoned time and exclusions before creating', async () => {
    const fetch = mount()
    const panel = await review()
    expect(within(panel).getByText(/3 no público · 1 elegível/)).toBeVisible()
    expect(within(panel).getByText(/Modelo: convite_revisado · pt_BR/)).toBeVisible()
    expect(within(panel).getByText(/2099-01-15T10:00:00-03:00/)).toBeVisible()
    expect(within(panel).getByText(/Sem consentimento atual/)).toBeVisible()
    expect(within(panel).getByText(/168 horas/)).toBeVisible()
    expect(fetch.mock.calls.filter(([url, init]) => String(url).endsWith('/campaigns') && init?.method === 'POST')).toHaveLength(0)
    fireEvent.click(screen.getByRole('button', { name: 'Confirmar agendamento da campanha' }))
    await screen.findByText('Campanha agendada. Isso não confirma envio, aceite nem entrega.')
    const command = fetch.mock.calls.find(([url, init]) => String(url).endsWith('/campaigns') && init?.method === 'POST')!
    expect(JSON.parse(String(command[1]?.body))).toEqual({ template_id: tid, send_at: instant, audience: { mode: 'segment', history: 'all' } })
    expect(new Headers(command[1]?.headers).get('X-CSRF-Token')).toBe('csrf')
    expect(new Headers(command[1]?.headers).get('Idempotency-Key')).toMatch(/^[0-9a-f-]{36}$/)
    expect(screen.getByRole('link', { name: 'Campanhas' })).toHaveAttribute('aria-current', 'page')
    expect(screen.getByRole('heading', { name: 'Campanhas agendadas' })).toBeVisible()
    expect(screen.getByRole('link', { name: 'Agenda' })).not.toHaveAttribute('aria-current')
  })
  it('requires selected clients and intersects them with history and inactivity filters', async () => {
    const fetch = mount()
    await fill()
    fireEvent.change(screen.getByLabelText('Tipo de público'), { target: { value: 'clients' } })
    fireEvent.click(screen.getByRole('button', { name: 'Consultar prévia' }))
    await screen.findByText('Selecione pelo menos uma cliente.')
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Beatriz' }))
    fireEvent.change(screen.getByLabelText('Histórico do público'), { target: { value: 'completed' } })
    fireEvent.change(screen.getByLabelText('Dias sem retornar do público'), { target: { value: '30' } })
    fireEvent.click(screen.getByRole('button', { name: 'Consultar prévia' }))
    await screen.findByRole('region', { name: 'Revisar campanha' })
    const command = fetch.mock.calls.find(([url]) => String(url).endsWith('/preview'))
    expect(JSON.parse(String(command?.[1]?.body)).audience).toEqual({ mode: 'clients', history: 'completed', inactive_days: 30, client_ids: [clientId] })
  })
  it('invalidates the reviewed count whenever campaign criteria change', async () => {
    mount()
    await review()
    fireEvent.change(screen.getByLabelText('Histórico do público'), { target: { value: 'none' } })
    expect(screen.queryByRole('button', { name: 'Confirmar agendamento da campanha' })).not.toBeInTheDocument()
  })
  it('does not retain a usable old preview after a failed explicit refresh', async () => {
    let calls = 0
    mount(url => url.pathname.endsWith('/preview') && ++calls > 1 ? problem(500, 'internal_error') : undefined)
    await review()
    fireEvent.click(screen.getByRole('button', { name: 'Consultar prévia' }))
    await screen.findByRole('alert')
    expect(screen.queryByRole('region', { name: 'Revisar campanha' })).not.toBeInTheDocument()
    expect(screen.getByLabelText('Data e hora do envio')).toHaveValue(localInstant)
  })
  it.each(['2020-01-01T10:00', ''])('preserves invalid send time %s without requesting a preview', async value => {
    const fetch = mount()
    await fill()
    fireEvent.change(screen.getByLabelText('Data e hora do envio'), { target: { value } })
    fireEvent.click(screen.getByRole('button', { name: 'Consultar prévia' }))
    expect(screen.getByText(/Escolha uma data e hora no futuro/)).toBeVisible()
    expect(screen.getByLabelText('Data e hora do envio')).toHaveValue(value)
    expect(fetch.mock.calls.some(([url]) => String(url).endsWith('/preview'))).toBe(false)
  })
  it('shows an empty audience explicitly and does not permit confirmation', async () => {
    mount(url => url.pathname.endsWith('/preview') ? json({ ...preview, matched: 0, eligible: 0, exclusions: [] }) : undefined)
    await review()
    expect(screen.getByText('Público vazio. Revise os filtros antes de agendar.')).toBeVisible()
    expect(screen.getByRole('button', { name: 'Confirmar agendamento da campanha' })).toBeDisabled()
  })
  it('does not confuse zero currently eligible recipients with an empty materialized audience', async () => {
    mount(url => url.pathname.endsWith('/preview') ? json({ ...preview, eligible: 0, exclusions: [{ reason: 'consent_required', count: 3 }] }) : undefined)
    await review()
    expect(screen.getByText(/Nenhuma cliente está elegível agora/)).toBeVisible()
    expect(screen.getByRole('button', { name: 'Confirmar agendamento da campanha' })).toBeEnabled()
  })
  it('does not announce a scheduled campaign until the confirmed command is acknowledged', async () => {
    let finish: ((response: Response) => void) | undefined
    mount((url, init) => url.pathname.endsWith('/campaigns') && init.method === 'POST' ? new Promise<Response>(resolve => { finish = resolve }) : undefined)
    await review()
    fireEvent.click(screen.getByRole('button', { name: 'Confirmar agendamento da campanha' }))
    await waitFor(() => expect(finish).toBeDefined())
    expect(screen.getByRole('button', { name: 'Confirmar agendamento da campanha' })).toBeDisabled()
    expect(screen.queryByText('Campanha agendada. Isso não confirma envio, aceite nem entrega.')).not.toBeInTheDocument()
    finish?.(json(campaign))
    await screen.findByText('Campanha agendada. Isso não confirma envio, aceite nem entrega.')
  })
  it('freezes an uncertain create and reuses identical payload and key only on explicit retry', async () => {
    let first = true
    const fetch = mount((url, init) => {
      if (url.pathname.endsWith('/campaigns') && init.method === 'POST' && first) { first = false; return Promise.reject(new TypeError('Connection lost')) }
      return undefined
    })
    await review()
    fireEvent.click(screen.getByRole('button', { name: 'Confirmar agendamento da campanha' }))
    const retry = await screen.findByRole('button', { name: 'Repetir mesma solicitação' })
    expect(screen.getByLabelText('Data e hora do envio')).toBeDisabled()
    expect(fetch.mock.calls.filter(([url, init]) => String(url).endsWith('/campaigns') && init?.method === 'POST')).toHaveLength(1)
    fireEvent.click(retry)
    await screen.findByText('Campanha agendada. Isso não confirma envio, aceite nem entrega.')
    const commands = fetch.mock.calls.filter(([url, init]) => String(url).endsWith('/campaigns') && init?.method === 'POST')
    expect(commands[0]?.[1]?.body).toBe(commands[1]?.[1]?.body)
    expect(new Headers(commands[0]?.[1]?.headers).get('Idempotency-Key')).toBe(new Headers(commands[1]?.[1]?.headers).get('Idempotency-Key'))
  })
  it('rejects an incoherent preview rather than presenting a usable recipient count', async () => {
    mount(url => url.pathname.endsWith('/preview') ? json({ ...preview, matched: 999 }) : undefined)
    await fill()
    fireEvent.click(screen.getByRole('button', { name: 'Consultar prévia' }))
    await screen.findByRole('alert')
    expect(screen.queryByRole('region', { name: 'Revisar campanha' })).not.toBeInTheDocument()
  })
  it('requires deliberate cancellation and describes preservation of existing submissions', async () => {
    const fetch = mount(() => undefined, [campaign])
    fireEvent.click(await screen.findByRole('button', { name: 'Cancelar campanha convite_revisado' }))
    expect(fetch.mock.calls.some(([url]) => String(url).endsWith('/cancel'))).toBe(false)
    fireEvent.click(screen.getByRole('button', { name: 'Confirmar cancelamento' }))
    await screen.findByText(/Cancelamento salvo. Resultados já submetidos foram preservados/)
    const command = fetch.mock.calls.find(([url]) => String(url).endsWith('/cancel'))
    expect(JSON.parse(String(command?.[1]?.body))).toEqual({ expected_version: 1 })
    expect(new Headers(command?.[1]?.headers).get('X-CSRF-Token')).toBe('csrf')
  })
  it('requires actual version review and a new confirmation after cancellation conflict', async () => {
    let version = 1
    const fetch = mount((url, init) => {
      if (url.pathname.endsWith('/cancel') && version === 1) { version = 2; return problem(409, 'version_conflict') }
      if (url.pathname.endsWith(`/campaigns/${id}`)) return json({ ...campaign, version })
      if (url.pathname.endsWith('/cancel') && init.method === 'POST') return json({ ...campaign, version: 3, status: 'canceled' })
      return undefined
    }, [campaign])
    fireEvent.click(await screen.findByRole('button', { name: 'Cancelar campanha convite_revisado' }))
    fireEvent.click(screen.getByRole('button', { name: 'Confirmar cancelamento' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Consultar campanha para revisão' }))
    await screen.findByText('Estado atual consultado. Revise e confirme o cancelamento novamente.')
    expect(fetch.mock.calls.filter(([url]) => String(url).endsWith('/cancel'))).toHaveLength(1)
    fireEvent.click(screen.getByRole('button', { name: 'Cancelar campanha convite_revisado' }))
    fireEvent.click(screen.getByRole('button', { name: 'Confirmar cancelamento' }))
    await screen.findByText(/Cancelamento salvo/)
    const commands = fetch.mock.calls.filter(([url]) => String(url).endsWith('/cancel'))
    expect(JSON.parse(String(commands[1]?.[1]?.body))).toEqual({ expected_version: 2 })
  })
  it('does not treat a failed read-only cancellation review as an uncertain write', async () => {
    const fetch = mount(url => url.pathname.endsWith('/cancel') ? problem(409, 'version_conflict') :
      url.pathname.endsWith(`/campaigns/${id}`) ? problem(500, 'internal_error') : undefined, [campaign])
    fireEvent.click(await screen.findByRole('button', { name: 'Cancelar campanha convite_revisado' }))
    fireEvent.click(screen.getByRole('button', { name: 'Confirmar cancelamento' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Consultar campanha para revisão' }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Consultar campanha para revisão' })).toBeEnabled())
    expect(screen.queryByRole('button', { name: 'Repetir mesmo cancelamento' })).not.toBeInTheDocument()
    expect(fetch.mock.calls.filter(([url]) => String(url).endsWith('/cancel'))).toHaveLength(1)
  })
  it('moves an uncertain cancellation to explicit review after a definitive conflict and preserves a terminal same-version read', async () => {
    let calls = 0
    const fetch = mount(url => {
      if (url.pathname.endsWith('/cancel')) return ++calls === 1 ? Promise.reject(new TypeError('Connection lost')) : problem(409, 'campaign_state_conflict')
      if (url.pathname.endsWith(`/campaigns/${id}`)) return json({ ...campaign, status: 'completed' })
      return undefined
    }, [campaign])
    fireEvent.click(await screen.findByRole('button', { name: 'Cancelar campanha convite_revisado' }))
    fireEvent.click(screen.getByRole('button', { name: 'Confirmar cancelamento' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Repetir mesmo cancelamento' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Consultar campanha para revisão' }))
    await screen.findByText('Situação: Processamento concluído')
    expect(screen.queryByRole('button', { name: 'Cancelar campanha convite_revisado' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Repetir mesmo cancelamento' })).not.toBeInTheDocument()
    const commands = fetch.mock.calls.filter(([url]) => String(url).endsWith('/cancel'))
    expect(commands).toHaveLength(2)
    expect(new Headers(commands[0]?.[1]?.headers).get('Idempotency-Key')).toBe(new Headers(commands[1]?.[1]?.headers).get('Idempotency-Key'))
  })
  it('rejects campaign records from a different business before rendering their model', async () => {
    mount(url => url.pathname.endsWith('/campaigns') ? json({ items: [{ ...campaign, business_id: sid, template_name: 'Modelo privado de outro negócio' }] }) : undefined)
    await within(await screen.findByRole('region', { name: 'Campanhas registradas' })).findByRole('alert')
    expect(screen.queryByText(/Modelo privado de outro negócio/)).not.toBeInTheDocument()
  })
  it('preserves selected clients across pagination and search without discarding their IDs', async () => {
    const fetch = mount(url => {
      if (url.pathname.endsWith('/clients')) {
        if (url.searchParams.get('q')) return json({ items: [] })
        const item = { business_id: bid, version: 1, destination_version: 1 }
        return url.searchParams.get('cursor') ? json({ items: [{ ...item, id: sid, name: 'Dora' }] }) :
          json({ items: [{ ...item, id: clientId, name: 'Beatriz' }], next_cursor: 'next-clients' })
      }
      return undefined
    })
    await fill()
    fireEvent.change(screen.getByLabelText('Tipo de público'), { target: { value: 'clients' } })
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Beatriz' }))
    fireEvent.click(screen.getByRole('button', { name: 'Mais clientes para selecionar' }))
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Dora' }))
    fireEvent.change(screen.getByLabelText('Buscar clientes da campanha'), { target: { value: 'sem resultados' } })
    await screen.findByText('Nenhuma cliente encontrada.')
    expect(screen.getByRole('button', { name: 'Remover Beatriz da campanha' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Remover Dora da campanha' })).toBeVisible()
    fireEvent.click(screen.getByRole('button', { name: 'Consultar prévia' }))
    await screen.findByRole('region', { name: 'Revisar campanha' })
    const command = fetch.mock.calls.find(([url]) => String(url).endsWith('/preview'))
    expect(JSON.parse(String(command?.[1]?.body)).audience.client_ids).toEqual([sid, clientId])
  })
  it('aborts a pending create and hides its late result when the business changes', async () => {
    let signal: AbortSignal | undefined, finish: ((value: Response) => void) | undefined
    mount((url, init) => {
      if (url.pathname === '/api/v1/businesses') return json({ items: [
        { ...business, roles: ['organizer'] }, { ...business, id: sid, name: 'Outro negócio', roles: ['organizer'] },
      ] })
      if (url.pathname.endsWith('/campaigns') && init.method === 'POST') {
        signal = init.signal ?? undefined; return new Promise<Response>(resolve => { finish = resolve })
      }
      if (url.pathname.includes(sid) && url.pathname.endsWith('/whatsapp-channel')) return problem(409, 'whatsapp_not_configured')
      if (url.pathname.includes(sid) && url.pathname.endsWith('/campaigns')) return json({ items: [] })
      if (url.pathname.endsWith('/professionals') || url.pathname.endsWith('/appointments')) return json({ items: [] })
      return undefined
    })
    await review()
    fireEvent.click(screen.getByRole('button', { name: 'Confirmar agendamento da campanha' }))
    await waitFor(() => expect(finish).toBeDefined())
    fireEvent.click(screen.getByRole('link', { name: 'Trocar negócio' }))
    fireEvent.click(await screen.findByRole('link', { name: /Outro negócio/ }))
    fireEvent.click(await screen.findByRole('link', { name: 'Campanhas' }))
    await screen.findByText('Canal ainda não configurado')
    expect(signal?.aborted).toBe(true)
    finish?.(json(campaign))
    await waitFor(() => expect(screen.queryByText('Campanha agendada. Isso não confirma envio, aceite nem entrega.')).not.toBeInTheDocument())
    expect(screen.getByLabelText('Data e hora do envio')).toHaveValue('')
  })
})
