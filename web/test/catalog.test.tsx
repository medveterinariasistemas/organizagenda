import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { beforeAll, describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { createQueryClient } from '../src/query'
import { isDuration, isProfessional, isService, type CatalogItem } from '../src/api/catalog'
import type { Business, Session } from '../src/api/identity'

const business: Business = {
  id: '00000000-0000-4000-8000-000000000001', name: 'Salão Aurora', timezone: 'America/Sao_Paulo', active: true, version: 1,
}
const other: Business = { ...business, id: '00000000-0000-4000-8000-000000000002', name: 'Outro salão' }
const session: Session = {
  id: '00000000-0000-4000-8000-000000000003', csrf_token: 'unit-csrf', expires_at: '2099-01-01T12:00:00Z',
  account: { id: '00000000-0000-4000-8000-000000000004', name: 'Ana', login: 'ana', active: true, administrator: false, password_change_required: false, version: 1 },
}
const professional: CatalogItem = {
  id: '00000000-0000-4000-8000-000000000005', business_id: business.id, name: 'Bia', active: true, version: 2,
}
const service: CatalogItem = { ...professional, name: 'Corte', duration_minutes: 30 }
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), {
  status, headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'catalog-unit' },
})
const problem = (status: number) => new Response(JSON.stringify({
  type: 'about:blank', title: 'Erro', status, code: 'failure', request_id: 'catalog-unit',
}), { status, headers: { 'Content-Type': 'application/problem+json', 'X-Request-ID': 'catalog-unit' } })
type Handler = (url: URL, init: RequestInit) => Response | Promise<Response> | undefined
function mount(kind = 'team', handler: Handler = () => undefined, businessId = business.id, role: 'owner' | 'organizer' = 'owner') {
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init = {}) => {
    const url = new URL(String(input))
    const result = handler(url, init)
    if (result) return result
    if (url.pathname.endsWith('/me')) return json(session)
    if (url.pathname === '/api/v1/businesses') return json({ items: [business, other].map(item => ({ ...item, roles: [role] })) })
    return json({ items: [] })
  })
  const client = createQueryClient()
  const view = render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[`/businesses/${businessId}/${kind}`]}><App /></MemoryRouter></QueryClientProvider>)
  return { fetch, client, ...view }
}
beforeAll(() => {
  HTMLDialogElement.prototype.showModal = function () { this.setAttribute('open', '') }
})
async function submitService(duration = '30') {
  await screen.findByLabelText('Nome do serviço')
  fireEvent.change(screen.getByLabelText('Nome do serviço'), { target: { value: 'Corte' } })
  fireEvent.change(screen.getByLabelText('Duração em minutos'), { target: { value: duration } })
  fireEvent.click(screen.getByRole('button', { name: 'Cadastrar serviço' }))
}

describe('business catalog', () => {
  it('sends optional price and deposit, lists them and only patches what changed', async () => {
    const writes: Array<{ method: string; body: unknown }> = []
    const priced = { ...service, name: 'Corte', price_cents: 8050, deposit_percent: 30, version: 1 }
    mount('services', (url, init) => {
      if (init.method === 'POST' || init.method === 'PATCH') {
        writes.push({ method: init.method, body: JSON.parse(String(init.body)) })
        return json(init.method === 'POST' ? priced : { ...priced, price_cents: 9000, version: 2 }, init.method === 'POST' ? 201 : 200)
      }
      if (url.pathname.endsWith('/services')) return json({ items: writes.length ? [priced] : [] })
      return undefined
    })
    await screen.findByLabelText('Nome do serviço')
    fireEvent.change(screen.getByLabelText('Nome do serviço'), { target: { value: 'Corte' } })
    fireEvent.change(screen.getByLabelText('Duração em minutos'), { target: { value: '30' } })
    fireEvent.change(screen.getByLabelText('Sinal (%)'), { target: { value: '30' } })
    fireEvent.click(screen.getByRole('button', { name: 'Cadastrar serviço' }))
    expect(screen.getByText('Informe o preço para cobrar sinal.')).toBeVisible()
    expect(writes).toHaveLength(0)
    fireEvent.change(screen.getByLabelText('Preço (R$)'), { target: { value: '80,50' } })
    fireEvent.click(screen.getByRole('button', { name: 'Cadastrar serviço' }))
    await waitFor(() => expect(writes).toHaveLength(1))
    expect(writes[0]?.body).toEqual({ name: 'Corte', duration_minutes: 30, price_cents: 8050, deposit_percent: 30 })
    const row = await screen.findByRole('listitem', { name: 'Corte' })
    expect(row).toHaveTextContent(/R\$\s80,50 · sinal 30%/)
    fireEvent.click(within(row).getByRole('button', { name: 'Editar Corte' }))
    expect(screen.getByLabelText('Preço (R$)')).toHaveValue('80,50')
    fireEvent.change(screen.getByLabelText('Preço (R$)'), { target: { value: '90' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar alterações' }))
    await waitFor(() => expect(writes).toHaveLength(2))
    expect(writes[1]).toEqual({ method: 'PATCH', body: { name: 'Corte', duration_minutes: 30, price_cents: 9000, expected_version: 1 } })
  })
  it.each([
    ['owner', 'team'], ['organizer', 'team'], ['owner', 'services'], ['organizer', 'services'],
  ] as const)('waits for acknowledgment before updating the %s %s catalog and suppresses duplicate submissions', async (role, kind) => {
    const resource = kind === 'team' ? 'professionals' : 'services'
    const label = kind === 'team' ? 'Nome do profissional' : 'Nome do serviço'
    const item = { ...(kind === 'team' ? professional : service), name: 'Novo cadastro', version: 1 }
    const message = kind === 'team' ? 'Profissional cadastrado com sucesso.' : 'Serviço cadastrado com sucesso.'
    const writes: RequestInit[] = []
    let committed = false
    let finish!: (response: Response) => void
    const { client } = mount(kind, (url, init) => {
      if (!url.pathname.endsWith(`/${resource}`)) return
      if (init.method === 'POST') {
        writes.push(init)
        return new Promise<Response>(resolve => { finish = resolve })
      }
      return json({ items: committed ? [item] : [] })
    }, business.id, role)
    await screen.findByLabelText(label)
    const key = ['session', session.id, 'business', business.id, 'catalog', resource]
    await waitFor(() => expect(client.getQueryState(key)?.status).toBe('success'))
    const before = structuredClone(client.getQueryData(key))
    fireEvent.change(screen.getByLabelText(label), { target: { value: item.name } })
    if (kind === 'services') fireEvent.change(screen.getByLabelText('Duração em minutos'), { target: { value: '30' } })
    const form = screen.getByRole('form')
    fireEvent.submit(form)
    fireEvent.submit(form)
    await waitFor(() => expect(writes).toHaveLength(1))
    expect(form).toHaveAttribute('aria-busy', 'true')
    expect(screen.getByLabelText(label)).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Salvando…' })).toBeDisabled()
    expect(screen.queryByText(message)).not.toBeInTheDocument()
    expect(screen.queryByText(item.name)).not.toBeInTheDocument()
    expect(client.getQueryData(key)).toEqual(before)
    expect(JSON.parse(String(writes[0]?.body))).toEqual({
      name: item.name, ...(kind === 'services' ? { duration_minutes: 30 } : {}),
    })
    expect(new Headers(writes[0]?.headers).get('X-CSRF-Token')).toBe(session.csrf_token)
    await act(async () => { committed = true; finish(json(item, 201)) })
    expect(await screen.findByText(message)).toBeVisible()
    expect(await screen.findByText(item.name)).toBeVisible()
    expect(screen.getByLabelText(label)).toHaveValue('')
    expect(client.getQueryData(key)).toMatchObject({ pages: [{ items: [item] }] })
    expect(client.getMutationCache().getAll()).toHaveLength(0)
    expect(writes).toHaveLength(1)
  })

  it('creates a professional using my name without a login or inferred owner link', async () => {
    let input: RequestInit | undefined
    let created = false
    const { client } = mount('team', (url, init) => {
      if (!url.pathname.endsWith('/professionals')) return
      if (init.method === 'POST') { input = init; created = true; return json({ ...professional, name: 'Ana' }, 201) }
      return json({ items: created ? [{ ...professional, name: 'Ana' }] : [] })
    })
    await screen.findByRole('button', { name: 'Usar meu nome' })
    fireEvent.click(screen.getByRole('button', { name: 'Usar meu nome' }))
    expect(screen.getByLabelText('Nome do profissional')).toHaveValue('Ana')
    fireEvent.click(screen.getByRole('button', { name: 'Cadastrar profissional' }))
    await screen.findByText('Profissional cadastrado com sucesso.')
    expect(JSON.parse(String(input?.body))).toEqual({ name: 'Ana' })
    expect(new Headers(input?.headers).get('X-CSRF-Token')).toBe('unit-csrf')
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(business.name)
    expect(client.getQueryCache().getAll().some(query =>
      JSON.stringify(query.queryKey) === JSON.stringify(['session', session.id, 'business', business.id, 'catalog', 'professionals']))).toBe(true)
    expect(client.getMutationCache().getAll()).toHaveLength(0)
  })

  it.each(['', '0', '-1', '1.5', '2147483648'])('rejects invalid duration %s visibly without sending a mutation', async duration => {
    const { fetch } = mount('services')
    await submitService(duration)
    expect(screen.getByText(/Informe a duração em minutos/)).toBeVisible()
    expect(screen.getByLabelText('Duração em minutos')).toHaveFocus()
    expect(screen.getByLabelText('Duração em minutos')).toHaveAttribute('aria-invalid', 'true')
    expect(screen.getByLabelText('Duração em minutos')).toHaveAccessibleDescription(/Informe a duração em minutos/)
    expect(fetch.mock.calls.some(([, init]) => init?.method === 'POST')).toBe(false)
  })

  it('requires a nonblank professional name and focuses the invalid field', async () => {
    const { fetch } = mount()
    await screen.findByLabelText('Nome do profissional')
    fireEvent.change(screen.getByLabelText('Nome do profissional'), { target: { value: '   ' } })
    fireEvent.click(screen.getByRole('button', { name: 'Cadastrar profissional' }))
    expect(screen.getByText('Informe um nome.')).toBeVisible()
    expect(screen.getByLabelText('Nome do profissional')).toHaveFocus()
    expect(fetch.mock.calls.some(([, init]) => init?.method === 'POST')).toBe(false)
  })

  it('edits with expected_version, confirms deactivation and reactivates without DELETE', async () => {
    let current = service
    const writes: RequestInit[] = []
    mount('services', (url, init) => {
      if (!url.pathname.includes('/services')) return
      if (init.method === 'PATCH') {
        writes.push(init)
        const body = JSON.parse(String(init.body)) as Record<string, unknown>
        current = { ...current, ...body, version: current.version + 1 }
        return json(current)
      }
      return json({ items: [current] })
    })
    fireEvent.click(await screen.findByRole('button', { name: 'Editar Corte' }))
    expect(screen.getByLabelText('Nome do serviço')).toHaveFocus()
    fireEvent.change(screen.getByLabelText('Nome do serviço'), { target: { value: 'Corte novo' } })
    fireEvent.change(screen.getByLabelText('Duração em minutos'), { target: { value: '45' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar alterações' }))
    await screen.findByText('Cadastro atualizado com sucesso.')
    expect(JSON.parse(String(writes[0]?.body))).toEqual({ name: 'Corte novo', duration_minutes: 45, expected_version: 2 })
    fireEvent.click(await screen.findByRole('button', { name: 'Desativar Corte novo' }))
    expect(screen.getByRole('dialog')).toHaveTextContent('Agendamentos existentes e histórico serão preservados')
    expect(writes).toHaveLength(1)
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Confirmar' }))
    await screen.findByText('Cadastro desativado. Histórico preservado.')
    fireEvent.change(screen.getByLabelText('Exibir cadastros'), { target: { value: 'inactive' } })
    fireEvent.click(await screen.findByRole('button', { name: 'Reativar Corte novo' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Confirmar' }))
    await screen.findByText('Cadastro reativado com sucesso.')
    expect(writes.map(write => write.method)).toEqual(['PATCH', 'PATCH', 'PATCH'])
    expect(JSON.parse(String(writes[2]?.body))).toEqual({ active: true, expected_version: 4 })
  })

  it('holds inputs and blocks stale resubmission until explicit version review', async () => {
    let version = 2
    let writes = 0
    let body: unknown
    mount('services', (url, init) => {
      if (!url.pathname.includes('/services')) return
      if (init.method === 'PATCH') {
        writes++; body = JSON.parse(String(init.body))
        if (writes === 1) { version = 3; return problem(409) }
        return json({ ...service, version: 4 })
      }
      return json({ items: [{ ...service, version }] })
    })
    fireEvent.click(await screen.findByRole('button', { name: 'Editar Corte' }))
    fireEvent.change(screen.getByLabelText('Duração em minutos'), { target: { value: '60' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar alterações' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('não será repetida automaticamente')
    expect(screen.getByLabelText('Duração em minutos')).toHaveValue(60)
    expect(screen.getByRole('button', { name: 'Salvar alterações' })).toBeDisabled()
    expect(writes).toBe(1)
    fireEvent.click(screen.getByRole('button', { name: 'Atualizar para revisão' }))
    await screen.findByText(/Cadastro atualizado para revisão/)
    expect(screen.getByLabelText('Duração em minutos')).toHaveValue(60)
    fireEvent.click(screen.getByRole('button', { name: 'Salvar alterações' }))
    await screen.findByText('Cadastro atualizado com sucesso.')
    expect(body).toEqual({ name: 'Corte', duration_minutes: 60, expected_version: 3 })
  })

  it.each([400, 403, 422, 500])('keeps unsaved input after HTTP %s and never claims success', async status => {
    mount('services', (_url, init) => init.method === 'POST' ? problem(status) : undefined)
    await submitService()
    // O aviso de erro recebe o foco ao aparecer; só depois a pessoa volta ao campo.
    const alert = await screen.findByRole('alert')
    await waitFor(() => expect(alert).toHaveFocus())
    screen.getByLabelText('Nome do serviço').focus()
    fireEvent.change(screen.getByLabelText('Nome do serviço'), { target: { value: 'Rascunho corrigido' } })
    expect(screen.getByLabelText('Nome do serviço')).toHaveFocus()
    expect(screen.getByLabelText('Nome do serviço')).toHaveValue('Rascunho corrigido')
    expect(screen.queryByText('Serviço cadastrado com sucesso.')).not.toBeInTheDocument()
  })

  it('logs out after a revoked session response and clears catalog caches', async () => {
    const { client } = mount('services', (_url, init) => init.method === 'POST' ? problem(401) : undefined)
    await submitService()
    await screen.findByRole('heading', { name: 'Entre na sua conta' })
    expect(client.getQueryCache().getAll()).toHaveLength(0)
    expect(screen.queryByLabelText('Nome do serviço')).not.toBeInTheDocument()
  })

  it('loads all cursor pages on demand and shows inactive records only when selected', async () => {
    const { fetch } = mount('team', url => {
      if (!url.pathname.endsWith('/professionals')) return
      return url.searchParams.has('cursor')
        ? json({ items: [{ ...professional, name: 'Última', active: false }] })
        : json({ items: [professional], next_cursor: 'cursor-page-two' })
    })
    await screen.findByText('Bia')
    fireEvent.click(screen.getByRole('button', { name: 'Carregar mais cadastros' }))
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Carregar mais cadastros' })).not.toBeInTheDocument())
    expect(screen.queryByText('Última')).not.toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Exibir cadastros'), { target: { value: 'inactive' } })
    expect(await screen.findByText('Última')).toBeVisible()
    const urls = fetch.mock.calls.map(([url]) => new URL(String(url))).filter(url => url.pathname.endsWith('/professionals'))
    expect(urls.every(url => url.searchParams.get('include_inactive') === 'true' && url.searchParams.get('limit') === '25')).toBe(true)
    expect(urls.some(url => url.searchParams.get('cursor') === 'cursor-page-two')).toBe(true)
  })

  it('denies unauthorized business routes before making catalog requests', async () => {
    const { fetch } = mount('team', undefined, '00000000-0000-4000-8000-000000000099')
    await screen.findByRole('heading', { name: 'Negócio não disponível' })
    expect(fetch.mock.calls.some(([url]) => String(url).includes('/professionals'))).toBe(false)
  })

  it('rejects cross-business data and malformed successful mutations', async () => {
    mount('services', (url, init) => {
      if (!url.pathname.includes('/services')) return
      return init.method === 'POST' ? json({ ...service, duration_minutes: 0 }, 201)
        : json({ items: [{ ...service, business_id: other.id }] })
    })
    expect(await screen.findByRole('alert')).toHaveTextContent('resposta do servidor é inválida')
    expect(screen.queryByText('Corte')).not.toBeInTheDocument()
    await submitService()
    await waitFor(() => expect(screen.getAllByRole('alert')).toHaveLength(2))
    expect(screen.getByLabelText('Nome do serviço')).toHaveValue('Corte')
    expect(screen.queryByText('Serviço cadastrado com sucesso.')).not.toBeInTheDocument()
  })

  it('cancels a pending mutation and discards draft/status on business context change', async () => {
    let signal: AbortSignal | undefined
    let finish!: (response: Response) => void
    mount('services', (_url, init) => {
      if (init.method !== 'POST') return
      signal = init.signal ?? undefined
      return new Promise<Response>(resolve => { finish = resolve })
    })
    await submitService()
    expect(screen.getByRole('form')).toHaveAttribute('aria-busy', 'true')
    expect(screen.getByRole('button', { name: 'Salvando…' })).toBeDisabled()
    expect(screen.queryByText('Serviço cadastrado com sucesso.')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('link', { name: 'Trocar negócio' }))
    await screen.findByRole('heading', { name: 'Escolha um negócio' })
    expect(signal?.aborted).toBe(true)
    await act(async () => { finish(json(service, 201)) })
    expect(screen.queryByText('Serviço cadastrado com sucesso.')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('link', { name: /Outro salão/ }))
    await screen.findByRole('heading', { level: 1, name: other.name })
    fireEvent.click(screen.getByRole('link', { name: 'Serviços' }))
    expect(await screen.findByLabelText('Nome do serviço')).toHaveValue('')
  })

  it('validates complete JSON contracts and int32 whole-minute bounds', () => {
    expect(isProfessional(professional)).toBe(true)
    expect(isService(service)).toBe(true)
    for (const invalid of [{ active: 'true' }, { version: 1.5 }, { business_id: 'wrong' }, { account_id: null }, { name: ' ' }]) {
      expect(isProfessional({ ...professional, ...invalid })).toBe(false)
    }
    for (const invalid of [0, -1, 0.5, 2_147_483_648, '30', null, Infinity]) expect(isDuration(invalid)).toBe(false)
    expect(isDuration(2_147_483_647)).toBe(true)
  })

  it('lets the owner pick the services a professional does and set her commission; organizers see no commission', async () => {
    const writes: Array<{ method: string; path: string; body: unknown }> = []
    const shampoo = { ...service, id: '00000000-0000-4000-8000-000000000009', name: 'Escova', buffer_minutes: 10 }
    let current = { ...professional, service_ids: [] as string[], commission_bps: 0 }
    mount('team', (url, init) => {
      if (url.pathname.endsWith('/services')) return json({ items: [service, shampoo] })
      if (url.pathname.endsWith('/professionals') && init.method === 'GET') return json({ items: [current] })
      if (init.method === 'PATCH') {
        const body = JSON.parse(String(init.body)) as { service_ids?: string[] }
        writes.push({ method: 'PATCH', path: url.pathname, body })
        current = { ...current, service_ids: body.service_ids ?? current.service_ids, version: current.version + 1 }
        return json(current)
      }
      if (init.method === 'PUT') {
        const body = JSON.parse(String(init.body)) as { commission_bps: number }
        writes.push({ method: 'PUT', path: url.pathname, body })
        current = { ...current, commission_bps: body.commission_bps, version: current.version + 1 }
        return json(current)
      }
      return undefined
    })
    expect(await screen.findByText(/Todos os serviços/)).toBeVisible()
    fireEvent.click(await screen.findByRole('button', { name: 'Editar Bia' }))
    const group = await screen.findByRole('group', { name: 'Serviços que faz' })
    fireEvent.click(within(group).getByRole('checkbox', { name: 'Escova' }))
    fireEvent.change(screen.getByLabelText('Comissão (%)'), { target: { value: '40' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar alterações' }))
    await waitFor(() => expect(writes).toHaveLength(2))
    expect(writes[0]).toEqual({ method: 'PATCH', path: `/api/v1/businesses/${business.id}/professionals/${professional.id}`,
      body: { name: 'Bia', service_ids: [shampoo.id], expected_version: 2 } })
    expect(writes[1]).toEqual({ method: 'PUT', path: `/api/v1/businesses/${business.id}/professionals/${professional.id}/commission`,
      body: { commission_bps: 4000, expected_version: 3 } })
  })

  it('hides the commission from organizers and sends the service buffer', async () => {
    const writes: unknown[] = []
    mount('services', (_url, init) => {
      if (init.method === 'POST') { writes.push(JSON.parse(String(init.body))); return json({ ...service, buffer_minutes: 15 }, 201) }
      return undefined
    }, business.id, 'organizer')
    await screen.findByLabelText('Nome do serviço')
    fireEvent.change(screen.getByLabelText('Nome do serviço'), { target: { value: 'Corte' } })
    fireEvent.change(screen.getByLabelText('Duração em minutos'), { target: { value: '30' } })
    fireEvent.change(screen.getByLabelText('Intervalo depois (min)'), { target: { value: '15' } })
    fireEvent.click(screen.getByRole('button', { name: 'Cadastrar serviço' }))
    await waitFor(() => expect(writes).toEqual([{ name: 'Corte', duration_minutes: 30, buffer_minutes: 15 }]))
    expect(screen.queryByLabelText('Comissão (%)')).toBeNull()
  })
})
