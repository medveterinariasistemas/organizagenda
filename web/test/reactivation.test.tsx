import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { businessQueryKey, createQueryClient } from '../src/query'
import { isReactivationRule } from '../src/api/messaging'

const bid = '00000000-0000-4000-8000-000000000001', sid = '00000000-0000-4000-8000-000000000002'
const cid = '00000000-0000-4000-8000-000000000003', tid = '00000000-0000-4000-8000-000000000004'
const rid = '00000000-0000-4000-8000-000000000005'
const business = { id: bid, name: 'Salão Aurora', timezone: 'America/Sao_Paulo', active: true, version: 1 }
const rule = { id: rid, business_id: bid, authorizer_id: sid, enabled: true, inactive_days: 30, template_id: tid, version: 1 }
const channel = { id: cid, business_id: bid, waba_id: '111', phone_number_id: '222', display_phone_number: '+5511999999999',
  verified_name: 'Aurora', enabled: true, provider_status: 'CONNECTED', verification_status: 'VERIFIED', active: true,
  blocked_reason: '', synced_at: '2026-11-02T10:00:00Z', version: 1, template_issues: [] }
const template = { id: tid, business_id: bid, channel_id: cid, provider_id: '333', name: 'convite_revisado', language: 'pt_BR',
  category: 'MARKETING', purpose: 'campaign', approval_status: 'APPROVED', parameter_format: 'NAMED', variables: ['business_name'],
  eligible: true, blocked_reason: '', version: 1 }
const json = (data: unknown) => new Response(JSON.stringify(data), { headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'reactivation-test' } })
const problem = (status: number, code: string) => new Response(JSON.stringify({
  type: 'about:blank', title: 'Erro', status, code, request_id: 'reactivation-test',
}), { status, headers: { 'Content-Type': 'application/problem+json', 'X-Request-ID': 'reactivation-test' } })
type Handler = (url: URL, init: RequestInit) => Response | Promise<Response> | undefined
function mount(handler: Handler = () => undefined, roles = ['organizer']) {
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const url = new URL(String(input)), options = init ?? {}
    const result = handler(url, options); if (result) return result
    if (url.pathname.endsWith('/me')) return json({ id: sid, csrf_token: 'csrf', expires_at: '2099-01-01T00:00:00Z',
      account: { id: sid, name: 'Ana', login: 'ana', active: true, administrator: false, password_change_required: false, version: 1 } })
    if (url.pathname === '/api/v1/businesses') return json({ items: [{ ...business, roles }] })
    if (url.pathname.endsWith('/whatsapp-channel')) return json(channel)
    if (url.pathname.endsWith('/message-templates')) return json({ items: [template] })
    if (url.pathname.endsWith('/reactivation-rule')) return json(rule)
    throw new Error(`Unexpected reactivation request: ${url.pathname}`)
  })
  const client = createQueryClient()
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[`/businesses/${bid}/reactivation`]}><App /></MemoryRouter></QueryClientProvider>)
  return { fetch, client }
}
async function ready() { await screen.findByRole('option', { name: 'convite_revisado · pt_BR' }) }

describe('reactivation contract', () => {
  it('requires an explicit saved version, current authorizer and positive int32 inactivity', () => {
    expect(isReactivationRule(rule)).toBe(true)
    expect(isReactivationRule({ ...rule, inactive_days: 2147483647 })).toBe(true)
    for (const days of [0, -1, 1.5, 2147483648, '30', undefined]) expect(isReactivationRule({ ...rule, inactive_days: days })).toBe(false)
    expect(isReactivationRule({ ...rule, version: 0 })).toBe(false)
    expect(isReactivationRule({ ...rule, authorizer_id: '' })).toBe(false)
  })
})
describe('reactivation configuration', () => {
  it('does not turn a successfully saved rule into a fabricated communication or delivery', async () => {
    let current = rule
    const { fetch } = mount((url, init) => {
      if (url.pathname.endsWith('/reactivation-rule')) {
        if (init.method === 'PUT') current = { ...rule, inactive_days: 45, version: 2 }
        return json(current)
      }
      if (['/clients', '/campaigns', '/messages'].some(path => url.pathname.endsWith(path))) return json({ items: [] })
      return undefined
    }, ['owner'])
    await ready()
    fireEvent.change(screen.getByLabelText('Dias de inatividade'), { target: { value: '45' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar reativação' }))
    expect(await screen.findByText('Regra de reativação salva. Isso não confirma envio, aceite nem entrega.')).toBeVisible()
    fireEvent.click(screen.getByRole('link', { name: 'Comunicações' }))
    expect(await screen.findByText('Nenhuma comunicação registrada')).toBeVisible()
    expect(screen.getByText(/Isso não comprova envio, entrega ou falha/)).toBeVisible()
    expect(screen.queryByRole('article')).not.toBeInTheDocument()
    const commands = fetch.mock.calls.filter(([, init]) => init?.method && init.method !== 'GET')
    expect(commands).toHaveLength(1)
    expect(new URL(String(commands[0]?.[0])).pathname).toBe(`/api/v1/businesses/${bid}/reactivation-rule`)
    expect(commands[0]?.[1]?.method).toBe('PUT')
    expect(fetch.mock.calls.every(([url]) => new URL(String(url)).origin === window.location.origin)).toBe(true)
  })

  it.each([['owner'], ['organizer']])('allows the current %s role to configure and explains immutable cycles and shared frequency', async role => {
    mount(() => undefined, [role])
    await ready()
    expect(screen.getByRole('form', { name: 'Editar reativação' })).toBeVisible()
    expect(screen.getByText(/Quem nunca concluiu um atendimento não recebe/)).toBeVisible()
    expect(screen.getByText(/Só uma nova visita concluída libera outra/)).toBeVisible()
    expect(screen.getByText(/uma mensagem de marketing a cada 7 dias, somando reativação e campanhas/)).toBeVisible()
    expect(screen.getByText(/confere de novo autorização, número, canal e modelo/)).toBeVisible()
    if (role === 'owner') expect(screen.getByRole('link', { name: 'Reativação' })).toHaveAttribute('aria-current', 'page')
    else expect(screen.queryByRole('link', { name: 'Reativação' })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Agenda' })).not.toHaveAttribute('aria-current')
  })
  it('has no implicit inactivity default and creates with CSRF and expected version zero', async () => {
    const { fetch } = mount((url, init) => {
      if (init.method === 'PUT') return json(rule)
      if (url.pathname.endsWith('/reactivation-rule')) return problem(409, 'reactivation_not_configured')
      return undefined
    })
    await ready()
    expect(screen.getByLabelText('Dias de inatividade')).toHaveValue('')
    fireEvent.change(screen.getByLabelText('Dias de inatividade'), { target: { value: '30' } })
    fireEvent.change(screen.getByLabelText('Modelo de marketing da reativação'), { target: { value: tid } })
    fireEvent.change(screen.getByLabelText('Ativação da reativação'), { target: { value: 'enabled' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar reativação' }))
    await screen.findByText('Regra de reativação salva. Isso não confirma envio, aceite nem entrega.')
    const command = fetch.mock.calls.find(([, init]) => init?.method === 'PUT')
    expect(JSON.parse(String(command?.[1]?.body))).toEqual({ enabled: true, inactive_days: 30, template_id: tid, expected_version: 0 })
    expect(new Headers(command?.[1]?.headers).get('X-CSRF-Token')).toBe('csrf')
  })
  it.each(['', '0', '-1', '1.5', '2147483648'])('preserves invalid inactivity %s without writing', async value => {
    const { fetch } = mount()
    await ready()
    fireEvent.change(screen.getByLabelText('Dias de inatividade'), { target: { value } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar reativação' }))
    expect(screen.getByText('Informe um número inteiro de dias, a partir de 1.')).toBeVisible()
    expect(screen.getByLabelText('Dias de inatividade')).toHaveValue(value)
    expect(fetch.mock.calls.some(([, init]) => init?.method === 'PUT')).toBe(false)
  })
  it('blocks activation but permits a saved rule to be disabled with an unavailable channel and model', async () => {
    const { fetch } = mount((url, init) => {
      if (init.method === 'PUT') return json({ ...rule, enabled: false, version: 2 })
      if (url.pathname.endsWith('/whatsapp-channel')) return json({ ...channel, enabled: false, active: false, blocked_reason: 'channel_disabled' })
      if (url.pathname.endsWith('/message-templates')) return json({ items: [] })
      return undefined
    })
    await screen.findByText('Canal desativado pela administração.')
    expect(screen.getByRole('button', { name: 'Salvar reativação' })).toBeDisabled()
    fireEvent.change(screen.getByLabelText('Ativação da reativação'), { target: { value: 'disabled' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar reativação' }))
    await screen.findByText('Regra de reativação salva. Isso não confirma envio, aceite nem entrega.')
    const command = fetch.mock.calls.find(([, init]) => init?.method === 'PUT')
    expect(JSON.parse(String(command?.[1]?.body))).toEqual({ enabled: false, inactive_days: 30, template_id: tid, expected_version: 1 })
  })
  it('never treats arbitrary read failures as an unconfigured rule', async () => {
    mount(url => url.pathname.endsWith('/reactivation-rule') ? problem(500, 'internal_error') : undefined)
    await screen.findByRole('alert')
    expect(screen.queryByText(/Nenhuma regra configurada ainda/)).not.toBeInTheDocument()
    expect(screen.queryByRole('form', { name: 'Editar reativação' })).not.toBeInTheDocument()
  })
  it('does not convert another conflict code into an absent rule', async () => {
    mount(url => url.pathname.endsWith('/reactivation-rule') ? problem(409, 'whatsapp_not_configured') : undefined)
    await screen.findByRole('alert')
    expect(screen.queryByText(/Nenhuma regra configurada ainda/)).not.toBeInTheDocument()
    expect(screen.queryByRole('form', { name: 'Editar reativação' })).not.toBeInTheDocument()
  })
  it('accepts the exact maximum inactivity without rounding or clamping it', async () => {
    const { fetch } = mount((_url, init) => init.method === 'PUT' ? json({ ...rule, inactive_days: 2147483647, version: 2 }) : undefined)
    await ready()
    fireEvent.change(screen.getByLabelText('Dias de inatividade'), { target: { value: '2147483647' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar reativação' }))
    await screen.findByText('Regra de reativação salva. Isso não confirma envio, aceite nem entrega.')
    const command = fetch.mock.calls.find(([, init]) => init?.method === 'PUT')
    expect(JSON.parse(String(command?.[1]?.body)).inactive_days).toBe(2147483647)
  })
  it('preserves editable input after a definitive server validation error without reporting success', async () => {
    const { fetch } = mount((_url, init) => init.method === 'PUT' ? problem(422, 'invalid_input') : undefined)
    await ready()
    fireEvent.change(screen.getByLabelText('Dias de inatividade'), { target: { value: '45' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar reativação' }))
    await screen.findByText('Confira os dias inteiros positivos e o modelo. Seus campos foram preservados.')
    await waitFor(() => expect(screen.getByRole('button', { name: 'Salvar reativação' })).toBeEnabled())
    expect(screen.getByLabelText('Dias de inatividade')).toHaveValue('45')
    expect(fetch.mock.calls.filter(([, init]) => init?.method === 'PUT')).toHaveLength(1)
    expect(screen.queryByText('Regra de reativação salva. Isso não confirma envio, aceite nem entrega.')).not.toBeInTheDocument()
  })
  it('does not acknowledge persistence while the command is still pending', async () => {
    let finish: ((response: Response) => void) | undefined
    const { fetch } = mount((_url, init) => init.method === 'PUT' ? new Promise<Response>(resolve => { finish = resolve }) : undefined)
    await ready()
    fireEvent.click(screen.getByRole('button', { name: 'Salvar reativação' }))
    await waitFor(() => expect(finish).toBeDefined())
    expect(screen.getByRole('button', { name: 'Salvando…' })).toBeDisabled()
    expect(screen.queryByText('Regra de reativação salva. Isso não confirma envio, aceite nem entrega.')).not.toBeInTheDocument()
    expect(fetch.mock.calls.filter(([, init]) => init?.method === 'PUT')).toHaveLength(1)
    finish?.(json({ ...rule, version: 2 }))
    await screen.findByText('Regra de reativação salva. Isso não confirma envio, aceite nem entrega.')
  })
  it('preserves draft after conflict and only uses the reviewed current version on a new explicit save', async () => {
    let version = 1
    const { fetch } = mount((url, init) => {
      if (init.method === 'PUT') {
        if (version === 1) { version = 2; return problem(409, 'version_conflict') }
        return json({ ...rule, inactive_days: 60, version: 3 })
      }
      if (url.pathname.endsWith('/reactivation-rule')) return json({ ...rule, inactive_days: version === 1 ? 30 : 45, version })
      return undefined
    })
    await ready()
    fireEvent.change(screen.getByLabelText('Dias de inatividade'), { target: { value: '60' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar reativação' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Consultar regra para revisão' }))
    await screen.findByText(/Regra atualizada com a versão mais recente. Seus campos foram mantidos/)
    expect(screen.getByLabelText('Dias de inatividade')).toHaveValue('60')
    expect(fetch.mock.calls.filter(([, init]) => init?.method === 'PUT')).toHaveLength(1)
    fireEvent.click(screen.getByRole('button', { name: 'Salvar reativação' }))
    await screen.findByText('Regra de reativação salva. Isso não confirma envio, aceite nem entrega.')
    const commands = fetch.mock.calls.filter(([, init]) => init?.method === 'PUT')
    expect(JSON.parse(String(commands[1]?.[1]?.body)).expected_version).toBe(2)
  })
  it.each(['network', 'protocol', 'server'])('requires review rather than replay after %s uncertainty', async kind => {
    const { fetch } = mount((_url, init) => init.method !== 'PUT' ? undefined :
      kind === 'network' ? Promise.reject(new TypeError('Connection lost')) : kind === 'protocol' ? json({}) : problem(500, 'internal_error'))
    await ready()
    fireEvent.change(screen.getByLabelText('Dias de inatividade'), { target: { value: '90' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar reativação' }))
    await screen.findByRole('button', { name: 'Consultar regra para revisão' })
    expect(screen.getByRole('button', { name: 'Salvar reativação' })).toBeDisabled()
    expect(screen.getByLabelText('Dias de inatividade')).toHaveValue('90')
    expect(fetch.mock.calls.filter(([, init]) => init?.method === 'PUT')).toHaveLength(1)
    expect(screen.queryByText('Regra de reativação salva. Isso não confirma envio, aceite nem entrega.')).not.toBeInTheDocument()
  })
  it('retains the editor and draft across a failed background read and requires successful review', async () => {
    let fail = false
    const { client, fetch } = mount(url => url.pathname.endsWith('/reactivation-rule') && fail ? problem(500, 'internal_error') : undefined)
    await ready()
    fireEvent.change(screen.getByLabelText('Dias de inatividade'), { target: { value: '75' } })
    fail = true
    await act(async () => { await client.invalidateQueries({ queryKey: businessQueryKey({ sessionKey: sid, businessId: bid }, 'messaging', 'reactivation') }) })
    await screen.findByText(/A última leitura falhou/)
    expect(screen.getByLabelText('Dias de inatividade')).toHaveValue('75')
    expect(screen.getByRole('button', { name: 'Salvar reativação' })).toBeDisabled()
    expect(fetch.mock.calls.some(([, init]) => init?.method === 'PUT')).toBe(false)
    fail = false
    fireEvent.click(screen.getByRole('button', { name: 'Consultar regra para revisão' }))
    await screen.findByText(/Regra atualizada com a versão mais recente. Seus campos foram mantidos/)
    expect(screen.getByLabelText('Dias de inatividade')).toHaveValue('75')
    expect(screen.getByRole('button', { name: 'Salvar reativação' })).toBeEnabled()
  })
  it('does not unlock an uncertain write when the explicit review also fails', async () => {
    let reads = 0
    const { fetch } = mount((url, init) => {
      if (init.method === 'PUT') return Promise.reject(new TypeError('Connection lost'))
      if (url.pathname.endsWith('/reactivation-rule') && ++reads > 1) return problem(500, 'internal_error')
      return undefined
    })
    await ready()
    fireEvent.change(screen.getByLabelText('Dias de inatividade'), { target: { value: '55' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar reativação' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Consultar regra para revisão' }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Consultar regra para revisão' })).toBeEnabled())
    expect(screen.getByRole('button', { name: 'Salvar reativação' })).toBeDisabled()
    expect(screen.getByLabelText('Dias de inatividade')).toHaveValue('55')
    expect(fetch.mock.calls.filter(([, init]) => init?.method === 'PUT')).toHaveLength(1)
  })
  it('rejects a foreign rule before displaying its saved configuration or editor', async () => {
    mount(url => url.pathname.endsWith('/reactivation-rule') ? json({ ...rule, business_id: sid }) : undefined)
    await screen.findByRole('alert')
    expect(screen.queryByRole('form', { name: 'Editar reativação' })).not.toBeInTheDocument()
  })
  it('rejects a utility model instead of making it available for activation', async () => {
    mount(url => url.pathname.endsWith('/message-templates') ? json({ items: [{ ...template, purpose: 'reminder', category: 'UTILITY' }] }) : undefined)
    await screen.findByRole('alert')
    expect(screen.queryByRole('option', { name: 'convite_revisado · pt_BR' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Salvar reativação' })).toBeDisabled()
  })
  it('aborts pending writes on business switch and ignores old late acknowledgments', async () => {
    let signal: AbortSignal | undefined, finish: ((response: Response) => void) | undefined
    mount((url, init) => {
      if (url.pathname === '/api/v1/businesses') return json({ items: [
        { ...business, roles: ['organizer'] }, { ...business, id: sid, name: 'Outro negócio', roles: ['owner'] },
      ] })
      if (init.method === 'PUT') { signal = init.signal ?? undefined; return new Promise<Response>(resolve => { finish = resolve }) }
      if (url.pathname.includes(sid) && url.pathname.endsWith('/reactivation-rule')) return problem(409, 'reactivation_not_configured')
      if (url.pathname.includes(sid) && url.pathname.endsWith('/whatsapp-channel')) return problem(409, 'whatsapp_not_configured')
      if (url.pathname.endsWith('/professionals') || url.pathname.endsWith('/services') || url.pathname.endsWith('/appointments')) return json({ items: [] })
      return undefined
    })
    await ready()
    fireEvent.click(screen.getByRole('button', { name: 'Salvar reativação' }))
    await waitFor(() => expect(finish).toBeDefined())
    fireEvent.click(screen.getByRole('link', { name: 'Trocar negócio' }))
    fireEvent.click(await screen.findByRole('link', { name: /Outro negócio/ }))
    fireEvent.click(await screen.findByRole('link', { name: 'Reativação' }))
    await screen.findByText(/Nenhuma regra configurada ainda/)
    expect(signal?.aborted).toBe(true)
    finish?.(json({ ...rule, version: 2 }))
    await waitFor(() => expect(screen.queryByText('Regra de reativação salva. Isso não confirma envio, aceite nem entrega.')).not.toBeInTheDocument())
    expect(screen.getByLabelText('Dias de inatividade')).toHaveValue('')
  })
})
