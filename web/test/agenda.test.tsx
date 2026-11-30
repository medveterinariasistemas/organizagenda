import { act, createEvent, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { createQueryClient } from '../src/query'
import { agendaGuard, availableStarts, businessDate, businessInstant, commandKey, isAppointment, isAppointmentEvent, type Appointment } from '../src/api/agenda'
import type { Business, Session } from '../src/api/identity'

const id = (n: number) => `00000000-0000-4000-8000-${String(n).padStart(12, '0')}`
const business: Business = { id: id(1), name: 'Salão Aurora', timezone: 'America/Sao_Paulo', active: true, version: 1 }
const professional = { id: id(2), business_id: business.id, name: 'Bia', active: false, version: 2 }
const session: Session = {
  id: id(5), csrf_token: 'unit-csrf', expires_at: '2099-01-01T12:00:00Z',
  account: { id: id(6), name: 'Ana', login: 'ana', active: true, administrator: false, password_change_required: false, version: 1 },
}
const appointment: Appointment = {
  id: id(7), business_id: business.id, client_id: id(8), professional_id: professional.id, service_id: id(9),
  client_name: 'Cliente histórica', professional_name: 'Bia histórica', service_name: 'Corte histórico',
  duration_minutes: 120, start: '2030-01-06T23:30:00-03:00', end: '2030-01-07T01:30:00-03:00',
  status: 'completed', version: 2, schedule_revision: 1,
}
const json = (value: unknown) => new Response(JSON.stringify(value), {
  headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'agenda-unit' },
})
type Handler = (url: URL, init: RequestInit) => Response | Promise<Response> | undefined
function mount(handler: Handler = () => undefined, role: 'owner' | 'organizer' = 'owner') {
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init = {}) => {
    const url = new URL(String(input))
    const result = handler(url, init)
    if (result) return result
    if (url.pathname.endsWith('/me')) return json(session)
    if (url.pathname === '/api/v1/businesses') return json({ items: [{ ...business, roles: [role] }] })
    if (url.pathname.endsWith('/professionals')) return json({ items: [professional] })
    if (url.pathname.endsWith('/services')) return json({ items: [{ ...professional, id: appointment.service_id, name: 'Corte', active: true, duration_minutes: 60 }] })
    if (url.pathname.endsWith('/clients')) return json({ items: [{ id: appointment.client_id, business_id: business.id, name: 'Cliente histórica', version: 1, destination_version: 1 }] })
    if (url.pathname.endsWith('/history')) return json({ items: [] })
    if (url.pathname.endsWith('/booking-link')) return json({ enabled: false })
    if (url.pathname.endsWith('/invitations')) return json({ items: [] })
    if (url.pathname.endsWith('/availability')) return json({
      date: url.searchParams.get('date'), timezone: business.timezone, professional_id: professional.id, service_id: appointment.service_id,
      duration_minutes: 120, intervals: [{ start: '2030-01-07T12:00:00Z', latest_start: '2030-01-07T12:10:00Z', end: '2030-01-07T14:10:00Z' }],
    })
    if (url.pathname.endsWith('/appointments')) return json({ date: url.searchParams.get('date'), timezone: business.timezone, items: [] })
    throw new Error('Unexpected API path')
  })
  const client = createQueryClient()
  return { fetch, client, ...render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[`/businesses/${business.id}/agenda`]}><App /></MemoryRouter></QueryClientProvider>) }
}
  const problem = (code: string, extra: object = {}) => new Response(JSON.stringify({
    type: 'about:blank', title: 'Erro', status: 409, code, request_id: 'agenda-unit', ...extra,
  }), { status: 409, headers: { 'Content-Type': 'application/problem+json', 'X-Request-ID': 'agenda-unit' } })
  const scheduled: Appointment = { ...appointment, status: 'scheduled', start: '2030-01-07T09:00:00-03:00', end: '2030-01-07T11:00:00-03:00' }
  async function openEditing() {
    await screen.findByText(/Nenhuma profissional cadastrada|Equipe de hoje/)
    fireEvent.change(screen.getByLabelText('Data da agenda'), { target: { value: '2030-01-07' } })
    fireEvent.click(await screen.findByRole('button', { name: 'Consultar agendamento de Cliente histórica' }))
    await screen.findByRole('form', { name: 'Editar reserva' })
  }
  describe('appointment operations', () => {
    it('formats the selected calendar date independently of timezone and reports unsupported years without crashing', async () => {
      const { fetch } = mount()
      await screen.findByText(/Nenhuma profissional cadastrada|Equipe de hoje/)
      fireEvent.change(screen.getByLabelText('Data da agenda'), { target: { value: '2030-01-07' } })
      expect(await screen.findByText('segunda-feira, 7 de janeiro de 2030')).toBeVisible()
      fireEvent.change(screen.getByLabelText('Data da agenda'), { target: { value: '10000-01-07' } })
      expect(await screen.findByRole('alert')).toBeVisible()
      expect(screen.getByRole('button', { name: 'Novo agendamento' })).toBeVisible()
      expect(fetch.mock.calls.some(([input]) => new URL(String(input)).searchParams.get('date') === '10000-01-07')).toBe(false)
    })

    it.each(['owner', 'organizer'] as const)('waits for a single acknowledged %s appointment edit before replacing the saved agenda', async role => {
      let stored = scheduled
      let finish!: (response: Response) => void
      const writes: RequestInit[] = []
      const { client } = mount((url, init) => {
        if (init.method === 'PUT') {
          writes.push(init)
          return new Promise<Response>(resolve => { finish = resolve })
        }
        if (url.pathname.endsWith('/appointments') && url.searchParams.get('date') === '2030-01-07') {
          return json({ date: '2030-01-07', timezone: business.timezone, items: [stored] })
        }
        return undefined
      }, role)
      await openEditing()
      await within(screen.getByLabelText('Horário disponível')).findByRole('option', { name: '09:05' })
      fireEvent.change(screen.getByLabelText('Horário disponível'), { target: { value: '2030-01-07T09:05:00-03:00' } })
      await waitFor(() => expect(screen.getByRole('button', { name: 'Salvar agendamento' })).toBeEnabled())
      const key = ['session', session.id, 'business', business.id, 'agenda', 'day', '2030-01-07', '']
      const before = structuredClone(client.getQueryData(key))
      const form = screen.getByRole('form', { name: 'Editar reserva' })
      fireEvent.submit(form)
      fireEvent.submit(form)
      await waitFor(() => expect(writes).toHaveLength(1))
      expect(form).toHaveAttribute('aria-busy', 'true')
      expect(screen.getByLabelText('Horário disponível')).toBeDisabled()
      expect(screen.getByLabelText('Cliente do agendamento')).toBeDisabled()
      expect(screen.queryByText('Agendamento atualizado.')).not.toBeInTheDocument()
      expect(client.getQueryData(key)).toEqual(before)
      expect(JSON.parse(String(writes[0]?.body))).toEqual({
        client_id: scheduled.client_id, professional_id: scheduled.professional_id, service_id: scheduled.service_id,
        start: '2030-01-07T09:05:00-03:00', expected_version: 2,
      })
      expect(new Headers(writes[0]?.headers).get('X-CSRF-Token')).toBe(session.csrf_token)
      expect(new Headers(writes[0]?.headers).get('Idempotency-Key')).toHaveLength(36)
      await act(async () => {
        stored = { ...scheduled, start: '2030-01-07T09:05:00-03:00', end: '2030-01-07T11:05:00-03:00', version: 3, schedule_revision: 2 }
        finish(json(stored))
      })
      expect(await screen.findByText('Agendamento atualizado.')).toBeVisible()
      await waitFor(() => expect(client.getQueryData(key)).toMatchObject({ pages: [{ items: [stored] }] }))
      expect(screen.getByLabelText('Horário disponível')).toHaveValue(stored.start)
      expect(screen.getByLabelText('Horário disponível')).toBeEnabled()
      expect(client.getMutationCache().getAll()).toHaveLength(0)
      expect(writes).toHaveLength(1)
    })

    function sized(element: HTMLElement, height: number) {
      element.getBoundingClientRect = () => ({ top: 0, left: 0, right: 200, bottom: height, width: 200, height, x: 0, y: 0, toJSON: () => ({}) })
    }
    it('opens a prefilled new appointment when an empty time slot is clicked', async () => {
      mount((url) => url.pathname.endsWith('/appointments') && url.searchParams.get('date') === '2030-01-07'
        ? json({ date: '2030-01-07', timezone: business.timezone, items: [scheduled] }) : undefined)
      await screen.findByText(/Nenhuma profissional cadastrada|Equipe de hoje/)
      fireEvent.change(screen.getByLabelText('Data da agenda'), { target: { value: '2030-01-07' } })
      await screen.findByRole('button', { name: 'Consultar agendamento de Cliente histórica' })
      const column = screen.getByRole('group', { name: 'Bia (inativa)' })
      sized(column, 1200) // 08:00–20:00 → 100px por hora
      fireEvent.click(column, { clientY: 600 })
      await screen.findByRole('form', { name: 'Criar reserva' })
      expect(screen.getByLabelText('Data do agendamento')).toHaveValue('2030-01-07')
      expect(screen.getByLabelText('Horário disponível')).toHaveValue('2030-01-07T14:00:00-03:00')
    })
    it('turns a drag into a reviewed edit instead of saving immediately', async () => {
      const writes: RequestInit[] = []
      mount((url, init) => {
        if (init.method && init.method !== 'GET') { writes.push(init); return undefined }
        return url.pathname.endsWith('/appointments') && url.searchParams.get('date') === '2030-01-07'
          ? json({ date: '2030-01-07', timezone: business.timezone, items: [scheduled] }) : undefined
      })
      await screen.findByText(/Nenhuma profissional cadastrada|Equipe de hoje/)
      fireEvent.change(screen.getByLabelText('Data da agenda'), { target: { value: '2030-01-07' } })
      const block = await screen.findByRole('button', { name: 'Consultar agendamento de Cliente histórica' })
      expect(block).toHaveAttribute('draggable', 'true')
      sized(block, 1)
      const column = screen.getByRole('group', { name: 'Bia (inativa)' })
      sized(column, 1200)
      // jsdom não implementa DragEvent; as coordenadas são definidas explicitamente.
      const drag = (target: HTMLElement, type: 'dragStart' | 'dragOver' | 'drop', clientY: number) => {
        const event = createEvent[type](target, { dataTransfer: { setData: () => {}, getData: () => scheduled.id, effectAllowed: '', dropEffect: '' } })
        Object.defineProperty(event, 'clientY', { value: clientY })
        fireEvent(target, event)
      }
      drag(block, 'dragStart', 0)
      expect(column.className).toContain('is-dropping')
      drag(column, 'dragOver', 700)
      drag(column, 'drop', 700)
      await screen.findByRole('form', { name: 'Editar reserva' })
      expect(screen.getByText(/Novo horário escolhido ao arrastar/)).toBeVisible()
      expect(screen.getByLabelText('Horário disponível')).toHaveValue('2030-01-07T15:00:00-03:00')
      expect(writes).toHaveLength(0)
    })
    it('registers a new client from the appointment form and selects her', async () => {
      const posts: unknown[] = []
      const created = { id: id(77), business_id: business.id, name: 'Joana Nova', phone: '+5527999990000', version: 1, destination_version: 1 }
      mount((url, init) => {
        if (url.pathname.endsWith('/clients') && init.method === 'POST') { posts.push(JSON.parse(String(init.body))); return json(created) }
        if (url.pathname.endsWith('/clients') && url.searchParams.get('q')) return json({ items: [] })
        return undefined
      })
      await screen.findByText(/Nenhuma profissional cadastrada|Equipe de hoje/)
      fireEvent.click(screen.getByRole('button', { name: 'Novo agendamento' }))
      fireEvent.change(await screen.findByLabelText('Buscar cliente'), { target: { value: 'Joana Nova' } })
      expect(await screen.findByText('Nenhuma cliente encontrada com “Joana Nova”.')).toBeVisible()
      fireEvent.click(screen.getByRole('button', { name: 'Cadastrar nova cliente' }))
      expect(screen.getByLabelText('Nome da nova cliente')).toHaveValue('Joana Nova')
      fireEvent.change(screen.getByLabelText('WhatsApp da nova cliente'), { target: { value: '(27) 99999-0000' } })
      fireEvent.click(screen.getByRole('button', { name: 'Cadastrar e selecionar' }))
      await waitFor(() => expect(screen.getByLabelText('Cliente do agendamento')).toHaveValue(id(77)))
      expect(posts).toEqual([{ name: 'Joana Nova', phone: '+5527999990000' }])
    })
    it('retains the selected client while changing the search filter', async () => {
      mount(url => {
        if (url.pathname.endsWith('/appointments') && url.searchParams.get('date') === '2030-01-07') return json({ date: '2030-01-07', timezone: business.timezone, items: [scheduled] })
        if (url.pathname.endsWith('/clients') && url.searchParams.get('q')) return json({ items: [] })
        return undefined
      })
      await openEditing()
      fireEvent.change(screen.getByLabelText('Buscar cliente'), { target: { value: 'ninguém' } })
      await screen.findByRole('option', { name: 'Cliente histórica (selecionada)' })
      expect(screen.getByLabelText('Cliente do agendamento')).toHaveValue(scheduled.client_id)
    })
    it('aborts pending appointment commands on context exit and ignores their late response', async () => {
      let finish!: (value: Response) => void
      const deferred = new Promise<Response>(resolve => { finish = resolve })
      let signal: AbortSignal | undefined
      mount((url, init) => {
        if (init.method === 'PUT') { signal = init.signal ?? undefined; return deferred }
        if (url.pathname.endsWith('/appointments') && url.searchParams.get('date') === '2030-01-07') return json({ date: '2030-01-07', timezone: business.timezone, items: [scheduled] })
        return undefined
      })
      await openEditing()
      fireEvent.click(screen.getByRole('button', { name: 'Salvar agendamento' }))
      await waitFor(() => expect(signal).toBeDefined())
      fireEvent.click(screen.getByRole('link', { name: 'Trocar negócio' }))
      await screen.findByRole('heading', { name: 'Escolha um negócio' })
      expect(signal?.aborted).toBe(true)
      finish(json({ ...scheduled, version: 3 }))
      await waitFor(() => expect(screen.queryByRole('region', { name: 'Operação de agendamento' })).not.toBeInTheDocument())
      expect(screen.queryByText('Agendamento atualizado.')).not.toBeInTheDocument()
    })
    it('distinguishes repeated DST hours, skips nonexistent hours and sends numeric business offsets', () => {
      expect(businessInstant('2030-01-07T12:00:00Z', 'America/Sao_Paulo')).toBe('2030-01-07T09:00:00-03:00')
      expect(businessInstant('2030-01-07T12:00:00Z', 'UTC')).toBe('2030-01-07T12:00:00+00:00')
      const repeated = availableStarts([{ start: '2026-11-01T05:30:00Z', latest_start: '2026-11-01T06:30:00Z' }], '2026-11-01', 'America/New_York')
      expect(repeated).toContain('2026-11-01T01:30:00-04:00')
      expect(repeated).toContain('2026-11-01T01:30:00-05:00')
      const spring = availableStarts([{ start: '2026-03-08T06:59:00Z', latest_start: '2026-03-08T07:01:00Z' }], '2026-03-08', 'America/New_York')
      expect(spring).toEqual(['2026-03-08T01:59:00-05:00', '2026-03-08T03:00:00-04:00', '2026-03-08T03:01:00-04:00'])
      expect(availableStarts([{ start: '2030-01-07T02:59:00Z', latest_start: '2030-01-07T03:01:00Z' }], '2030-01-07', business.timezone)).toHaveLength(2)
      // Passo de 5 min: mantém o primeiro horário livre (logo após outro atendimento) e os múltiplos do passo.
      expect(availableStarts([{ start: '2030-01-07T12:47:00Z', latest_start: '2030-01-07T13:05:00Z' }], '2030-01-07', 'America/Sao_Paulo', 5))
        .toEqual(['2030-01-07T09:47:00-03:00', '2030-01-07T09:50:00-03:00', '2030-01-07T09:55:00-03:00', '2030-01-07T10:00:00-03:00', '2030-01-07T10:05:00-03:00'])
      expect(isAppointmentEvent({ id: id(81), occurred_at: scheduled.start, origin: 'public', action: 'appointment.requested', version: 1 })).toBe(true)
      expect(isAppointmentEvent({ id: id(80), occurred_at: scheduled.start, origin: 'account', action: 'appointment.updated', version: 2 })).toBe(true)
      expect(isAppointmentEvent({ id: id(80), occurred_at: 'yesterday', origin: 'account', action: 'updated' })).toBe(false)
      const first = commandKey(undefined, 'one')
      expect(commandKey(first, 'one')).toBe(first)
      expect(commandKey(first, 'two').key).not.toBe(first.key)
    })
    it('loads real availability with exclusion and preserves duration and retained inactive references', async () => {
      const { fetch } = mount(url => url.pathname.endsWith('/appointments') && url.searchParams.get('date') === '2030-01-07'
        ? json({ date: '2030-01-07', timezone: business.timezone, items: [scheduled] }) : undefined)
      await openEditing()
      await screen.findByText('Duração: 120 min (mantida do agendamento original)')
      expect(screen.getByLabelText('Profissional do agendamento')).toHaveValue(professional.id)
      expect(screen.getByLabelText('Horário disponível')).toHaveValue(scheduled.start)
      await waitFor(() => expect(fetch.mock.calls.some(([url]) => new URL(String(url)).searchParams.get('exclude_appointment_id') === scheduled.id)).toBe(true))
    })
    it('preserves form input and requires explicit current-version review before a stale retry', async () => {
      const bodies: Record<string, unknown>[] = []
      let updated = scheduled
      mount((url, init) => {
        if (init.method === 'PUT') {
          bodies.push(JSON.parse(String(init.body)) as Record<string, unknown>)
          if (bodies.length === 1) return problem('version_conflict')
          updated = { ...scheduled, start: String(bodies[1]?.start), end: '2030-01-07T11:05:00-03:00', version: 4, schedule_revision: 2 }
          return json(updated)
        }
        if (url.pathname.endsWith(`/appointments/${scheduled.id}`)) return json({ ...scheduled, version: 3, status: 'confirmed' })
        if (url.pathname.endsWith('/appointments') && url.searchParams.get('date') === '2030-01-07') return json({ date: '2030-01-07', timezone: business.timezone, items: [updated] })
        return undefined
      })
      await openEditing()
      await screen.findByRole('option', { name: '09:05' })
      fireEvent.change(screen.getByLabelText('Horário disponível'), { target: { value: '2030-01-07T09:05:00-03:00' } })
      fireEvent.click(screen.getByRole('button', { name: 'Salvar agendamento' }))
      await screen.findByText(/Este agendamento foi alterado por outra pessoa/)
      expect(screen.getByRole('button', { name: 'Salvar agendamento' })).toBeDisabled()
      fireEvent.click(screen.getByRole('button', { name: 'Carregar versão atual' }))
      await screen.findByText('Versão atual')
      expect(screen.getByRole('button', { name: 'Salvar agendamento' })).toBeDisabled()
      expect(screen.getByLabelText('Horário disponível')).toHaveValue('2030-01-07T09:05:00-03:00')
      fireEvent.click(screen.getByRole('button', { name: 'Usar versão revisada e manter minha entrada' }))
      await waitFor(() => expect(screen.getByRole('button', { name: 'Salvar agendamento' })).toBeEnabled())
      fireEvent.click(screen.getByRole('button', { name: 'Salvar agendamento' }))
      await screen.findByText('Agendamento atualizado.')
      expect(bodies.map(body => body.expected_version)).toEqual([2, 3])
    })
    it('keeps an identical retry key after an uncertain result and regenerates for a changed command', async () => {
      const keys: string[] = []
      mount((url, init) => {
        if (init.method === 'PUT') {
          keys.push(new Headers(init.headers).get('Idempotency-Key') ?? '')
          if (keys.length === 1) return Promise.reject(new TypeError('offline'))
          return problem('appointment_conflict', {
            field_errors: { start: 'Horário ocupado.' }, conflicts: [{ id: id(42), start: scheduled.start, end: scheduled.end }],
          })
        }
        if (url.pathname.endsWith('/appointments') && url.searchParams.get('date') === '2030-01-07') return json({ date: '2030-01-07', timezone: business.timezone, items: [scheduled] })
        return undefined
      })
      await openEditing()
      await waitFor(() => expect(screen.getByRole('button', { name: 'Salvar agendamento' })).toBeEnabled())
      fireEvent.click(screen.getByRole('button', { name: 'Salvar agendamento' }))
      await screen.findByText(/Não deu para confirmar se salvou/)
      fireEvent.click(screen.getByRole('button', { name: 'Salvar agendamento' }))
      await screen.findByText('Horário ocupado.')
      expect(screen.getByLabelText('Horário disponível')).toHaveAttribute('aria-invalid', 'true')
      expect(screen.getByLabelText('Horário disponível')).toHaveAccessibleDescription(/Horário ocupado\./)
      expect(keys[0]).toHaveLength(36)
      expect(keys[1]).toBe(keys[0])
      expect(screen.getByRole('list', { name: 'Reservas em conflito' })).toHaveTextContent('Outro agendamento: 07/01/2030, 09:00 até 07/01/2030, 11:00')
      fireEvent.change(screen.getByLabelText('Horário disponível'), { target: { value: '2030-01-07T09:05:00-03:00' } })
      fireEvent.click(screen.getByRole('button', { name: 'Salvar agendamento' }))
      await waitFor(() => expect(keys).toHaveLength(3))
      expect(keys[2]).not.toBe(keys[1])
    })
    it('records terminal outcomes with a version and key, then leaves only immutable consultation and audit', async () => {
      let body: unknown
      let result = scheduled
      mount((url, init) => {
        if (url.pathname.endsWith('/outcomes')) {
          body = JSON.parse(String(init.body))
          expect(new Headers(init.headers).get('Idempotency-Key')).toHaveLength(36)
          result = { ...scheduled, status: 'completed', version: 3 }
          return json(result)
        }
        if (url.pathname.endsWith('/appointments') && url.searchParams.get('date') === '2030-01-07') return json({ date: '2030-01-07', timezone: business.timezone, items: [result] })
        return undefined
      })
      // "Realizado" só depois do início: o relógio do navegador já passou das 9h de 07/01/2030.
      const now = vi.spyOn(Date, 'now').mockReturnValue(Date.parse('2030-01-07T12:30:00Z'))
      await openEditing()
      fireEvent.change(screen.getByLabelText('Resultado do atendimento'), { target: { value: 'completed' } })
      fireEvent.click(screen.getByRole('button', { name: 'Registrar resultado' }))
      await screen.findByText('Resultado registrado.')
      now.mockRestore()
      expect(body).toEqual({ status: 'completed', expected_version: 2 })
      expect(screen.getByText(/Este agendamento já foi encerrado/)).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Salvar agendamento' })).not.toBeInTheDocument()
      expect(screen.queryByLabelText('Resultado do atendimento')).not.toBeInTheDocument()
      expect(screen.getByRole('region', { name: 'Auditoria do agendamento' })).toBeInTheDocument()
    })
    it('blocks "Realizado" before the start and asks twice before canceling', async () => {
      const bodies: unknown[] = []
      mount((url, init) => {
        if (url.pathname.endsWith('/outcomes')) { bodies.push(JSON.parse(String(init.body))); return json({ ...scheduled, status: 'canceled', version: 3 }) }
        if (url.pathname.endsWith('/appointments') && url.searchParams.get('date') === '2030-01-07') return json({ date: '2030-01-07', timezone: business.timezone, items: [scheduled] })
        return undefined
      })
      await openEditing()
      const outcome = screen.getByLabelText('Resultado do atendimento')
      expect(within(outcome).getByRole('option', { name: /Realizado \(depois do início\)/ })).toBeDisabled()
      fireEvent.change(outcome, { target: { value: 'canceled' } })
      fireEvent.click(screen.getByRole('button', { name: 'Registrar resultado' }))
      expect(await screen.findByText(/não dá para desfazer/)).toBeInTheDocument()
      expect(bodies).toEqual([])
      fireEvent.click(screen.getByRole('button', { name: 'Sim, cancelar agendamento' }))
      await screen.findByText('Resultado registrado.')
      expect(bodies).toEqual([{ status: 'canceled', expected_version: 2 }])
    })
  })
describe('price and manual deposit', () => {
  it('shows the reserved price and records the deposit as paid through an explicit command', async () => {
    const pricedAppointment: Appointment = { ...appointment, status: 'scheduled', start: '2030-01-07T09:00:00-03:00', end: '2030-01-07T11:00:00-03:00',
      price_cents: 8000, deposit_cents: 2000, deposit_paid_at: null, source: 'public' }
    const writes: Array<{ url: string; body: unknown }> = []
    mount((url, init) => {
      if (init.method === 'POST' && url.pathname.endsWith('/deposit')) {
        writes.push({ url: url.pathname, body: JSON.parse(String(init.body)) })
        return json({ ...pricedAppointment, deposit_paid_at: '2030-01-06T12:00:00Z', version: pricedAppointment.version + 1 })
      }
      if (url.pathname.endsWith('/appointments') && url.searchParams.get('date') === '2030-01-07') return json({ date: '2030-01-07', timezone: business.timezone, items: [pricedAppointment] })
      return undefined
    })
    await screen.findByText(/Nenhuma profissional cadastrada|Equipe de hoje/)
    fireEvent.change(screen.getByLabelText('Data da agenda'), { target: { value: '2030-01-07' } })
    fireEvent.click(await screen.findByRole('button', { name: 'Consultar agendamento de Cliente histórica' }))
    const money = await screen.findByRole('region', { name: 'Valor e sinal' })
    expect(screen.getByText(/Pedido feito pelo link de agendamento/)).toBeVisible()
    expect(within(money).getByText('Pendente')).toBeVisible()
    fireEvent.click(within(money).getByRole('button', { name: 'Marcar sinal como pago' }))
    await screen.findByText('Sinal registrado como pago.')
    expect(writes).toEqual([{ url: `/api/v1/businesses/${business.id}/appointments/${pricedAppointment.id}/deposit`, body: { paid: true, expected_version: pricedAppointment.version } }])
    expect(within(screen.getByRole('region', { name: 'Valor e sinal' })).getByText('Pago')).toBeVisible()
  })
})

describe('first-access guide', () => {
  it('shows the remaining setup steps to the owner and can be dismissed', async () => {
    window.localStorage.clear()
    mount()
    const guide = await screen.findByRole('region', { name: 'Primeiros passos' })
    expect(within(guide).getByText('2 de 5 concluídos. Complete para começar a agendar.')).toBeVisible()
    expect(within(guide).getByRole('link', { name: /Cadastre a equipe/ })).toHaveAttribute('href', `/businesses/${business.id}/team`)
    expect(within(guide).getByRole('link', { name: /Defina os horários de atendimento/ })).toBeVisible()
    expect(within(guide).queryByRole('link', { name: /Cadastre os serviços/ })).not.toBeInTheDocument()
    expect(within(guide).getByRole('link', { name: /Ative o link de agendamento/ })).toHaveAttribute('href', `/businesses/${business.id}/booking`)
    expect(within(guide).getByRole('link', { name: 'Convide uma organizadora' })).toHaveAttribute('href', '/convites')
    fireEvent.click(within(guide).getByRole('button', { name: 'Dispensar' }))
    expect(screen.queryByRole('region', { name: 'Primeiros passos' })).not.toBeInTheDocument()
    expect(window.localStorage.getItem(`organizei:primeiros-passos:${business.id}`)).toBe('1')
  })
  it('counts working hours as defined when any active professional has them, not only the first', async () => {
    window.localStorage.clear()
    const carol = { ...professional, id: id(3), name: 'Carol', active: true }
    const dani = { ...professional, id: id(4), name: 'Dani', active: true }
    mount(url => {
      if (url.pathname.endsWith('/professionals')) return json({ items: [carol, dani] })
      if (url.pathname.endsWith('/clients')) return json({ items: [] })
      if (url.pathname.endsWith('/working-intervals')) {
        const owner = url.pathname.includes(dani.id) ? dani : carol
        return json({ professional_id: owner.id, timezone: business.timezone, version: 1,
          intervals: owner === dani ? [{ weekday: 1, start_minute: 540, end_minute: 1080 }] : [] })
      }
      return undefined
    })
    const guide = await screen.findByRole('region', { name: 'Primeiros passos' })
    expect(within(guide).getByText('3 de 5 concluídos. Complete para começar a agendar.')).toBeVisible()
    expect(within(guide).queryByRole('link', { name: /Defina os horários de atendimento/ })).not.toBeInTheDocument()
  })
  it('is not shown to organizers', async () => {
    window.localStorage.clear()
    mount(undefined, 'organizer')
    await screen.findByText(/Nenhuma profissional cadastrada|Equipe de hoje/)
    expect(screen.queryByRole('region', { name: 'Primeiros passos' })).not.toBeInTheDocument()
  })
})

describe('daily agenda', () => {
  it('guards snapshots, durations, scope, chronology and day metadata', () => {
    expect(isAppointment(appointment)).toBe(true)
    for (const patch of [{ schedule_revision: 0 }, { status: 'reopened' }, { end: appointment.start }, { duration_minutes: 30 }]) {
      expect(isAppointment({ ...appointment, ...patch })).toBe(false)
    }
    const guard = agendaGuard(business.id, '2030-01-07', professional.id)
    const page = { date: '2030-01-07', timezone: business.timezone, items: [appointment] }
    expect(guard(page)).toBe(true)
    expect(guard({ ...page, items: [{ ...appointment, business_id: id(99) }] })).toBe(false)
    expect(guard({ ...page, items: [{ ...appointment, professional_id: id(99) }] })).toBe(false)
    expect(guard({ ...page, items: [appointment, appointment] })).toBe(false)
    expect(guard({ ...page, date: '2030-01-08' })).toBe(false)
    expect(businessDate(new Date('2030-01-07T01:00:00Z'), business.timezone)).toBe('2030-01-06')
    const month = agendaGuard(business.id, '2030-01-01', '', 'month')
    const monthPage = { date: '2030-01-01', view: 'month' as const, timezone: business.timezone, from: '2030-01-01', to: '2030-01-31', items: [appointment] }
    expect(month(monthPage)).toBe(true)
    expect(month({ ...monthPage, to: '2030-01-30' })).toBe(false)
    expect(month({ ...monthPage, view: 'day' })).toBe(false)
    expect(month({ ...monthPage, next_cursor: 'more' })).toBe(false)
    const february = agendaGuard(business.id, '2030-02-01', '', 'month')
    expect(february({ date: '2030-02-01', view: 'month', timezone: business.timezone, from: '2030-02-01', to: '2030-02-28', items: [] })).toBe(true)
    expect(february({ date: '2030-02-01', view: 'month', timezone: business.timezone, from: '2030-02-01', to: '2030-02-29', items: [] })).toBe(false)
    const week = agendaGuard(business.id, '2030-01-07', '', 'week')
    const weekPage = { date: '2030-01-07', view: 'week' as const, timezone: business.timezone, from: '2030-01-07', to: '2030-01-13', items: [appointment] }
    expect(week(weekPage)).toBe(true)
    expect(week({ ...weekPage, from: '2030-01-06' })).toBe(false)
    expect(week({ ...weekPage, next_cursor: 'more' })).toBe(false)
  })
  it('shows empty days and inactive historical filters with overnight snapshots', async () => {
    mount(url => url.pathname.endsWith('/appointments') && url.searchParams.get('date') === '2030-01-07'
      ? json({ date: '2030-01-07', timezone: business.timezone, items: [appointment] }) : undefined)
    // Sem profissional ativa e sem atendimentos no dia: orienta em vez de mostrar uma grade sem dona.
    expect(await screen.findByRole('heading', { name: 'Nenhuma profissional cadastrada' })).toBeVisible()
    expect(screen.queryByText('08:00')).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Nenhum agendamento nesta data' })).not.toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Data da agenda'), { target: { value: '2030-01-07' } })
    const agenda = await screen.findByRole('region', { name: 'Agenda' })
    await within(agenda).findByText('Cliente histórica')
    expect(within(agenda).getByText('Realizado')).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Filtrar profissional'), { target: { value: professional.id } })
    expect(screen.getByRole('option', { name: 'Bia (inativa)' })).toBeInTheDocument()
    await within(agenda).findByText('Bia histórica')
  })
  it('does not render a cross-business response and permits an explicit retry', async () => {
    mount(url => url.pathname.endsWith('/appointments')
      ? json({ date: url.searchParams.get('date'), timezone: business.timezone, items: [{ ...appointment, business_id: id(99) }] }) : undefined)
    await screen.findByRole('button', { name: 'Tentar novamente' })
    expect(screen.queryByText('Cliente histórica')).not.toBeInTheDocument()
  })
  it.each(['owner', 'organizer'] as const)('shows %s one column per active professional, never the signed-in account', async role => {
    mount(url => url.pathname.endsWith('/professionals')
      ? json({ items: [professional, { ...professional, id: id(3), name: 'Carol', active: true }, { ...professional, id: id(4), name: 'Dani', active: true }] })
      : undefined, role)
    expect(await screen.findByRole('group', { name: 'Carol' })).toBeVisible()
    expect(screen.getByRole('group', { name: 'Dani' })).toBeVisible()
    expect(screen.queryByRole('group', { name: 'Ana' })).not.toBeInTheDocument()
    expect(screen.queryByRole('group', { name: 'Bia (inativa)' })).not.toBeInTheDocument()
    expect(screen.queryByText(/Agenda de/)).not.toBeInTheDocument()
  })
  it('tells the organizer when the business has no team yet', async () => {
    mount(url => url.pathname.endsWith('/professionals') ? json({ items: [] }) : undefined, 'organizer')
    expect(await screen.findByRole('heading', { name: 'Nenhuma profissional cadastrada' })).toBeVisible()
    expect(screen.getByText(/A responsável pelo negócio ainda não cadastrou a equipe/)).toBeVisible()
    expect(screen.queryByRole('link', { name: 'Cadastrar a equipe' })).not.toBeInTheDocument()
  })
  it.each(['owner', 'organizer'] as const)('offers Dia, Semana and Mês to %s', async role => {
    mount(() => undefined, role)
    await screen.findByText(/Nenhuma profissional cadastrada|Equipe de hoje/)
    const vista = screen.getByLabelText('Vista')
    expect(within(vista).getByRole('option', { name: 'Dia' })).toBeInTheDocument()
    expect(within(vista).getByRole('option', { name: 'Semana' })).toBeInTheDocument()
    expect(within(vista).getByRole('option', { name: 'Mês' })).toBeInTheDocument()
    expect(within(vista).queryByRole('option', { name: 'Ano' })).not.toBeInTheDocument()
  })
  it('switches day, week and month with one request per period', async () => {
    const morning: Appointment = { ...appointment, id: id(11), status: 'scheduled', start: '2030-01-07T09:00:00-03:00', end: '2030-01-07T11:00:00-03:00' }
    const { fetch } = mount(url => {
      if (!url.pathname.endsWith('/appointments')) return undefined
      const date = url.searchParams.get('date') ?? ''
      const view = url.searchParams.get('view') ?? 'day'
      if (view === 'week') {
        const [year, month, day] = date.split('-').map(Number)
        const cursor = new Date(Date.UTC(year ?? 0, (month ?? 1) - 1, day ?? 1))
        const lead = (cursor.getUTCDay() + 6) % 7
        const from = new Date(Date.UTC(year ?? 0, (month ?? 1) - 1, (day ?? 1) - lead)).toISOString().slice(0, 10)
        const to = new Date(Date.UTC(year ?? 0, (month ?? 1) - 1, (day ?? 1) - lead + 6)).toISOString().slice(0, 10)
        return json({ date, view, timezone: business.timezone, from, to, items: from === '2030-01-07' ? [morning] : [] })
      }
      if (view === 'month') {
        const [year, month] = date.split('-').map(Number)
        const last = new Date(Date.UTC(year ?? 0, month ?? 0, 0)).getUTCDate()
        const prefix = date.slice(0, 7)
        return json({
          date, view, timezone: business.timezone, from: `${prefix}-01`, to: `${prefix}-${String(last).padStart(2, '0')}`,
          items: prefix === '2030-01' ? [appointment, morning] : [],
        })
      }
      if (date === '2030-01-07' || date === '2030-01-08') return json({ date, timezone: business.timezone, items: date === '2030-01-07' ? [morning] : [] })
      return json({ date, timezone: business.timezone, items: [] })
    })
    const calls = (view: string) => fetch.mock.calls.filter(([input]) => new URL(String(input)).searchParams.get('view') === view)
    // Sem profissional ativa e sem atendimentos no dia: orienta em vez de mostrar uma grade sem dona.
    expect(await screen.findByRole('heading', { name: 'Nenhuma profissional cadastrada' })).toBeVisible()
    expect(screen.queryByText('08:00')).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Nenhum agendamento nesta data' })).not.toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Data da agenda'), { target: { value: '2030-01-07' } })
    await screen.findByRole('button', { name: 'Consultar agendamento de Cliente histórica' })
    fireEvent.click(screen.getByRole('button', { name: 'Próximo dia' }))
    expect(screen.getByLabelText('Data da agenda')).toHaveValue('2030-01-08')
    fireEvent.click(screen.getByRole('button', { name: 'Dia anterior' }))
    expect(screen.getByLabelText('Data da agenda')).toHaveValue('2030-01-07')
    fireEvent.change(screen.getByLabelText('Vista'), { target: { value: 'week' } })
    expect(await screen.findByRole('group', { name: 'Seg 7' })).toBeVisible()
    expect(screen.getByText('08:00')).toBeVisible()
    expect(screen.getByText('19:00')).toBeVisible()
    expect(screen.getAllByText('7–13 jan 2030').length).toBeGreaterThan(0)
    expect(screen.getAllByRole('group').map(group => group.getAttribute('aria-label'))).toEqual(['Seg 7', 'Ter 8', 'Qua 9', 'Qui 10', 'Sex 11', 'Sáb 12', 'Dom 13'])
    await waitFor(() => expect(calls('week')).toHaveLength(1))
    fireEvent.click(screen.getByRole('button', { name: 'Próxima semana' }))
    expect((await screen.findAllByText('14–20 jan 2030')).length).toBeGreaterThan(0)
    await waitFor(() => expect(calls('week')).toHaveLength(2))
    fireEvent.click(screen.getByRole('button', { name: 'Semana anterior' }))
    expect((await screen.findAllByText('7–13 jan 2030')).length).toBeGreaterThan(0)
    fireEvent.change(screen.getByLabelText('Filtrar profissional'), { target: { value: professional.id } })
    await waitFor(() => expect(calls('week').some(([input]) => new URL(String(input)).searchParams.get('professional_id') === professional.id)).toBe(true))
    fireEvent.change(screen.getByLabelText('Vista'), { target: { value: 'month' } })
    const grid = await screen.findByRole('grid', { name: /janeiro 2030/i })
    expect(within(grid).getAllByRole('columnheader').map(header => header.textContent)).toEqual(['Seg', 'Ter', 'Qua', 'Qui', 'Sex', 'Sáb', 'Dom'])
    expect(within(grid).getAllByRole('gridcell')).toHaveLength(35)
    fireEvent.click(screen.getByRole('button', { name: 'Próximo mês' }))
    expect(await screen.findByRole('grid', { name: /fevereiro 2030/i })).toBeVisible()
    fireEvent.click(screen.getByRole('button', { name: 'Mês anterior' }))
    const january = await screen.findByRole('grid', { name: /janeiro 2030/i })
    fireEvent.click(within(january).getByRole('button', { name: 'terça-feira, 8 de janeiro de 2030, 0 agendamentos' }))
    expect(screen.getByLabelText('Vista')).toHaveValue('day')
    expect(await screen.findByLabelText('Data da agenda')).toHaveValue('2030-01-08')
    expect(calls('week').length).toBeLessThan(6)
    expect(calls('month').length).toBeLessThan(6)
  })
})
