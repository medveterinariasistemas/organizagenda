import { StrictMode } from 'react'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { beforeAll, describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { createQueryClient } from '../src/query'
import {
  getWeek, isAvailableIntervals, isBlock, isDate, isWeeklyAvailability, isWorkingInterval,
  minuteText, parseMinute, validWeek, type Block, type WeeklyAvailability,
} from '../src/api/availability'
import type { Business, Session } from '../src/api/identity'

const id = (n: number) => `00000000-0000-4000-8000-${String(n).padStart(12, '0')}`
const business: Business = { id: id(1), name: 'Salão Aurora', timezone: 'America/Sao_Paulo', active: true, version: 1 }
const professional = { id: id(2), business_id: business.id, name: 'Bia', active: true, version: 2 }
const other = { ...professional, id: id(3), name: 'Lia' }
const service = { ...professional, id: id(4), name: 'Corte', duration_minutes: 30 }
const session: Session = {
  id: id(5), csrf_token: 'unit-csrf', expires_at: '2099-01-01T12:00:00Z',
  account: { id: id(6), name: 'Ana', login: 'ana', active: true, administrator: false, password_change_required: false, version: 1 },
}
const week: WeeklyAvailability = {
  professional_id: professional.id, timezone: business.timezone, version: 2,
  intervals: [{ weekday: 1, start_minute: 540, end_minute: 1440 }],
}
const block: Block = {
  id: id(7), business_id: business.id, professional_id: professional.id,
  start: '2030-01-07T12:00:00Z', end: '2030-01-07T13:00:00Z', version: 1,
}
const available = {
  date: '2030-01-07', timezone: business.timezone, professional_id: professional.id, service_id: service.id, duration_minutes: 30,
  intervals: [{ start: '2030-01-07T13:00:00Z', end: '2030-01-07T14:00:00Z', latest_start: '2030-01-07T13:30:00Z' }],
}
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), {
  status, headers: { 'Content-Type': 'application/json', 'X-Request-ID': 'availability-unit' },
})
const problem = (status: number, extra: object = {}) => new Response(JSON.stringify({
  type: 'about:blank', title: 'Erro', status, code: 'version_conflict', request_id: 'availability-unit', ...extra,
}), { status, headers: { 'Content-Type': 'application/problem+json', 'X-Request-ID': 'availability-unit' } })
type Handler = (url: URL, init: RequestInit) => Response | Promise<Response> | undefined
function mount(handler: Handler = () => undefined, role: 'owner' | 'organizer' = 'owner', strict = false) {
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init = {}) => {
    const url = new URL(String(input))
    const result = handler(url, init)
    if (result) return result
    if (url.pathname.endsWith('/me')) return json(session)
    if (url.pathname === '/api/v1/businesses') return json({ items: [{ ...business, roles: [role] }] })
    if (url.pathname.endsWith('/professionals')) return json({ items: [professional, other] })
    if (url.pathname.endsWith('/services')) return json({ items: [service] })
    if (url.pathname.endsWith('/working-intervals')) return json({ ...week, professional_id: url.pathname.includes(other.id) ? other.id : professional.id })
    if (url.pathname.endsWith('/blocks')) return json({ items: [] })
    if (url.pathname.endsWith('/closures')) return json({ items: [] })
    throw new Error('Unexpected API path')
  })
  const client = createQueryClient()
  const tree = <QueryClientProvider client={client}><MemoryRouter initialEntries={[`/businesses/${business.id}/availability`]}><App /></MemoryRouter></QueryClientProvider>
  const view = render(strict ? <StrictMode>{tree}</StrictMode> : tree)
  return { fetch, client, ...view }
}
async function selectProfessional() {
  await screen.findByRole('option', { name: 'Bia' })
  fireEvent.change(screen.getByLabelText('Profissional', { exact: true }), { target: { value: professional.id } })
  await screen.findByRole('form', { name: 'Editar semana' })
}
beforeAll(() => {
  HTMLDialogElement.prototype.showModal = function () { this.setAttribute('open', '') }
  HTMLDialogElement.prototype.close = function () { this.removeAttribute('open') }
})

describe('availability boundary guards', () => {
  it('loads the week under StrictMode double mounting and after switching professionals', async () => {
    mount(undefined, 'owner', true)
    await selectProfessional()
    fireEvent.change(screen.getByLabelText('Profissional', { exact: true }), { target: { value: other.id } })
    expect(await screen.findByRole('form', { name: 'Editar semana' })).toBeVisible()
    expect(screen.queryByText('Consultando semana de trabalho…')).toBeNull()
  })
  it('accepts empty weeks, adjacent intervals and end 24:00 without accepting invalid or overlapping rows', () => {
    expect(isWeeklyAvailability({ ...week, intervals: [] })).toBe(true)
    expect(validWeek([{ weekday: 0, start_minute: 0, end_minute: 60 }, { weekday: 0, start_minute: 60, end_minute: 1440 }])).toBe(true)
    expect(validWeek([{ weekday: 0, start_minute: 0, end_minute: 61 }, { weekday: 0, start_minute: 60, end_minute: 1440 }])).toBe(false)
    expect(minuteText(1440)).toBe('24:00')
    expect(parseMinute('24:00', true)).toBe(1440)
    for (const text of ['24:00', '09:60', '-1:00', '9:00']) expect(parseMinute(text)).toBeNaN()
    for (const interval of [
      { weekday: 7, start_minute: 0, end_minute: 60 },
      { weekday: 1, start_minute: 60, end_minute: 60 },
      { weekday: 1, start_minute: 0.5, end_minute: 60 },
    ]) expect(isWorkingInterval(interval)).toBe(false)
  })
  it('rejects invalid timezone, calendar instants, versions and windows too short for the service', () => {
    expect(isDate('2030-02-29')).toBe(false)
    expect(isDate('2032-02-29')).toBe(true)
    expect(isWeeklyAvailability({ ...week, timezone: 'invalid' })).toBe(false)
    expect(isWeeklyAvailability({ ...week, version: 0 })).toBe(false)
    expect(isBlock(block)).toBe(true)
    expect(isBlock({ ...block, end: block.start })).toBe(false)
    expect(isBlock({ ...block, start: '2030-02-30T12:00:00Z' })).toBe(false)
    expect(isAvailableIntervals(available)).toBe(true)
    expect(isAvailableIntervals({ ...available, duration_minutes: 61 })).toBe(false)
    expect(isAvailableIntervals({ ...available, intervals: [{ ...available.intervals[0], latest_start: '2030-01-07T12:00:00Z' }] })).toBe(false)
  })
  it('rejects a response for a different professional before exposing it', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(json({ ...week, professional_id: other.id }))
    await expect(getWeek(business.id, professional.id, new AbortController().signal)).rejects.toMatchObject({ kind: 'protocol' })
  })
})

describe('availability workspace', () => {
  it.each(['owner', 'organizer'] as const)('submits one complete %s week with professional version, CSRF, explicit pending and end 24:00', async role => {
    let input: RequestInit | undefined
    let writes = 0
    let finish!: (response: Response) => void
    mount((url, init) => {
      if (url.pathname.endsWith('/working-intervals') && init.method === 'PUT') {
        writes++
        input = init
        return new Promise(resolve => { finish = resolve })
      }
    }, role)
    await selectProfessional()
    expect(screen.getByLabelText('Fim Segunda-feira 1')).toHaveValue('24:00')
    expect(screen.getByLabelText('Fim Segunda-feira 1')).toHaveAttribute('type', 'text')
    fireEvent.click(screen.getByRole('button', { name: 'Salvar semana' }))
    fireEvent.submit(screen.getByRole('form', { name: 'Editar semana' }))
    await waitFor(() => expect(input).toBeDefined())
    expect(screen.getByRole('form', { name: 'Editar semana' })).toHaveAttribute('aria-busy', 'true')
    expect(screen.queryByText('Semana salva com sucesso.')).toBeNull()
    expect(screen.getByLabelText('Fim Segunda-feira 1')).toBeDisabled()
    expect(screen.getByLabelText('Fim Segunda-feira 1')).toHaveValue('24:00')
    expect(writes).toBe(1)
    expect(JSON.parse(String(input?.body))).toEqual({ expected_version: 2, intervals: week.intervals })
    expect(new Headers(input?.headers).get('X-CSRF-Token')).toBe('unit-csrf')
    await act(async () => finish(json({ ...week, version: 3 })))
    await screen.findByText('Semana salva com sucesso.')
    expect(screen.getByLabelText('Fim Segunda-feira 1')).toBeEnabled()
    expect(writes).toBe(1)
  })
  it('allows clearing the full week without removing independent blocks', async () => {
    let payload: unknown
    mount((url, init) => {
      if (url.pathname.endsWith('/working-intervals') && init.method === 'PUT') {
        payload = JSON.parse(String(init.body))
        return json({ ...week, intervals: [], version: 3 })
      }
    })
    await selectProfessional()
    fireEvent.click(screen.getByRole('button', { name: 'Remover Segunda-feira 1' }))
    expect(screen.getByText(/todo o expediente semanal será removido/)).toBeVisible()
    fireEvent.click(screen.getByRole('button', { name: 'Salvar semana' }))
    await screen.findByText('Semana salva com sucesso.')
    expect(payload).toEqual({ expected_version: 2, intervals: [] })
  })
  it('copies one day to other days before saving, replacing their hours', async () => {
    let payload: { intervals: Array<{ weekday: number; start_minute: number; end_minute: number }> } | undefined
    mount((url, init) => {
      if (url.pathname.endsWith('/working-intervals') && init.method === 'PUT') {
        payload = JSON.parse(String(init.body))
        return json({ ...week, intervals: payload?.intervals ?? [], version: 3 })
      }
    })
    await selectProfessional()
    // Segunda: 09:00–12:00 e 13:00–19:00; sábado já tinha um horário que será substituído.
    fireEvent.change(screen.getByLabelText('Início Segunda-feira 1'), { target: { value: '09:00' } })
    fireEvent.change(screen.getByLabelText('Fim Segunda-feira 1'), { target: { value: '12:00' } })
    fireEvent.click(screen.getByRole('button', { name: 'Adicionar intervalo Segunda-feira' }))
    fireEvent.change(screen.getByLabelText('Início Segunda-feira 2'), { target: { value: '13:00' } })
    fireEvent.change(screen.getByLabelText('Fim Segunda-feira 2'), { target: { value: '19:00' } })
    fireEvent.click(screen.getByRole('button', { name: 'Adicionar intervalo Sábado' }))
    expect(screen.queryByRole('button', { name: /Copiar Domingo/ })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Copiar Segunda-feira para…' }))
    const copy = screen.getByRole('group', { name: 'Copiar os horários de Segunda-feira para' })
    expect(within(copy).getByRole('button', { name: 'Aplicar cópia' })).toBeDisabled()
    fireEvent.click(within(copy).getByRole('button', { name: 'Segunda a sábado' }))
    expect(within(copy).getByLabelText('Sábado')).toBeChecked()
    expect(within(copy).getByLabelText('Domingo')).not.toBeChecked()
    fireEvent.click(within(copy).getByRole('button', { name: 'Aplicar cópia' }))
    expect(screen.queryByRole('group', { name: /Copiar os horários/ })).not.toBeInTheDocument()
    expect(screen.getByLabelText('Fim Sábado 2')).toHaveValue('19:00')
    expect(screen.queryByLabelText('Início Sábado 3')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Salvar semana' }))
    await screen.findByText('Semana salva com sucesso.')
    const byDay = (day: number) => payload?.intervals.filter(item => item.weekday === day).map(item => [item.start_minute, item.end_minute])
    for (const day of [1, 2, 3, 4, 5, 6]) expect(byDay(day)).toEqual([[540, 720], [780, 1140]])
    expect(byDay(0)).toEqual([])
  })
  it('keeps invalid rows visible, identifies fields and never sends an invalid week', async () => {
    const { fetch } = mount()
    await selectProfessional()
    fireEvent.change(screen.getByLabelText('Fim Segunda-feira 1'), { target: { value: '09:00' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar semana' }))
    expect(screen.getByLabelText('Fim Segunda-feira 1')).toHaveAttribute('aria-invalid', 'true')
    // O foco vai para o campo com problema, não só para o aviso no fim da página.
    expect(screen.getByLabelText('Fim Segunda-feira 1')).toHaveFocus()
    fireEvent.change(screen.getByLabelText('Fim Segunda-feira 1'), { target: { value: '12:00' } })
    fireEvent.click(screen.getByRole('button', { name: 'Adicionar intervalo Segunda-feira' }))
    // O novo intervalo nasce depois do último, com 1h de pausa, e não sobreposto.
    expect(screen.getByLabelText('Início Segunda-feira 2')).toHaveValue('13:00')
    expect(screen.getByLabelText('Fim Segunda-feira 2')).toHaveValue('18:00')
    fireEvent.change(screen.getByLabelText('Início Segunda-feira 2'), { target: { value: '11:00' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar semana' }))
    expect(screen.getByLabelText('Início Segunda-feira 2')).toHaveAccessibleDescription(/se sobrepõe a outro do mesmo dia/)
    expect(screen.getByText(/Revise os horários de Segunda-feira/)).toHaveTextContent('sem sobreposição')
    expect(fetch.mock.calls.filter(([, init]) => init?.method === 'PUT')).toHaveLength(0)
  })
  it('identifies reservation conflicts and server fields, preserves drafts and never reports rejected data as saved', async () => {
    mount((url, init) => {
      if (url.pathname.endsWith('/working-intervals') && init.method === 'PUT') return problem(409, {
        code: 'availability_conflict', conflicts: [{ id: id(10), start: block.start, end: block.end }],
        field_errors: { intervals: 'A reserva precisa permanecer coberta.' },
      })
    })
    await selectProfessional()
    fireEvent.change(screen.getByLabelText('Início Segunda-feira 1'), { target: { value: '10:00' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar semana' }))
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Nenhuma mudança foi salva')
    expect(alert).toHaveTextContent(id(10))
    expect(alert).toHaveTextContent('07/01/2030, 09:00')
    expect(alert).toHaveTextContent('A reserva precisa permanecer coberta.')
    expect(screen.getByLabelText('Início Segunda-feira 1')).toHaveValue('10:00')
    expect(screen.queryByText('Semana salva com sucesso.')).toBeNull()
    expect(screen.getByRole('button', { name: 'Salvar semana' })).toBeEnabled()
  })
  it('requires explicit stale review, reads the current resource and retries only after a new confirmation', async () => {
    let version = 2
    const commands: unknown[] = []
    mount((url, init) => {
      if (!url.pathname.endsWith('/working-intervals')) return
      if (init.method === 'PUT') {
        commands.push(JSON.parse(String(init.body)))
        return commands.length === 1 ? problem(409) : json({ ...week, version: 5 })
      }
      return json({ ...week, version })
    })
    await selectProfessional()
    fireEvent.change(screen.getByLabelText('Início Segunda-feira 1'), { target: { value: '10:00' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar semana' }))
    await screen.findByRole('button', { name: 'Atualizar para revisão' })
    expect(screen.getByRole('button', { name: 'Salvar semana' })).toBeDisabled()
    version = 4
    fireEvent.click(screen.getByRole('button', { name: 'Atualizar para revisão' }))
    await screen.findByText(/Semana atualizada para revisão/)
    expect(screen.getByText('Ver semana salva')).toBeInTheDocument()
    expect(screen.getByLabelText('Início Segunda-feira 1')).toHaveValue('10:00')
    expect(commands).toHaveLength(1)
    fireEvent.click(screen.getByRole('button', { name: 'Salvar semana' }))
    await screen.findByText('Semana salva com sucesso.')
    expect(commands[1]).toEqual({ expected_version: 4, intervals: [{ weekday: 1, start_minute: 600, end_minute: 1440 }] })
  })
  it('creates offset blocks, edits with expected version and confirms an independent removal', async () => {
    const commands: Array<{ method: string; body: unknown }> = []
    let saved: Block | undefined
    mount((url, init) => {
      if (!url.pathname.includes('/blocks')) return
      if (init.method === 'DELETE') {
        commands.push({ method: init.method, body: JSON.parse(String(init.body)) }); saved = undefined
        return new Response(null, { status: 204, headers: { 'X-Request-ID': 'availability-unit' } })
      }
      if (init.method === 'POST' || init.method === 'PUT') {
        commands.push({ method: init.method, body: JSON.parse(String(init.body)) })
        saved = { ...block, version: init.method === 'POST' ? 1 : 2 }
        return json(saved, init.method === 'POST' ? 201 : 200)
      }
      return json({ items: saved ? [saved] : [] })
    })
    await selectProfessional()
    fireEvent.change(screen.getByLabelText('Início do bloqueio'), { target: { value: '2030-01-07T09:00' } })
    fireEvent.change(screen.getByLabelText('Fim do bloqueio'), { target: { value: '2030-01-07T10:00' } })
    fireEvent.click(screen.getByRole('button', { name: 'Criar bloqueio' }))
    await screen.findByText('Bloqueio criado com sucesso.')
    expect(commands[0]).toEqual({ method: 'POST', body: { professional_id: professional.id, start: '2030-01-07T09:00:00-03:00', end: '2030-01-07T10:00:00-03:00' } })
    fireEvent.click(await screen.findByRole('button', { name: `Editar bloqueio ${block.id}` }))
    expect(screen.getByLabelText('Início do bloqueio')).toHaveFocus()
    fireEvent.click(screen.getByRole('button', { name: 'Salvar bloqueio' }))
    await screen.findByText('Bloqueio atualizado com sucesso.')
    expect(commands[1]).toEqual({ method: 'PUT', body: { expected_version: 1, start: block.start, end: block.end } })
    fireEvent.click(await screen.findByRole('button', { name: `Remover bloqueio ${block.id}` }))
    const dialog = screen.getByRole('dialog')
    expect(dialog).toHaveTextContent('Reservas e outros bloqueios serão preservados')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Confirmar remoção' }))
    await screen.findByText('Bloqueio removido com sucesso.')
    expect(commands[2]).toEqual({ method: 'DELETE', body: { expected_version: 2 } })
  })
  it('requires ordered absolute block instants and displays server rejection without a success', async () => {
    const { fetch } = mount((url, init) => {
      if (url.pathname.endsWith('/blocks') && init.method === 'POST') return problem(422, {
        code: 'invalid_input', field_errors: { start: 'Escolha um instante válido.' },
      })
    })
    await selectProfessional()
    // Sem início: bloqueia antes de qualquer envio.
    fireEvent.change(screen.getByLabelText('Fim do bloqueio'), { target: { value: '2030-01-07T09:00' } })
    fireEvent.click(screen.getByRole('button', { name: 'Criar bloqueio' }))
    expect(screen.getByLabelText('Início do bloqueio')).toHaveAttribute('aria-invalid', 'true')
    expect(fetch.mock.calls.filter(([, init]) => init?.method === 'POST')).toHaveLength(0)
    // Fim igual ao início: inválido.
    fireEvent.change(screen.getByLabelText('Início do bloqueio'), { target: { value: '2030-01-07T09:00' } })
    fireEvent.click(screen.getByRole('button', { name: 'Criar bloqueio' }))
    expect(screen.getByLabelText('Fim do bloqueio')).toHaveAttribute('aria-invalid', 'true')
    fireEvent.change(screen.getByLabelText('Fim do bloqueio'), { target: { value: '2030-01-07T10:00' } })
    fireEvent.click(screen.getByRole('button', { name: 'Criar bloqueio' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Escolha um instante válido.')
    expect(screen.queryByText('Bloqueio criado com sucesso.')).toBeNull()
    expect(screen.getByLabelText('Início do bloqueio')).toHaveValue('2030-01-07T09:00')
  })
  it('shows full-duration free windows and latest start, and handles a valid empty date', async () => {
    mount((url) => {
      if (url.pathname.endsWith('/availability')) return json({ ...available, date: url.searchParams.get('date'), intervals: url.searchParams.get('date') === available.date ? available.intervals : [] })
    })
    await selectProfessional()
    await screen.findByRole('option', { name: 'Corte · 30 min' })
    fireEvent.change(screen.getByLabelText('Serviço da consulta'), { target: { value: service.id } })
    fireEvent.change(screen.getByLabelText('Data da consulta'), { target: { value: available.date } })
    fireEvent.click(screen.getByRole('button', { name: 'Consultar disponibilidade' }))
    await screen.findByText(/Último início possível/)
    expect(screen.getByText(/duração integral: 30 minutos/)).toHaveTextContent('nenhuma reserva foi feita')
    fireEvent.change(screen.getByLabelText('Data da consulta'), { target: { value: '2030-01-08' } })
    expect(screen.queryByText(/Último início possível/)).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Consultar disponibilidade' }))
    await screen.findByRole('heading', { name: 'Nenhum horário disponível' })
  })
  it('aborts commands and sensitive queries on professional change, without leaking a previous draft or late success', async () => {
    let mutationSignal: AbortSignal | undefined
    const { client } = mount((url, init) => {
      if (url.pathname.endsWith('/working-intervals') && init.method === 'PUT') {
        mutationSignal = init.signal ?? undefined
        return new Promise<Response>((_resolve, reject) => init.signal?.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError'))))
      }
    })
    await selectProfessional()
    fireEvent.change(screen.getByLabelText('Início Segunda-feira 1'), { target: { value: '11:00' } })
    fireEvent.click(screen.getByRole('button', { name: 'Salvar semana' }))
    await waitFor(() => expect(mutationSignal).toBeDefined())
    fireEvent.change(screen.getByLabelText('Profissional', { exact: true }), { target: { value: other.id } })
    await waitFor(() => expect(mutationSignal?.aborted).toBe(true))
    await waitFor(() => expect(screen.getByLabelText('Início Segunda-feira 1')).toHaveValue('09:00'))
    expect(screen.queryByText('Semana salva com sucesso.')).toBeNull()
    expect(client.getMutationCache().getAll()).toHaveLength(0)
    await waitFor(() => expect(client.getQueryCache().getAll().some(query =>
      query.queryKey.includes(professional.id))).toBe(false))
  })
})
