import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { isAttempt, isMessage, type Attempt, type Message } from '../src/api/messages'
import { createQueryClient } from '../src/query'

const bid = '00000000-0000-4000-8000-000000000001', sid = '00000000-0000-4000-8000-000000000002'
const cid = '00000000-0000-4000-8000-000000000003', mid = '00000000-0000-4000-8000-000000000004'
const aid = '00000000-0000-4000-8000-000000000005', tid = '00000000-0000-4000-8000-000000000006'
const other = '00000000-0000-4000-8000-000000000007', instant = '2026-11-02T10:00:00Z'
const business = { id: bid, name: 'Salão Aurora', timezone: 'America/Sao_Paulo', active: true, version: 1 }
const template = { id: tid, name: 'lembrete_revisado', language: 'pt_BR', version: 2 }
const message: Message = { id: mid, business_id: bid, client_id: cid, kind: 'reminder', purpose: 'reminder',
  appointment_id: aid, schedule_revision: 1, authorizer_id: sid, configuration_version: 2, status: 'unknown',
  reason: 'transport_uncertain', created_at: instant, version: 1, destination: '+5511999999999', destination_version: 1,
  template, destination_source: 'attempt', template_source: 'attempt', attempt_count: 1, last_attempt_at: instant,
  job_status: 'unknown', job_reason: 'awaiting_reconciliation', next_run_at: null, warnings: ['awaiting_reconciliation'] }
const attempt: Attempt = { id: tid, business_id: bid, client_id: cid, message_id: mid, number: 1, purpose: 'reminder',
  destination: message.destination, destination_version: 1, channel_id: other, template, state: 'unknown', reason: 'transport_uncertain',
  safe_to_retry: false, retry_not_before: null, prepared_at: instant, submitted_at: instant, accepted_at: null,
  delivered_at: null, read_at: null, failed_at: null, acceptance_known: false, delivery_confirmed: false,
  recipient_identity_verified: false, warnings: ['awaiting_reconciliation'] }
const json = (v: unknown) => new Response(JSON.stringify(v), { headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'messages-test' } })
const problem = (status: number) => new Response(JSON.stringify({ type: 'about:blank', title: 'Erro', code: 'not_found', status,
  request_id: 'messages-test' }), { status, headers: { 'Content-Type': 'application/problem+json', 'X-Request-ID': 'messages-test' } })
type Handler = (url: URL, init: RequestInit) => Response | Promise<Response> | undefined
function mount(handler: Handler = () => undefined, path = `/businesses/${bid}/messages`, roles: Array<'owner' | 'organizer'> = ['organizer']) {
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const url = new URL(String(input)), options = init ?? {}
    const result = handler(url, options); if (result) return result
    if (url.pathname.endsWith('/me')) return json({ id: sid, csrf_token: 'csrf', expires_at: '2099-01-01T00:00:00Z',
      account: { id: sid, name: 'Ana', login: 'ana', active: true, administrator: false, password_change_required: false, version: 1 } })
    if (url.pathname === '/api/v1/businesses') return json({ items: [{ ...business, roles }, { ...business, id: other, name: 'Outro', roles: ['organizer'] }] })
    if (url.pathname.endsWith('/clients')) return json({ items: [{ id: cid, business_id: bid, name: 'Bia', version: 1, destination_version: 1 }] })
    if (url.pathname.endsWith('/campaigns')) return json({ items: [] })
    if (url.pathname.endsWith('/attempts')) return json({ items: [attempt] })
    if (url.pathname.endsWith('/messages')) return json({ items: [message] })
    throw new Error(`Unexpected messages request ${url.pathname}`)
  })
  const client = createQueryClient()
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[path]}><App /></MemoryRouter></QueryClientProvider>)
  return { fetch, client }
}
async function ready() { return screen.findByRole('article', { name: `Comunicação ${mid}` }) }
async function openAttempts() { fireEvent.click(await screen.findByRole('button', { name: 'Consultar tentativas' })); return screen.findByRole('heading', { name: /Tentativa 1/ }) }

describe('communication contracts', () => {
  it('accepts message sources, revisions, historical cycle and scoped outcomes', () => {
    expect(isMessage(message)).toBe(true)
    expect(isMessage({ ...message, kind: 'reactivation', purpose: 'campaign', appointment_id: undefined, schedule_revision: undefined, cycle_appointment_id: aid })).toBe(true)
    expect(isMessage({ ...message, kind: 'scheduled_campaign', purpose: 'campaign', appointment_id: undefined, schedule_revision: undefined, campaign_id: aid, campaign_status: 'canceled' })).toBe(true)
  })
  it.each([
    { business_id: '' }, { purpose: 'campaign' }, { schedule_revision: 0 }, { status: 'sent' }, { destination_version: 0 },
    { template: { ...template, version: 0 } }, { last_attempt_at: null }, { destination_source: 'default' },
    { attempt_count: -1 }, { next_run_at: 'today' }, { warnings: null },
  ])('rejects malformed or contradictory message %j', patch => { expect(isMessage({ ...message, ...patch })).toBe(false) })
  it('requires explicit attempt evidence instead of inferring delivery from accepted state', () => {
    expect(isAttempt(attempt)).toBe(true)
    expect(isAttempt({ ...attempt, state: 'accepted' })).toBe(false)
    expect(isAttempt({ ...attempt, state: 'accepted', acceptance_known: true, accepted_at: instant })).toBe(true)
    expect(isAttempt({ ...attempt, delivery_confirmed: true })).toBe(false)
    expect(isAttempt({ ...attempt, state: 'read', acceptance_known: true, accepted_at: instant })).toBe(false)
    expect(isAttempt({ ...attempt, safe_to_retry: true })).toBe(false)
    expect(isAttempt({ ...attempt, state: 'rejected', safe_to_retry: true })).toBe(true)
  })
})
describe('communication history', () => {
  describe.each(['reminder', 'scheduled_campaign', 'reactivation'] as const)('%s outcomes', kind => {
    it.each([
      ['unknown', 'unknown', 'Aguardando conciliação'],
      ['rejected', 'failed', 'Rejeitada pelo canal'],
      ['accepted', 'submitted', 'Aceita pelo canal'],
      ['failed', 'failed', 'Falha após submissão'],
    ] as const)('keeps %s evidence distinct from delivery even when campaign processing is complete', async (state, status, label) => {
      const accepted = state === 'accepted' || state === 'failed'
      const warnings = state === 'unknown' ? ['awaiting_reconciliation'] : []
      const logical: Message = {
        id: mid, business_id: bid, client_id: cid, kind, purpose: kind === 'reminder' ? 'reminder' : 'campaign',
        ...(kind === 'reminder' ? { appointment_id: aid, schedule_revision: 1 } :
          kind === 'scheduled_campaign' ? { campaign_id: aid, campaign_status: 'completed' } : { cycle_appointment_id: aid }),
        authorizer_id: sid, configuration_version: 2, status, reason: state === 'unknown' ? 'transport_uncertain' : '',
        created_at: instant, version: 1, destination: message.destination, destination_version: 1,
        template: { ...template, name: kind === 'reminder' ? template.name : 'convite_revisado' },
        destination_source: 'attempt', template_source: 'attempt', attempt_count: 1, last_attempt_at: instant,
        job_status: state === 'unknown' ? 'unknown' : 'done', job_reason: '', next_run_at: null, warnings,
      }
      const evidence: Attempt = { ...attempt, purpose: logical.purpose, template: logical.template, state, warnings,
        reason: logical.reason, safe_to_retry: state === 'rejected', acceptance_known: accepted,
        accepted_at: accepted ? instant : null, failed_at: state === 'failed' ? instant : null }
      const { fetch } = mount(url => url.pathname.endsWith('/messages') ? json({ items: [logical] }) :
        url.pathname.endsWith('/attempts') ? json({ items: [evidence] }) : undefined)
      const record = await ready()
      await openAttempts()
      expect(within(record).getByRole('heading', { name: `Tentativa 1 · ${label}` })).toBeVisible()
      expect(within(record).getByText(new RegExp(`Aceite: ${state === 'unknown' ? 'resultado desconhecido' : accepted ? 'comprovado' : 'não comprovado'}.*Entrega: não confirmada`))).toBeVisible()
      if (kind === 'scheduled_campaign') expect(within(record).getByText(`Campanha ${aid} · Processamento concluído`)).toBeVisible()
      if (kind === 'reactivation') expect(within(record).getByText(`Atendimento que originou o ciclo: ${aid}`)).toBeVisible()
      expect(within(record).queryByText('Entrega confirmada')).not.toBeInTheDocument()
      expect(within(record).queryByText(/Entrega: confirmada por evidência/)).not.toBeInTheDocument()
      expect(within(record).queryByRole('heading', { name: /Leitura confirmada/ })).not.toBeInTheDocument()
      expect(screen.queryByRole('button', { name: /reenviar|repetir envio/i })).not.toBeInTheDocument()
      expect(fetch.mock.calls.every(([url, init]) =>
        new URL(String(url)).origin === window.location.origin && (!init?.method || init.method === 'GET'))).toBe(true)
    })
  })

  it.each([
    { state: 'accepted' },
    { state: 'delivered', acceptance_known: true, accepted_at: instant, delivery_confirmed: true },
    { state: 'read', acceptance_known: true, accepted_at: instant, delivery_confirmed: true, delivered_at: instant },
  ])('does not render a success-shaped attempt with missing evidence %j', async patch => {
    mount(url => url.pathname.endsWith('/attempts') ? json({ items: [{ ...attempt, ...patch }] }) : undefined)
    await ready()
    fireEvent.click(screen.getByRole('button', { name: 'Consultar tentativas' }))
    const panel = screen.getByRole('region', { name: 'Tentativas da comunicação' })
    expect(await within(panel).findByRole('alert')).toHaveTextContent('resposta do servidor é inválida')
    expect(within(panel).queryByRole('heading', { name: /Tentativa 1/ })).not.toBeInTheDocument()
    expect(within(panel).queryByText(/Entrega: confirmada/)).not.toBeInTheDocument()
    expect(within(panel).queryByText(/Nenhuma tentativa registrada/)).not.toBeInTheDocument()
  })

  it('preserves independent acceptance and delivery evidence when a later failure is also recorded', async () => {
    mount(url => url.pathname.endsWith('/messages') ? json({ items: [{ ...message, status: 'failed',
      reason: 'provider_delivery_failed', warnings: ['contradictory_provider_evidence'] }] }) :
      url.pathname.endsWith('/attempts') ? json({ items: [{ ...attempt, state: 'failed', acceptance_known: true,
        accepted_at: instant, delivery_confirmed: true, delivered_at: instant, failed_at: '2026-11-02T10:01:00Z',
        warnings: ['contradictory_provider_evidence'] }] }) : undefined)
    const record = await ready()
    await openAttempts()
    expect(within(record).getByRole('heading', { name: 'Tentativa 1 · Falha após submissão' })).toBeVisible()
    expect(within(record).getByText(/Aceite: comprovado.*Entrega: confirmada por evidência/)).toBeVisible()
    expect(within(record).getAllByText(/Evidências contraditórias/)).toHaveLength(2)
    expect(within(record).getByText('2026-11-02T07:01:00-03:00')).toBeVisible()
  })

  it('hides previously confirmed attempt evidence after a failed refresh instead of rendering a current delivery or empty history', async () => {
    let fail = false
    const { fetch } = mount(url => {
      if (url.pathname.endsWith('/messages')) return json({ items: [{ ...message, status: 'delivered', reason: '', warnings: [] }] })
      if (url.pathname.endsWith('/attempts')) return fail ? problem(500) : json({ items: [{ ...attempt, state: 'delivered',
        accepted_at: instant, acceptance_known: true, delivered_at: instant, delivery_confirmed: true, warnings: [] }] })
      return undefined
    })
    await ready()
    await openAttempts()
    const panel = screen.getByRole('region', { name: 'Tentativas da comunicação' })
    expect(within(panel).getByText(/Entrega: confirmada por evidência/)).toBeVisible()
    fail = true
    fireEvent.click(within(panel).getByRole('button', { name: 'Atualizar tentativas' }))
    await within(panel).findByRole('alert')
    expect(within(panel).queryByRole('heading', { name: /Tentativa 1/ })).not.toBeInTheDocument()
    expect(within(panel).queryByText(/Entrega: confirmada por evidência/)).not.toBeInTheDocument()
    expect(within(panel).queryByText(/Nenhuma tentativa registrada/)).not.toBeInTheDocument()
    fail = false
    fireEvent.click(within(panel).getByRole('button', { name: 'Atualizar tentativas' }))
    expect(await within(panel).findByRole('heading', { name: 'Tentativa 1 · Entrega confirmada' })).toBeVisible()
    expect(fetch.mock.calls.every(([, init]) => !init?.method || init.method === 'GET')).toBe(true)
  })

  it('shows complete identity, original snapshots, uncertainty and separate acceptance/delivery without writes', async () => {
    const { fetch } = mount()
    const record = await ready()
    expect(within(record).getByText('Aguardando conciliação', { exact: true })).toBeVisible()
    expect(within(record).getByText(/Destino registrado na tentativa/)).toBeVisible()
    expect(within(record).getByText('Salão Aurora · ' + bid)).toBeVisible()
    expect(within(record).getByText(cid)).toBeVisible()
    expect(within(record).getAllByText(/07:00:00-03:00/).length).toBeGreaterThan(0)
    await openAttempts()
    expect(screen.getByText(/Aceite: resultado desconhecido.*Entrega: não confirmada/)).toBeVisible()
    expect(screen.queryByRole('button', { name: /reenviar/i })).not.toBeInTheDocument()
    expect(fetch.mock.calls.every(([, init]) => !init?.method || init.method === 'GET')).toBe(true)
    expect(screen.getByRole('link', { name: 'Comunicações' })).toHaveAttribute('aria-current', 'page')
    expect(screen.getByRole('article', { name: `Comunicação ${mid}` })).toBeVisible()
    expect(screen.getByRole('link', { name: 'Agenda' })).not.toHaveAttribute('aria-current')
  })
  it.each(['prepared', 'submitting', 'accepted', 'delivered', 'read', 'failed', 'rejected'] as const)('presents %s evidence without equating channel acceptance and delivery', async state => {
    const accepted = ['accepted', 'delivered', 'read', 'failed'].includes(state), delivered = state === 'delivered' || state === 'read'
    mount(url => url.pathname.endsWith('/attempts') ? json({ items: [{ ...attempt, state, warnings: [],
      accepted_at: accepted ? instant : null, acceptance_known: accepted, delivered_at: delivered ? instant : null,
      read_at: state === 'read' ? instant : null, failed_at: state === 'failed' ? instant : null, delivery_confirmed: delivered }] }) : undefined)
    await ready(); await openAttempts()
    expect(screen.getByText(new RegExp(`Aceite: ${accepted ? 'comprovado' : 'não comprovado'}.*Entrega: ${delivered ? 'confirmada por evidência' : 'não confirmada'}`))).toBeVisible()
  })
  it('shows exclusion without a false attempt or implicit send and keeps current source explicit', async () => {
    mount(url => url.pathname.endsWith('/messages') ? json({ items: [{ ...message, status: 'skipped', reason: 'reminder_too_late',
      attempt_count: 0, last_attempt_at: null, destination_source: 'current_client', template_source: 'current_configuration', warnings: [] }] }) :
      url.pathname.endsWith('/attempts') ? json({ items: [] }) : undefined)
    await ready()
    expect(screen.getByText(/horário planejado do lembrete já passou/)).toBeVisible()
    expect(screen.getByText(/Destino atual da cliente; ainda não é evidência de envio/)).toBeVisible()
    fireEvent.click(screen.getByRole('button', { name: 'Consultar tentativas' }))
    await screen.findByText(/Nenhuma tentativa registrada/)
  })
  it('intersects applied filters and does not request on draft changes', async () => {
    const { fetch } = mount()
    await ready(); await screen.findByRole('option', { name: 'Bia' })
    fireEvent.change(screen.getByLabelText('Cliente das comunicações'), { target: { value: cid } })
    fireEvent.change(screen.getByLabelText('ID do agendamento'), { target: { value: aid } })
    expect(fetch.mock.calls.filter(([url]) => String(url).includes('/messages?')).length).toBe(1)
    fireEvent.click(screen.getByRole('button', { name: 'Aplicar filtros de comunicação' }))
    await waitFor(() => expect(fetch.mock.calls.some(([input]) => new URL(String(input)).searchParams.get('appointment_id') === aid)).toBe(true))
    const url = new URL(String(fetch.mock.calls.filter(([input]) => String(input).includes('/messages?')).at(-1)?.[0]))
    expect(url.searchParams.get('client_id')).toBe(cid)
    expect(url.searchParams.get('appointment_id')).toBe(aid)
  })
  it('validates malformed appointment filters without a request or losing previous results', async () => {
    const { fetch } = mount()
    await ready()
    fireEvent.change(screen.getByLabelText('ID do agendamento'), { target: { value: 'wrong' } })
    fireEvent.click(screen.getByRole('button', { name: 'Aplicar filtros de comunicação' }))
    expect(screen.getByText(/Informe um identificador de agendamento válido/)).toBeVisible()
    expect(fetch.mock.calls.filter(([url]) => String(url).includes('/messages?')).length).toBe(1)
  })
  it('clears a deep-link filter when returning to the general history navigation', async () => {
    const { fetch } = mount(() => undefined, `/businesses/${bid}/messages?appointment_id=${aid}`, ['organizer'])
    await ready()
    expect(screen.getByLabelText('ID do agendamento')).toHaveValue(aid)
    fireEvent.click(screen.getByRole('link', { name: 'Comunicações' }))
    await waitFor(() => expect(screen.getByLabelText('ID do agendamento')).toHaveValue(''))
    await waitFor(() => expect(fetch.mock.calls.filter(([input]) => String(input).includes('/messages?')).length).toBe(2))
  })
  it.each([
    { ...message, business_id: other }, { ...message, appointment_id: other },
  ])('rejects a foreign or out-of-filter message', async value => {
    mount(url => url.pathname.endsWith('/messages') ? json({ items: [value] }) : undefined, `/businesses/${bid}/messages?appointment_id=${aid}`)
    await screen.findByRole('alert')
    expect(screen.queryByRole('article')).not.toBeInTheDocument()
    expect(screen.queryByText('Nenhuma comunicação registrada')).not.toBeInTheDocument()
  })
  it.each([{ message_id: other }, { client_id: other }, { business_id: other }, { purpose: 'campaign' }])('rejects foreign attempt %j', async patch => {
    mount(url => url.pathname.endsWith('/attempts') ? json({ items: [{ ...attempt, ...patch }] }) : undefined)
    await ready(); fireEvent.click(screen.getByRole('button', { name: 'Consultar tentativas' }))
    await screen.findByRole('alert')
    expect(screen.queryByRole('heading', { name: /Tentativa 1/ })).not.toBeInTheDocument()
  })
  it('loads more messages with a bounded cursor and explicit empty attempt history', async () => {
    const { fetch } = mount(url => url.pathname.endsWith('/messages') ? json(url.searchParams.has('cursor') ?
      { items: [{ ...message, id: other }], next_cursor: 'cursor1' } : { items: [message], next_cursor: 'cursor1' }) : undefined)
    await ready()
    fireEvent.click(screen.getByRole('button', { name: 'Mais comunicações' }))
    await screen.findByRole('article', { name: `Comunicação ${other}` })
    expect(screen.queryByRole('button', { name: 'Mais comunicações' })).not.toBeInTheDocument()
    expect(fetch.mock.calls.some(([input]) => new URL(String(input)).searchParams.get('cursor') === 'cursor1')).toBe(true)
  })
  it('never replaces failed history reads with an empty success and can explicitly refresh', async () => {
    let fail = true
    mount(url => url.pathname.endsWith('/messages') && fail ? problem(500) : undefined)
    await screen.findByRole('alert')
    expect(screen.queryByText('Nenhuma comunicação registrada')).not.toBeInTheDocument()
    fail = false
    fireEvent.click(screen.getByRole('button', { name: 'Atualizar resultados de comunicação' }))
    await ready()
  })
  it('paginates attempts without inventing retries or repeating the cursor', async () => {
    mount(url => url.pathname.endsWith('/attempts') ? json(url.searchParams.has('cursor') ?
      { items: [{ ...attempt, id: other }], next_cursor: 'attempt-page' } :
      { items: [{ ...attempt, number: 2 }], next_cursor: 'attempt-page' }) : undefined)
    await ready(); fireEvent.click(screen.getByRole('button', { name: 'Consultar tentativas' }))
    await screen.findByRole('heading', { name: 'Tentativa 2 · Aguardando conciliação' })
    fireEvent.click(screen.getByRole('button', { name: 'Mais tentativas' }))
    await screen.findByRole('heading', { name: 'Tentativa 1 · Aguardando conciliação' })
    expect(screen.queryByRole('button', { name: 'Mais tentativas' })).not.toBeInTheDocument()
  })
  it('does not present a failed attempt query as an absence of attempts and supports explicit retry', async () => {
    let fail = true
    mount(url => url.pathname.endsWith('/attempts') && fail ? problem(500) : undefined)
    await ready(); fireEvent.click(screen.getByRole('button', { name: 'Consultar tentativas' }))
    await screen.findByRole('alert')
    expect(screen.queryByText(/Nenhuma tentativa registrada/)).not.toBeInTheDocument()
    fail = false; fireEvent.click(screen.getByRole('button', { name: 'Atualizar tentativas' }))
    await screen.findByRole('heading', { name: 'Tentativa 1 · Aguardando conciliação' })
  })
  it('refreshes attempt evidence when the logical message version changes without duplicating the message', async () => {
    let reconciled = false
    mount(url => url.pathname.endsWith('/messages') && reconciled ? json({ items: [{ ...message, version: 2, status: 'delivered', reason: '', warnings: [] }] }) :
      url.pathname.endsWith('/attempts') && reconciled ? json({ items: [{ ...attempt, state: 'delivered', accepted_at: instant,
        delivered_at: instant, acceptance_known: true, delivery_confirmed: true, warnings: [] }] }) : undefined)
    await ready(); await openAttempts()
    reconciled = true
    fireEvent.click(screen.getByRole('button', { name: 'Atualizar resultados de comunicação' }))
    await screen.findByRole('heading', { name: 'Tentativa 1 · Entrega confirmada' })
    expect(screen.getAllByRole('article')).toHaveLength(1)
    expect(screen.getByText(/Aceite: comprovado.*Entrega: confirmada por evidência/)).toBeVisible()
  })
  it('does not continue showing cached outcomes after a failed explicit refresh', async () => {
    let fail = false
    mount(url => url.pathname.endsWith('/messages') && fail ? problem(500) : undefined)
    await ready(); fail = true
    fireEvent.click(screen.getByRole('button', { name: 'Atualizar resultados de comunicação' }))
    await screen.findByRole('alert')
    expect(screen.queryByRole('article')).not.toBeInTheDocument()
  })
  it('labels empty history as absence of evidence rather than success or failure', async () => {
    mount(url => url.pathname.endsWith('/messages') ? json({ items: [] }) : undefined)
    await screen.findByText('Nenhuma comunicação registrada')
    expect(screen.getByText(/Isso não comprova envio, entrega ou falha/)).toBeVisible()
  })
  it('shows contradictory evidence and unverified identity as text, not color', async () => {
    mount(url => url.pathname.endsWith('/messages') ? json({ items: [{ ...message, warnings: ['awaiting_reconciliation', 'recipient_identity_unverified', 'contradictory_provider_evidence'] }] }) : undefined)
    await ready()
    expect(screen.getByText(/Identidade da destinatária ainda não verificada/)).toBeVisible()
    expect(screen.getByText(/Evidências contraditórias/)).toBeVisible()
  })
  it('aborts in-flight history and suppresses late results when changing business', async () => {
    let signal: AbortSignal | undefined
    let resolve: ((response: Response) => void) | undefined
    mount((url, init) => url.pathname === `/api/v1/businesses/${bid}/messages` ? new Promise<Response>(r => { resolve = r; signal = init.signal ?? undefined }) :
      url.pathname.includes(other) ? json({ items: [] }) : undefined)
    await screen.findByText('Consultando comunicações…')
    fireEvent.click(screen.getByRole('link', { name: 'Trocar negócio' }))
    fireEvent.click(await screen.findByRole('link', { name: /Outro.*America\/Sao_Paulo/ }))
    fireEvent.click(await screen.findByRole('link', { name: 'Comunicações' }))
    await screen.findByText('Nenhuma comunicação registrada')
    expect(signal?.aborted).toBe(true)
    await act(async () => { resolve?.(json({ items: [message] })) })
    expect(screen.queryByRole('article')).not.toBeInTheDocument()
  })
})
