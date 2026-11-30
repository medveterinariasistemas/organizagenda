import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { createQueryClient } from '../src/query'
import { isClient, isConsentEvent, isConsumption, isPermissions, isPhone, type Client, type Permissions } from '../src/api/clients'

const bid = '00000000-0000-4000-8000-000000000001'
const id = '00000000-0000-4000-8000-000000000002'
const sid = '00000000-0000-4000-8000-000000000003'
const business = { id: bid, name: 'Salão', timezone: 'America/Sao_Paulo', active: true, version: 1, roles: ['owner'] }
const client: Client = { id, business_id: bid, name: 'Lia', phone: '+5511999999999', version: 1, destination_version: 1 }
const permissions: Permissions = { client_id: id, destination: client.phone!, destination_version: 1, permissions: [
  { purpose: 'campaign', state: 'not_granted', version: 0, last_event: null },
  { purpose: 'reminder', state: 'not_granted', version: 0, last_event: null },
] }
const event = { id: sid, business_id: bid, client_id: id, purpose: 'campaign', destination: client.phone, destination_version: 1, state: 'granted',
  source: 'Formulário assinado', occurred_at: '2025-01-15T10:00:00-03:00', recorded_at: '2025-01-15T13:00:01Z', actor_id: sid, version: 1 }
const consumption = { id: sid, appointment_id: sid, client_id: id, professional_id: sid, service_id: sid, client_name: 'Lia antiga',
  professional_name: 'Bia antiga', service_name: 'Corte antigo', duration_minutes: 30, occurred_at: '2025-01-15T13:00:00Z', recorded_at: '2025-01-16T13:00:00Z' }
const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'unit' } })
const conflict = () => new Response(JSON.stringify({ type: 'about:blank', title: 'Conflito', status: 409, code: 'destination_changed', request_id: 'unit' }),
  { status: 409, headers: { 'Content-Type': 'application/problem+json', 'X-Request-ID': 'unit' } })
type Handler = (url: URL, init: RequestInit) => Response | Promise<Response> | undefined
function mount(handler: Handler = () => undefined, cache = createQueryClient(), role: 'owner' | 'organizer' = 'owner') {
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init = {}) => {
    const url = new URL(String(input))
    const result = handler(url, init); if (result) return result
    if (url.pathname.endsWith('/me')) return json({ id: sid, csrf_token: 'csrf', expires_at: '2099-01-01T00:00:00Z',
      account: { id: sid, name: 'Ana', login: 'ana', administrator: false, password_change_required: false, active: true, version: 1 } })
    if (url.pathname === '/api/v1/businesses') return json({ items: [{ ...business, roles: [role] }] })
    if (url.pathname.endsWith('/clients')) return json({ items: [client] })
    if (url.pathname.endsWith('/consents')) return json(permissions)
    if (url.pathname.endsWith(`/clients/${id}`)) return json(client)
    if (url.pathname.endsWith('/relationship')) return json({ client_id: id, timezone: 'America/Sao_Paulo',
      has_completed_attendance: false, last_visit: null, last_appointment_id: null })
    return json({ items: [] })
  })
  render(<QueryClientProvider client={cache}><MemoryRouter initialEntries={[`/businesses/${bid}/clients`]}><App /></MemoryRouter></QueryClientProvider>)
  return fetch
}
async function open() {
  fireEvent.click(await screen.findByRole('button', { name: 'Abrir Lia' }))
  const profile = await screen.findByRole('region', { name: 'Perfil da cliente' })
  expect(screen.getByRole('link', { name: 'Voltar' })).toHaveAttribute('href', `/businesses/${bid}/clients`)
  expect(screen.queryByRole('button', { name: 'Buscar' })).not.toBeInTheDocument()
  expect(screen.queryByRole('table')).not.toBeInTheDocument()
  return profile
}

describe('client protocol guards', () => {
  it('validates explicit international destinations and versioned client data', () => {
    expect(isPhone('+55 (11) 99999-9999')).toBe(true)
    expect(isPhone('11999999999')).toBe(false)
    expect(isClient(client)).toBe(true)
    expect(isClient({ ...client, destination_version: 0 })).toBe(false)
    expect(isClient({ ...client, phone: 'local' })).toBe(false)
  })
  it('requires both independent permissions and consistent scoped evidence', () => {
    expect(isPermissions(permissions)).toBe(true)
    expect(isPermissions({ ...permissions, permissions: [permissions.permissions[0], permissions.permissions[0]] })).toBe(false)
    expect(isPermissions({ ...permissions, permissions: [{ ...permissions.permissions[0], version: 1 }, permissions.permissions[1]] })).toBe(false)
    expect(isConsentEvent(event)).toBe(true)
    expect(isConsentEvent({ ...event, purpose: 'all' })).toBe(false)
    expect(isConsumption(consumption)).toBe(true)
    expect(isConsumption({ ...consumption, occurred_at: 'yesterday' })).toBe(false)
  })
})
describe('client profiles', () => {
  it.each(['owner', 'organizer'] as const)('keeps a %s client edit pending and uncached until a single acknowledged save', async role => {
    const cache = createQueryClient()
    const updated = { ...client, name: 'Lia revisada', version: 2 }
    const writes: RequestInit[] = []
    let committed = false
    let finish!: (response: Response) => void
    mount((url, init) => {
      if (url.pathname.endsWith(`/clients/${id}`) && init.method === 'PATCH') {
        writes.push(init)
        return new Promise<Response>(resolve => { finish = resolve })
      }
      if (url.pathname.endsWith('/clients')) return json({ items: [committed ? updated : client] })
      return undefined
    }, cache, role)
    await open()
    fireEvent.change(screen.getByLabelText('Nome da cliente'), { target: { value: updated.name } })
    const form = screen.getByLabelText('Nome da cliente').closest('form')
    if (!form) throw new Error('Client form was not rendered')
    fireEvent.submit(form)
    fireEvent.submit(form)
    await waitFor(() => expect(writes).toHaveLength(1))
    expect(form).toHaveAttribute('aria-busy', 'true')
    expect(screen.getByLabelText('Nome da cliente')).toBeDisabled()
    expect(screen.getByLabelText('Telefone WhatsApp')).toBeDisabled()
    expect(screen.queryByText('Cliente salva.')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Abrir Lia revisada' })).not.toBeInTheDocument()
    expect(JSON.stringify(cache.getQueryCache().getAll().map(query => query.state.data))).not.toContain(updated.name)
    expect(JSON.parse(String(writes[0]?.body))).toEqual({ name: updated.name, phone: client.phone, expected_version: 1 })
    expect(new Headers(writes[0]?.headers).get('X-CSRF-Token')).toBe('csrf')
    await act(async () => { committed = true; finish(json(updated)) })
    expect(await screen.findByText('Cliente salva.')).toBeVisible()
    expect(screen.getByLabelText('Nome da cliente')).toHaveValue(updated.name)
    expect(screen.getByLabelText('Nome da cliente')).toBeEnabled()
    expect(screen.queryByRole('button', { name: 'Buscar' })).not.toBeInTheDocument()
    expect(cache.getMutationCache().getAll()).toHaveLength(0)
    expect(writes).toHaveLength(1)
    fireEvent.click(screen.getByRole('link', { name: 'Voltar' }))
    expect(await screen.findByRole('button', { name: 'Abrir Lia revisada' })).toBeVisible()
    expect(screen.queryByLabelText('Nome da cliente')).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Voltar' })).not.toBeInTheDocument()
  })

  it.each(['validation', 'server', 'network', 'protocol'] as const)('preserves client fields after an explicit %s failure without changing the saved list', async failure => {
    let writes = 0
    const cache = createQueryClient()
    mount((url, init) => {
      if (!url.pathname.endsWith(`/clients/${id}`) || init.method !== 'PATCH') return
      writes++
      if (failure === 'network') return Promise.reject(new TypeError('offline'))
      if (failure === 'protocol') return json({ ...client, business_id: sid })
      const status = failure === 'validation' ? 422 : 500
      return new Response(JSON.stringify({
        type: 'about:blank', title: 'Erro', status, code: 'failure', request_id: 'unit',
        ...(failure === 'validation' ? { field_errors: { name: 'Revise o nome informado.', phone: 'Revise o telefone informado.' } } : {}),
      }), { status, headers: { 'Content-Type': 'application/problem+json', 'X-Request-ID': 'unit' } })
    }, cache)
    await open()
    fireEvent.change(screen.getByLabelText('Nome da cliente'), { target: { value: 'Rascunho preservado' } })
    fireEvent.change(screen.getByLabelText('Telefone WhatsApp'), { target: { value: '+5511888888888' } })
    fireEvent.click(screen.getByRole('button', { name: /^Salvar$/ }))
    const alert = await screen.findByRole('alert')
    if (failure === 'validation') {
      expect(alert).toHaveTextContent('name: Revise o nome informado.')
      expect(alert).toHaveTextContent('phone: Revise o telefone informado.')
    }
    expect(screen.getByLabelText('Nome da cliente')).toHaveValue('Rascunho preservado')
    expect(screen.getByLabelText('Telefone WhatsApp')).toHaveValue('+5511888888888')
    expect(screen.getByRole('button', { name: /^Salvar$/ })).toBeEnabled()
    expect(screen.queryByText('Cliente salva.')).not.toBeInTheDocument()
    expect(JSON.stringify(cache.getQueryCache().getAll().map(query => query.state.data))).not.toContain('Rascunho preservado')
    expect(writes).toBe(1)
    fireEvent.click(screen.getByRole('link', { name: 'Voltar' }))
    expect(await screen.findByRole('button', { name: 'Abrir Lia' })).toBeVisible()
    expect(screen.queryByRole('button', { name: /Rascunho preservado/ })).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Nome da cliente')).not.toBeInTheDocument()
  })

  it('aborts a client edit on business exit and ignores its late response and cached data in the next workspace', async () => {
    const other = { ...business, id: '00000000-0000-4000-8000-000000000099', name: 'Outro salão' }
    const cache = createQueryClient()
    let signal: AbortSignal | undefined
    let finish!: (response: Response) => void
    mount((url, init) => {
      if (url.pathname === '/api/v1/businesses') return json({ items: [business, other] })
      if (url.pathname.endsWith(`/clients/${id}`) && init.method === 'PATCH') {
        signal = init.signal ?? undefined
        return new Promise<Response>(resolve => { finish = resolve })
      }
      if (url.pathname.startsWith(`/api/v1/businesses/${other.id}/`)) {
        if (url.pathname.endsWith('/appointments')) return json({ date: url.searchParams.get('date'), timezone: other.timezone, items: [] })
        if (url.pathname.endsWith('/professionals') || url.pathname.endsWith('/clients')) return json({ items: [] })
        throw new Error('Unexpected API path in the second workspace')
      }
      return undefined
    }, cache)
    await open()
    fireEvent.change(screen.getByLabelText('Nome da cliente'), { target: { value: 'Rascunho privado' } })
    fireEvent.click(screen.getByRole('button', { name: /^Salvar$/ }))
    await waitFor(() => expect(signal).toBeDefined())
    fireEvent.click(screen.getByRole('link', { name: 'Trocar negócio' }))
    await screen.findByRole('heading', { name: 'Escolha um negócio' })
    expect(signal?.aborted).toBe(true)
    await act(async () => { finish(json({ ...client, name: 'Resposta antiga', version: 2 })) })
    fireEvent.click(screen.getByRole('link', { name: /Outro salão/ }))
    await screen.findByRole('heading', { level: 1, name: other.name })
    fireEvent.click(screen.getByRole('link', { name: 'Clientes' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Nova cliente' }))
    expect(await screen.findByLabelText('Nome da cliente')).toHaveValue('')
    expect(screen.getByLabelText('Telefone WhatsApp')).toHaveValue('')
    expect(screen.queryByRole('button', { name: 'Abrir Lia' })).not.toBeInTheDocument()
    expect(screen.queryByText('Cliente salva.')).not.toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(cache.getQueryCache().getAll().some(query => query.queryKey[3] === bid)).toBe(false)
    expect(JSON.stringify(cache.getQueryCache().getAll().map(query => query.state.data))).not.toMatch(/Rascunho privado|Resposta antiga/)
    expect(cache.getMutationCache().getAll()).toHaveLength(0)
  })

  it('leaves a half-edited profile without saving when Voltar is used', async () => {
    const fetch = mount()
    await open()
    fireEvent.change(screen.getByLabelText('Nome da cliente'), { target: { value: 'Rascunho abandonado' } })
    fireEvent.click(screen.getByRole('link', { name: 'Voltar' }))
    expect(await screen.findByRole('button', { name: 'Abrir Lia' })).toBeVisible()
    expect(screen.queryByText('Rascunho abandonado')).not.toBeInTheDocument()
    expect(fetch.mock.calls.some(([, init]) => init?.method === 'PATCH' || init?.method === 'POST')).toBe(false)
    fireEvent.click(screen.getByRole('button', { name: 'Abrir Lia' }))
    expect(await screen.findByLabelText('Nome da cliente')).toHaveValue('Lia')
  })
  it('searches by name or phone using the business-scoped q parameter', async () => {
    const fetch = mount()
    await screen.findByRole('button', { name: 'Abrir Lia' })
    fireEvent.change(screen.getByLabelText('Nome ou telefone'), { target: { value: '5511999' } })
    fireEvent.click(screen.getByRole('button', { name: 'Buscar' }))
    await waitFor(() => expect(fetch.mock.calls.some(([url]) => String(url).includes('q=5511999'))).toBe(true))
  })
  it('shows last visit and switches quick filters to the CRM segment without a free-text search', async () => {
    const recent = new Date(Date.now() - 12 * 86_400_000).toISOString()
    const fetch = mount(url => {
      if (url.pathname.endsWith('/clients') && !url.searchParams.get('q')) return json({ items: [{ ...client, last_visit: recent }] })
      if (url.pathname.endsWith('/client-segments')) return json({ timezone: 'America/Sao_Paulo', as_of: '2026-11-24T12:00:00Z',
        items: [{ ...client, name: 'Mia', id: '00000000-0000-4000-8000-0000000000f1', has_completed_attendance: false, last_visit: null, last_appointment_id: null }] })
      return undefined
    })
    const row = (await screen.findByRole('button', { name: 'Abrir Lia' })).closest('tr')!
    expect(within(row).getByText('(11) 99999-9999')).toBeVisible()
    expect(within(row).getByText('há 12 dias')).toBeVisible()
    fireEvent.click(screen.getByRole('button', { name: 'Nunca atendidas' }))
    await screen.findByRole('button', { name: 'Abrir Mia' })
    expect(screen.getByRole('button', { name: 'Nunca atendidas' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByText('Nunca atendida')).toBeVisible()
    const segment = fetch.mock.calls.map(([url]) => new URL(String(url))).find(url => url.pathname.endsWith('/client-segments'))
    expect(segment?.searchParams.get('history')).toBe('none')
    fireEvent.click(screen.getByRole('button', { name: 'Sem voltar há 30+ dias' }))
    await waitFor(() => expect(fetch.mock.calls.some(([url]) => {
      const parsed = new URL(String(url))
      return parsed.pathname.endsWith('/client-segments') && parsed.searchParams.get('inactive_days') === '30' && parsed.searchParams.get('history') === 'completed'
    })).toBe(true))
  })
  it('summarizes the relationship with visit count, first visit and most frequent service', async () => {
    mount(url => url.pathname.endsWith('/relationship') ? json({ client_id: id, timezone: 'America/Sao_Paulo',
      has_completed_attendance: true, last_visit: '2025-01-15T13:00:00Z', last_appointment_id: '00000000-0000-4000-8000-0000000000e1',
      completed_count: 7, first_visit: '2024-03-02T13:00:00Z', top_service_name: 'Manicure' }) : undefined)
    fireEvent.click(await screen.findByRole('button', { name: 'Abrir Lia' }))
    const profile = await screen.findByRole('region', { name: 'Perfil da cliente' })
    const stats = await within(profile).findByText('Atendimentos')
    expect(stats.nextElementSibling).toHaveTextContent('7')
    expect(within(profile).getByTitle('15/01/2025, 10:00')).toHaveTextContent(/^15\/01\/2025/)
    expect(within(profile).getByText('Cliente desde').nextElementSibling).toHaveTextContent('02/03/2024')
    expect(within(profile).getByText('Serviço mais feito').nextElementSibling).toHaveTextContent('Manicure')
    expect(within(profile).getByRole('navigation', { name: 'Seções do perfil' })).toBeVisible()
  })
  it('creates without a phone and does not create access or infer consent', async () => {
    const bodies: Record<string, unknown>[] = []
    mount((url, init) => {
      if (url.pathname.endsWith('/clients') && init.method === 'POST') {
        bodies.push(JSON.parse(String(init.body))); return json({ ...client, name: 'Nova', phone: undefined }, 201)
      }
      if (url.pathname.endsWith('/consents')) return json({ ...permissions, destination: '' })
      return undefined
    })
    fireEvent.click(await screen.findByRole('button', { name: 'Nova cliente' }))
    fireEvent.change(await screen.findByLabelText('Nome da cliente'), { target: { value: 'Nova' } })
    fireEvent.click(screen.getByRole('button', { name: /^Salvar$/ }))
    await screen.findByText(/Sem destino válido/)
    expect(bodies).toEqual([{ name: 'Nova', phone: '' }])
    expect(screen.getByRole('button', { name: 'Salvar Campanhas' })).toBeDisabled()
  })
  it('accepts a Brazilian phone typed with DDD and sends it with +55', async () => {
    const bodies: Record<string, unknown>[] = []
    mount((url, init) => {
      if (url.pathname.endsWith('/clients') && init.method === 'POST') {
        bodies.push(JSON.parse(String(init.body))); return json({ ...client, name: 'Nova', phone: '+5527999990000' }, 201)
      }
      return undefined
    })
    fireEvent.click(await screen.findByRole('button', { name: 'Nova cliente' }))
    fireEvent.change(await screen.findByLabelText('Nome da cliente'), { target: { value: 'Nova' } })
    fireEvent.change(screen.getByLabelText('Telefone WhatsApp'), { target: { value: '(27) 99999-0000' } })
    fireEvent.click(screen.getByRole('button', { name: /^Salvar$/ }))
    await waitFor(() => expect(bodies).toEqual([{ name: 'Nova', phone: '+5527999990000' }]))
  })
  it('renders immutable completed snapshots and the business timezone', async () => {
    mount(url => url.pathname.endsWith('/history') ? json({ items: [consumption] }) : undefined)
    const profile = await open()
    expect(await within(profile).findByText('Corte antigo')).toBeVisible()
    expect(within(profile).getByText('Bia antiga · Lia antiga')).toBeVisible()
    expect(within(profile).getByText('15/01/2025, 10:00 · 30 min')).toBeVisible()
  })
  it('requires source and absolute nonfuture evidence, posting explicit zero permission versions', async () => {
    const bodies: Record<string, unknown>[] = []
    mount((url, init) => {
      if (url.pathname.endsWith('/consents') && init.method === 'POST') { bodies.push(JSON.parse(String(init.body))); return json(event, 201) }
      return undefined
    })
    await open()
    fireEvent.click(await screen.findByRole('button', { name: 'Salvar Campanhas' }))
    expect(screen.getByText('Informe como a autorização foi obtida.')).toBeVisible()
    fireEvent.change(screen.getByLabelText('Origem de Campanhas'), { target: { value: 'Formulário assinado' } })
    fireEvent.change(screen.getByLabelText('Data de Campanhas'), { target: { value: '2099-01-01T10:00' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar Campanhas' })); expect(bodies).toHaveLength(0)
    fireEvent.change(screen.getByLabelText('Data de Campanhas'), { target: { value: '2025-01-15T10:00' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar Campanhas' }))
    await waitFor(() => expect(bodies).toHaveLength(1))
    expect(bodies[0]).toEqual({ purpose: 'campaign', state: 'granted', source: event.source, occurred_at: event.occurred_at,
      destination: client.phone, expected_destination_version: 1, expected_version: 0 })
  })
  it('blocks stale destination submissions until explicit review without automatic retry', async () => {
    let posts = 0
    mount((url, init) => {
      if (url.pathname.endsWith('/consents') && init.method === 'POST') { posts++; return conflict() }
      return undefined
    })
    await open()
    fireEvent.change(await screen.findByLabelText('Origem de Campanhas'), { target: { value: 'Assinatura' } })
    fireEvent.change(screen.getByLabelText('Data de Campanhas'), { target: { value: '2025-01-15T10:00' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar Campanhas' }))
    await screen.findByRole('button', { name: 'Revisar dados atuais' })
    expect(screen.getByRole('button', { name: 'Salvar Campanhas' })).toBeDisabled()
    fireEvent.click(screen.getByRole('button', { name: 'Revisar dados atuais' }))
    await screen.findByText('Cadastro e permissões atualizados. Revise os dados antes de enviar novamente.')
    expect(posts).toBe(1)
  })
  it('does not send invalid client fields and preserves edits after a rejected save', async () => {
    let posts = 0
    mount((url, init) => {
      if (url.pathname.endsWith(`/clients/${id}`) && init.method === 'PATCH') { posts++; return conflict() }
      return undefined
    })
    await open()
    fireEvent.change(screen.getByLabelText('Telefone WhatsApp'), { target: { value: '1199999' } })
    fireEvent.click(screen.getByRole('button', { name: /^Salvar$/ }))
    expect(posts).toBe(0)
    expect(screen.getByLabelText('Telefone WhatsApp')).toHaveAttribute('aria-invalid', 'true')
    expect(screen.getByLabelText('Telefone WhatsApp')).toHaveAccessibleDescription(/Confira o telefone com DDD/)
    fireEvent.change(screen.getByLabelText('Telefone WhatsApp'), { target: { value: '+5511888888888' } })
    fireEvent.click(screen.getByRole('button', { name: /^Salvar$/ }))
    await screen.findByRole('button', { name: 'Revisar dados atuais' })
    expect(screen.getByLabelText('Telefone WhatsApp')).toHaveValue('+5511888888888')
    expect(posts).toBe(1)
  })
})
