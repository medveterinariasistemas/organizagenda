import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { createQueryClient } from '../src/query'
import { isWorkspace } from '../src/api/identity'
import { isChannel, isMessageTemplate, isReminderSettings } from '../src/api/messaging'

const bid = '00000000-0000-4000-8000-000000000001'
const cid = '00000000-0000-4000-8000-000000000002'
const tid = '00000000-0000-4000-8000-000000000003'
const sid = '00000000-0000-4000-8000-000000000004'
const channel = { id: cid, business_id: bid, waba_id: '111', phone_number_id: '222', display_phone_number: '+5511999999999',
  verified_name: 'Salão Aurora', enabled: true, provider_status: 'CONNECTED', verification_status: 'VERIFIED', active: true,
  blocked_reason: '', synced_at: '2026-11-02T10:00:00Z', version: 1, template_issues: [] }
const template = { id: tid, business_id: bid, channel_id: cid, provider_id: '444', name: 'lembrete_revisado', language: 'pt_BR',
  category: 'UTILITY', purpose: 'reminder', approval_status: 'APPROVED', parameter_format: 'NAMED',
  variables: ['business_name', 'appointment_date', 'appointment_time'], eligible: true, blocked_reason: '', version: 1 }
const settings = { id: sid, business_id: bid, authorizer_id: sid, enabled: true, lead_minutes: 60,
  template_id: tid, evaluated_at: '2026-11-02T10:00:00Z', version: 1 }
const business = { id: bid, name: 'Salão Aurora', timezone: 'America/Sao_Paulo', active: true, version: 1 }
const json = (value: unknown) => new Response(JSON.stringify(value), { headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'messaging-test' } })
function problem(status: number, code: string) {
  return new Response(JSON.stringify({ type: 'about:blank', title: 'Erro', status, code, request_id: 'messaging-test' }),
    { status, headers: { 'Content-Type': 'application/problem+json', 'X-Request-ID': 'messaging-test' } })
}
type Handler = (url: URL, init: RequestInit) => Response | Promise<Response> | undefined
function mount(handler: Handler = () => undefined, roles = ['owner']) {
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const url = new URL(String(input))
    const result = handler(url, init ?? {})
    if (result) return result
    if (url.pathname.endsWith('/me')) return json({ id: sid, csrf_token: 'csrf', expires_at: '2099-01-01T00:00:00Z',
      account: { id: sid, name: 'Ana', login: 'ana', administrator: false, password_change_required: false, active: true, version: 1 } })
    if (url.pathname === '/api/v1/businesses') return json({ items: [{ ...business, roles }] })
    if (url.pathname.endsWith('/whatsapp-channel')) return json(channel)
    if (url.pathname.endsWith('/message-templates')) return json({ items: url.searchParams.get('purpose') === 'reminder' ? [template] : [] })
    if (url.pathname.endsWith('/reminder-settings')) return json(settings)
    throw new Error(`Unexpected messaging request: ${url.pathname}`)
  })
  render(<QueryClientProvider client={createQueryClient()}><MemoryRouter initialEntries={[`/businesses/${bid}/whatsapp`]}><App /></MemoryRouter></QueryClientProvider>)
  return fetch
}

describe('scoped messaging contracts', () => {
  it('requires explicit current roles and preserves dual-role workspaces', () => {
    expect(isWorkspace({ ...business, roles: ['owner', 'organizer'] })).toBe(true)
    for (const roles of [undefined, [], ['administrator'], ['owner', 'owner']]) expect(isWorkspace({ ...business, roles })).toBe(false)
  })
  it('rejects invalid snapshots, unsafe template variables and nonpositive lead time', () => {
    expect(isChannel(channel)).toBe(true)
    expect(isChannel({ ...channel, enabled: false })).toBe(false)
    expect(isMessageTemplate(template)).toBe(true)
    expect(isMessageTemplate({ ...template, category: 'MARKETING' })).toBe(false)
    expect(isMessageTemplate({ ...template, variables: ['diagnosis'] })).toBe(false)
    expect(isMessageTemplate({ ...template, variables: ['client_first_name'] })).toBe(false)
    expect(isMessageTemplate({ ...template, variables: ['business_name', 'business_name'] })).toBe(false)
    expect(isReminderSettings(settings)).toBe(true)
    for (const lead of [0, -1, 1.5, 2147483648]) expect(isReminderSettings({ ...settings, lead_minutes: lead })).toBe(false)
  })
})

describe('WhatsApp configuration workspace', () => {
  it('keeps a saved reminder configuration distinct from any communication or delivery evidence', async () => {
    let current = settings
    const fetch = mount((url, init) => {
      if (url.pathname.endsWith('/reminder-settings')) {
        if (init.method === 'PUT') current = { ...settings, lead_minutes: 90, version: 2 }
        return json(current)
      }
      if (['/clients', '/campaigns', '/messages'].some(path => url.pathname.endsWith(path))) return json({ items: [] })
      return undefined
    })
    await screen.findByRole('form', { name: 'Editar lembretes' })
    fireEvent.change(screen.getByLabelText('Antecedência em minutos'), { target: { value: '90' } })
    await waitFor(() => expect(screen.getByRole('button', { name: 'Salvar lembretes' })).toBeEnabled())
    fireEvent.click(screen.getByRole('button', { name: 'Salvar lembretes' }))
    expect(await screen.findByText(/Configuração de lembretes salva/)).toHaveTextContent('Isso não confirma envio nem entrega')
    fireEvent.click(screen.getByRole('link', { name: 'Comunicações' }))
    expect(await screen.findByText('Nenhuma comunicação registrada')).toBeVisible()
    expect(screen.getByText(/Isso não comprova envio, entrega ou falha/)).toBeVisible()
    expect(screen.queryByRole('article')).not.toBeInTheDocument()
    const commands = fetch.mock.calls.filter(([, init]) => init?.method && init.method !== 'GET')
    expect(commands).toHaveLength(1)
    expect(new URL(String(commands[0]?.[0])).pathname).toBe(`/api/v1/businesses/${bid}/reminder-settings`)
    expect(commands[0]?.[1]?.method).toBe('PUT')
    expect(fetch.mock.calls.every(([url]) => new URL(String(url)).origin === window.location.origin)).toBe(true)
  })

  it('shows verified identity, local synchronization and models separated by purpose', async () => {
    mount()
    await screen.findByText('Pronto para enviar')
    expect(screen.getByText('+5511999999999')).toBeVisible()
    await screen.findByText('lembrete_revisado')
    expect(screen.getByRole('heading', { name: 'Para campanhas e reativação' })).toBeVisible()
    expect(screen.getByRole('heading', { name: 'Para lembretes de horário' })).toBeVisible()
    expect(screen.getByText(/02\/11\/2026, 07:00/)).toBeVisible()
    expect(screen.getByRole('link', { name: 'WhatsApp' })).toHaveAttribute('aria-current', 'page')
    expect(screen.getByRole('link', { name: 'Agenda' })).not.toHaveAttribute('aria-current')
  })
  it('lets organizers read settings without rendering a write form', async () => {
    const fetch = mount(() => undefined, ['organizer'])
    await screen.findByText(/Como organizadora, você pode consultar/)
    expect(screen.getByText(/1 hora antes do horário/)).toHaveTextContent('Configuração atual: ativada · 1 hora antes do horário.')
    expect(screen.queryByRole('form', { name: 'Editar lembretes' })).not.toBeInTheDocument()
    expect(fetch.mock.calls.some(([, init]) => init?.method === 'PUT')).toBe(false)
  })
  it('allows the responsible role even when another role is also assigned', async () => {
    mount(() => undefined, ['organizer', 'owner'])
    await screen.findByRole('form', { name: 'Editar lembretes' })
  })
  it('represents explicit absence without pretending that arbitrary failures are unconfigured', async () => {
    mount(url => url.pathname.endsWith('/whatsapp-channel') ? problem(409, 'whatsapp_not_configured') :
      url.pathname.endsWith('/reminder-settings') ? problem(409, 'reminders_not_configured') : undefined)
    await screen.findByText('Canal ainda não configurado')
    await screen.findByText(/Lembretes ainda não configurados/)
    expect(screen.getByLabelText('Antecedência em minutos')).toHaveValue(null)
    expect(screen.queryByText('Pronto para enviar')).not.toBeInTheDocument()
  })
  it('shows query failures rather than empty models or an active channel', async () => {
    mount(url => url.pathname.endsWith('/whatsapp-channel') ? problem(500, 'internal_error') : undefined)
    await screen.findByRole('alert')
    expect(screen.queryByText('Canal ainda não configurado')).not.toBeInTheDocument()
    expect(screen.queryByText('Pronto para enviar')).not.toBeInTheDocument()
  })
  it('blocks activation but permits deactivation when the saved model is no longer available', async () => {
    const fetch = mount((url, init) => {
      if (url.pathname.endsWith('/whatsapp-channel')) return json({ ...channel, active: false, enabled: false, blocked_reason: 'channel_disabled',
        template_issues: [{ provider_id: '444', purpose: 'reminder', approval_status: 'REJECTED', reason: 'template_not_approved' }] })
      if (url.pathname.endsWith('/message-templates')) return json({ items: [] })
      if (init.method === 'PUT') return json({ ...settings, enabled: false, version: 2 })
      return undefined
    })
    await screen.findByText(/Modelo não aprovado pelo WhatsApp/)
    await screen.findByText(/Modelo salvo indisponível/)
    expect(screen.getByRole('button', { name: 'Salvar lembretes' })).toBeDisabled()
    fireEvent.change(screen.getByLabelText('Ativação dos lembretes'), { target: { value: 'disabled' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar lembretes' }))
    await screen.findByText(/Configuração de lembretes salva/)
    const put = fetch.mock.calls.find(([, init]) => init?.method === 'PUT')
    expect(JSON.parse(String(put?.[1]?.body))).toEqual({ enabled: false, lead_minutes: 60, template_id: tid, expected_version: 1, confirmation_enabled: false, confirmation_template_id: '' })
    expect(new Headers(put?.[1]?.headers).get('X-CSRF-Token')).toBe('csrf')
  })
  it('validates positive whole minutes and never announces success before persistence', async () => {
    let finish: ((response: Response) => void) | undefined
    const fetch = mount((_url, init) => init.method === 'PUT' ? new Promise<Response>(resolve => { finish = resolve }) : undefined)
    await screen.findByText('lembrete_revisado')
    fireEvent.change(screen.getByLabelText('Antecedência em minutos'), { target: { value: '0' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar lembretes' }))
    expect(screen.getByText('Informe um número inteiro de minutos, a partir de 1.')).toBeVisible()
    expect(fetch.mock.calls.some(([, init]) => init?.method === 'PUT')).toBe(false)
    fireEvent.change(screen.getByLabelText('Antecedência em minutos'), { target: { value: '90' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar lembretes' }))
    await waitFor(() => expect(finish).toBeDefined())
    expect(screen.getByRole('button', { name: 'Salvando…' })).toBeDisabled()
    expect(screen.queryByText(/Configuração de lembretes salva/)).not.toBeInTheDocument()
    finish?.(json({ ...settings, lead_minutes: 90, version: 2 }))
    await screen.findByText(/Configuração de lembretes salva/)
  })
  it('preserves draft after conflict and requires explicit review without automatic replay', async () => {
    let version = 1
    const fetch = mount((url, init) => {
      if (init.method === 'PUT') { version = 2; return problem(409, 'version_conflict') }
      if (url.pathname.endsWith('/reminder-settings')) return json({ ...settings, version })
      return undefined
    })
    await screen.findByText('lembrete_revisado')
    fireEvent.change(screen.getByLabelText('Antecedência em minutos'), { target: { value: '120' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar lembretes' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Atualizar para revisão' }))
    await screen.findByText(/Seus campos foram mantidos/)
    expect(screen.getByLabelText('Antecedência em minutos')).toHaveValue(120)
    expect(fetch.mock.calls.filter(([, init]) => init?.method === 'PUT')).toHaveLength(1)
    fireEvent.click(screen.getByRole('button', { name: 'Salvar lembretes' }))
    await waitFor(() => expect(fetch.mock.calls.filter(([, init]) => init?.method === 'PUT')).toHaveLength(2))
    const puts = fetch.mock.calls.filter(([, init]) => init?.method === 'PUT')
    expect(JSON.parse(String(puts[1]?.[1]?.body)).expected_version).toBe(2)
  })
  it.each([
    { name: 'another business', change: { business_id: sid } },
    { name: 'another channel', change: { channel_id: sid } },
    { name: 'another purpose', change: { purpose: 'campaign', category: 'MARKETING', variables: ['business_name'] } },
  ])('rejects templates from $name instead of offering them for selection', async ({ change }) => {
    mount(url => url.pathname.endsWith('/message-templates') && url.searchParams.get('purpose') === 'reminder' ?
      json({ items: [{ ...template, ...change }] }) : undefined)
    const models = await screen.findByRole('region', { name: 'Modelos por finalidade' })
    await within(models).findByRole('alert')
    expect(screen.queryByRole('option', { name: /^lembrete_revisado/ })).not.toBeInTheDocument()
  })
  it.each([-1, 1.5, 2147483648])('preserves invalid lead %s without sending a command', async value => {
    const fetch = mount()
    await screen.findByText('lembrete_revisado')
    fireEvent.change(screen.getByLabelText('Antecedência em minutos'), { target: { value: String(value) } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar lembretes' }))
    expect(screen.getByText('Informe um número inteiro de minutos, a partir de 1.')).toBeVisible()
    expect(screen.getByLabelText('Antecedência em minutos')).toHaveValue(value)
    expect(fetch.mock.calls.some(([, init]) => init?.method === 'PUT')).toBe(false)
  })
  it('uses expected version zero for first configuration and saves only the selected utility template', async () => {
    const fetch = mount((url, init) => {
      if (init.method === 'PUT') return json(settings)
      if (url.pathname.endsWith('/reminder-settings')) return problem(409, 'reminders_not_configured')
      return undefined
    })
    await screen.findByText('lembrete_revisado')
    expect(screen.getByLabelText('Antecedência em minutos')).toHaveValue(null)
    fireEvent.change(screen.getByLabelText('Antecedência em minutos'), { target: { value: '60' } })
    fireEvent.change(screen.getByLabelText('Modelo de lembrete'), { target: { value: tid } })
    fireEvent.change(screen.getByLabelText('Ativação dos lembretes'), { target: { value: 'enabled' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar lembretes' }))
    await screen.findByText(/Configuração de lembretes salva/)
    const put = fetch.mock.calls.find(([, init]) => init?.method === 'PUT')
    expect(JSON.parse(String(put?.[1]?.body))).toEqual({ enabled: true, lead_minutes: 60, template_id: tid, expected_version: 0, confirmation_enabled: false, confirmation_template_id: '' })
    expect(screen.getByText(/Isso não confirma envio nem entrega/)).toBeVisible()
  })
  it('turns the automatic confirmation on and off independently of the reminder', async () => {
    const fetch = mount((url, init) => {
      if (init.method === 'PUT') return json({ ...settings, confirmation_enabled: true, confirmation_template_id: tid })
      if (url.pathname.endsWith('/reminder-settings')) return problem(409, 'reminders_not_configured')
      return undefined
    })
    await screen.findByText('lembrete_revisado')
    fireEvent.change(screen.getByLabelText('Antecedência em minutos'), { target: { value: '1440' } })
    fireEvent.change(screen.getByLabelText('Modelo de lembrete'), { target: { value: tid } })
    expect(screen.queryByLabelText('Modelo da confirmação')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('checkbox', { name: 'Não enviar confirmação automática' }))
    expect(screen.getByLabelText('Modelo da confirmação')).toHaveValue(tid)
    fireEvent.click(screen.getByRole('button', { name: 'Salvar lembretes' }))
    await screen.findByText(/Configuração de lembretes salva/)
    const put = fetch.mock.calls.find(([, init]) => init?.method === 'PUT')
    expect(JSON.parse(String(put?.[1]?.body))).toEqual({ enabled: false, lead_minutes: 1440, template_id: tid, expected_version: 0, confirmation_enabled: true, confirmation_template_id: tid })
  })
  it('never retries an uncertain write automatically and preserves the draft for explicit review', async () => {
    const fetch = mount((_url, init) => init.method === 'PUT' ? Promise.reject(new TypeError('Connection lost')) : undefined)
    await screen.findByText('lembrete_revisado')
    fireEvent.change(screen.getByLabelText('Antecedência em minutos'), { target: { value: '180' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar lembretes' }))
    await screen.findByRole('button', { name: 'Atualizar para revisão' })
    expect(screen.getByLabelText('Antecedência em minutos')).toHaveValue(180)
    expect(screen.getByRole('button', { name: 'Salvar lembretes' })).toBeDisabled()
    expect(screen.queryByText(/Configuração de lembretes salva/)).not.toBeInTheDocument()
    expect(fetch.mock.calls.filter(([, init]) => init?.method === 'PUT')).toHaveLength(1)
  })
  it('does not present malformed or foreign channel snapshots as connected', async () => {
    mount(url => url.pathname.endsWith('/whatsapp-channel') ? json({ ...channel, business_id: sid }) : undefined)
    await screen.findByRole('alert')
    expect(screen.queryByText('Pronto para enviar')).not.toBeInTheDocument()
    expect(screen.queryByText('Canal ainda não configurado')).not.toBeInTheDocument()
  })
  it('aborts pending writes on business switch and never shows the old success in the new workspace', async () => {
    let signal: AbortSignal | undefined
    let finish: ((response: Response) => void) | undefined
    mount((url, init) => {
      if (url.pathname === '/api/v1/businesses') return json({ items: [
        { ...business, roles: ['owner'] }, { ...business, id: sid, name: 'Outro negócio', roles: ['owner'] },
      ] })
      if (init.method === 'PUT') { signal = init.signal ?? undefined; return new Promise<Response>(resolve => { finish = resolve }) }
      if (url.pathname.includes(sid) && url.pathname.endsWith('/whatsapp-channel')) return problem(409, 'whatsapp_not_configured')
      if (url.pathname.includes(sid) && url.pathname.endsWith('/reminder-settings')) return problem(409, 'reminders_not_configured')
      return undefined
    })
    await screen.findByText('lembrete_revisado')
    fireEvent.click(screen.getByRole('button', { name: 'Salvar lembretes' }))
    await waitFor(() => expect(finish).toBeDefined())
    fireEvent.click(screen.getByRole('link', { name: 'Trocar negócio' }))
    fireEvent.click(await screen.findByRole('link', { name: /Outro negócio/ }))
    fireEvent.click(await screen.findByRole('link', { name: 'WhatsApp' }))
    await screen.findByText('Canal ainda não configurado')
    expect(signal?.aborted).toBe(true)
    finish?.(json({ ...settings, version: 2 }))
    await waitFor(() => expect(screen.queryByText(/Configuração de lembretes salva/)).not.toBeInTheDocument())
    expect(screen.getByLabelText('Antecedência em minutos')).toHaveValue(null)
  })
})
