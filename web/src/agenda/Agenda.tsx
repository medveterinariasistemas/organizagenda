import { useEffect, useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { useInfiniteQuery } from '@tanstack/react-query'
import { businessDate, businessInstant, getAppointment, listAgenda, statusLabels, type AgendaView, type Appointment } from '../api/agenda'
import { isID, isInstant } from '../api/contracts'
import { listCatalog, type Professional } from '../api/catalog'
import { formatInstant, isDate, zonedInstant } from '../api/availability'
import type { Session, Workspace } from '../api/identity'
import { useAuth, errorMessage } from '../auth'
import { ApiError } from '../api/client'
import { EmptyState, ErrorState, PendingState } from '../components/feedback'
import { InputField, SelectField } from '../components/form'
import { businessQueryKey } from '../query'
import { AppointmentEditor } from './AppointmentEditor'
import { SetupGuide } from './SetupGuide'
import { Icon } from '../components/Icon'

const TONES = ['#2152e5', '#0e9384', '#7a5af8', '#dd2590', '#f79009', '#0ba5ec', '#66c61c', '#e04f16']
const WEEKDAYS = ['Seg', 'Ter', 'Qua', 'Qui', 'Sex', 'Sáb', 'Dom']
const MONTHS = ['Janeiro', 'Fevereiro', 'Março', 'Abril', 'Maio', 'Junho', 'Julho', 'Agosto', 'Setembro', 'Outubro', 'Novembro', 'Dezembro']

function shiftDate(iso: string, days: number) {
  const [year, month, day] = iso.split('-').map(Number)
  return new Date(Date.UTC(year ?? 0, (month ?? 1) - 1, (day ?? 1) + days)).toISOString().slice(0, 10)
}

function weekStart(iso: string) {
  const [year, month, day] = iso.split('-').map(Number)
  const lead = (new Date(Date.UTC(year ?? 0, (month ?? 1) - 1, day ?? 1)).getUTCDay() + 6) % 7
  return shiftDate(iso, -lead)
}

function weekDays(iso: string) {
  const start = weekStart(iso)
  return Array.from({ length: 7 }, (_, index) => shiftDate(start, index))
}

function periodStart(view: AgendaView, cursor: string) {
  if (view === 'week') return weekStart(cursor)
  if (view === 'month') return `${cursor.slice(0, 7)}-01`
  return cursor
}

function samePeriod(view: AgendaView, cursor: string, day: string) {
  if (!isDate(day) || !isDate(cursor)) return false
  if (view === 'week') return weekStart(day) === weekStart(cursor)
  if (view === 'month') return day.slice(0, 7) === cursor.slice(0, 7)
  return day === cursor
}

function fallbackDay(view: AgendaView, cursor: string, today: string) {
  if (view === 'day' || samePeriod(view, cursor, today)) return view === 'day' ? cursor : today
  return periodStart(view, cursor)
}

function stepCursor(cursor: string, view: AgendaView, delta: number) {
  if (!isDate(cursor)) return cursor
  const [year, month, day] = cursor.split('-').map(Number)
  if (view === 'week') return shiftDate(weekStart(cursor), delta * 7)
  const date = view === 'month'
    ? new Date(Date.UTC(year ?? 0, (month ?? 1) - 1 + delta, 1))
    : new Date(Date.UTC(year ?? 0, (month ?? 1) - 1, (day ?? 1) + delta))
  const nextYear = date.getUTCFullYear()
  if (nextYear < 1 || nextYear > 9999) return cursor
  return date.toISOString().slice(0, 10)
}

function shortMonth(iso: string) {
  return new Intl.DateTimeFormat('pt-BR', { month: 'short', timeZone: 'UTC' }).format(new Date(`${iso}T12:00:00Z`)).replace('.', '').trim()
}

function periodLabel(view: AgendaView, cursor: string) {
  const noon = new Date(`${cursor}T12:00:00Z`)
  if (view === 'week') {
    const days = weekDays(cursor)
    const first = days[0] ?? cursor
    const last = days[6] ?? cursor
    const year = last.slice(0, 4)
    if (first.slice(0, 7) === last.slice(0, 7)) return `${Number(first.slice(8))}–${Number(last.slice(8))} ${shortMonth(last)} ${year}`
    return `${Number(first.slice(8))} ${shortMonth(first)}–${Number(last.slice(8))} ${shortMonth(last)} ${year}`
  }
  if (view === 'month') {
    const month = new Intl.DateTimeFormat('pt-BR', { month: 'long', timeZone: 'UTC' }).format(noon)
    return `${month.charAt(0).toUpperCase()}${month.slice(1)} ${cursor.slice(0, 4)}`
  }
  return new Intl.DateTimeFormat('pt-BR', { dateStyle: 'full', timeZone: 'UTC' }).format(noon)
}

function longDate(iso: string) {
  return new Intl.DateTimeFormat('pt-BR', { dateStyle: 'full', timeZone: 'UTC' }).format(new Date(`${iso}T12:00:00Z`))
}

function appointmentDates(item: Appointment, timezone: string) {
  const opened = businessInstant(item.start, timezone)
  const closed = businessInstant(item.end, timezone)
  const start = opened.slice(0, 10)
  let end = closed.slice(0, 10)
  if (closed.slice(11, 19) === '00:00:00') end = shiftDate(end, -1)
  if (end < start) end = start
  const dates: string[] = []
  for (let date = start; date <= end && dates.length < 366; date = shiftDate(date, 1)) dates.push(date)
  return dates
}

function monthCells(cursor: string) {
  const [year, month] = cursor.split('-').map(Number)
  const lead = (new Date(Date.UTC(year ?? 0, (month ?? 1) - 1, 1)).getUTCDay() + 6) % 7
  const count = new Date(Date.UTC(year ?? 0, month ?? 1, 0)).getUTCDate()
  const prefix = cursor.slice(0, 7)
  const cells: Array<{ date: string; inMonth: boolean }> = []
  for (let index = 0; index < lead; index += 1) cells.push({ date: shiftDate(`${prefix}-01`, index - lead), inMonth: false })
  for (let day = 1; day <= count; day += 1) cells.push({ date: `${prefix}-${String(day).padStart(2, '0')}`, inMonth: true })
  while (cells.length % 7 !== 0) cells.push({ date: shiftDate(cells[cells.length - 1]?.date ?? `${prefix}-01`, 1), inMonth: false })
  return cells
}

function toneFor(id: string) {
  let hash = 0
  for (let index = 0; index < id.length; index += 1) hash = (Math.imul(hash, 33) + id.charCodeAt(index)) >>> 0
  return TONES[hash % TONES.length] ?? '#355c7d'
}

function clock(instant: string, timezone: string) {
  const minute = minuteOf(instant, timezone).minute
  return `${String(Math.floor(minute / 60)).padStart(2, '0')}:${String(minute % 60).padStart(2, '0')}`
}

function minuteOf(instant: string, timezone: string) {
  const local = businessInstant(instant, timezone)
  return { day: local.slice(0, 10), minute: Number(local.slice(11, 13)) * 60 + Number(local.slice(14, 16)) }
}

function spanOn(date: string, start: string, end: string, timezone: string) {
  const opened = minuteOf(start, timezone)
  const closed = minuteOf(end, timezone)
  const startMin = opened.day < date ? 0 : opened.minute
  let endMin = closed.day > date ? 24 * 60 : closed.minute
  if (endMin <= startMin) endMin = Math.min(24 * 60, startMin + 30)
  return {
    startMin: Math.max(0, Math.min(startMin, 24 * 60 - 15)),
    endMin: Math.max(startMin + 15, Math.min(endMin, 24 * 60)),
  }
}

function place(items: Appointment[], date: string, timezone: string) {
  const sorted = [...items].sort((a, b) => Date.parse(a.start) - Date.parse(b.start) || (a.id < b.id ? -1 : 1))
  const placed: Array<{ item: Appointment; lane: number; lanes: number; startMin: number; endMin: number }> = []
  let cluster: Array<{ item: Appointment; lane: number; endMin: number; startMin: number }> = []
  let clusterEnd = -1
  const flush = () => {
    const lanes = Math.max(1, ...cluster.map(entry => entry.lane + 1))
    for (const entry of cluster) placed.push({ ...entry, lanes })
    cluster = []
    clusterEnd = -1
  }
  for (const item of sorted) {
    const span = spanOn(date, item.start, item.end, timezone)
    if (cluster.length && span.startMin >= clusterEnd) flush()
    const used = new Set(cluster.filter(entry => entry.endMin > span.startMin).map(entry => entry.lane))
    let lane = 0
    while (used.has(lane)) lane += 1
    cluster.push({ item, lane, ...span })
    clusterEnd = Math.max(clusterEnd, span.endMin)
  }
  if (cluster.length) flush()
  return placed
}

export function Agenda({ business, session }: { business: Workspace; session: Session }) {
  const { protectedCall } = useAuth()
  const today = businessDate(new Date(), business.timezone)
  const [view, setView] = useState<AgendaView>('day')
  const [cursor, setCursor] = useState(today)
  const [picked, setPicked] = useState<string | null>(null)
  const [professionalId, setProfessionalId] = useState('')
  const location = useLocation()
  const navigate = useNavigate()
  // Vindo da prospecção ("Converter e agendar"): abre o editor com a cliente já escolhida.
  // Vindo de um aviso: abre o agendamento indicado, no dia dele.
  const handoff = location.state as { client?: { id: string; name: string }; appointment?: { id: string; start: string } } | null
  const [editor, setEditor] = useState<{ initial?: Appointment; professionalId?: string; start?: string; moved?: boolean; client?: { id: string; name: string } } | undefined>(
    () => handoff?.client && typeof handoff.client.id === 'string' && typeof handoff.client.name === 'string' ? { client: handoff.client } : undefined)
  const [opening, setOpening] = useState(() => handoff?.appointment && isID(handoff.appointment.id) ? handoff.appointment.id : '')
  useEffect(() => {
    if (handoff?.appointment && isInstant(handoff.appointment.start)) {
      setCursor(businessDate(new Date(handoff.appointment.start), business.timezone)); setView('day')
      if (isID(handoff.appointment.id)) setOpening(handoff.appointment.id)
    }
    // Consome o estado da navegação: recarregar ou voltar à agenda não reabre o editor.
    if (handoff?.client || handoff?.appointment) void navigate(location.pathname, { replace: true, state: null })
  }, [handoff, location.pathname, navigate, business.timezone])
  useEffect(() => {
    if (!opening) return
    const controller = new AbortController()
    void protectedCall(() => getAppointment(business.id, opening, controller.signal))
      .then(found => { if (!controller.signal.aborted) setEditor({ initial: found }) }, () => {})
      .finally(() => { if (!controller.signal.aborted) setOpening('') })
    return () => controller.abort()
    // protectedCall muda a cada renderização; o pedido depende só do agendamento.
  }, [opening, business.id])
  const context = { sessionKey: session.id, businessId: business.id }
  const manages = business.roles.includes('owner')
  const queryDate = view === 'day' ? cursor : periodStart(view, cursor)
  const selected = view === 'day' ? cursor : picked && samePeriod(view, cursor, picked) ? picked : fallbackDay(view, cursor, today)
  const periodKey = view === 'month' ? cursor.slice(0, 7) : queryDate
  const professionals = useInfiniteQuery({
    queryKey: businessQueryKey(context, 'agenda', 'professionals'),
    queryFn: ({ pageParam, signal }) => protectedCall(() => listCatalog('professionals', business.id, pageParam, signal)),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: page => page.next_cursor,
  })
  const agenda = useInfiniteQuery({
    queryKey: businessQueryKey(context, 'agenda', view, periodKey, professionalId),
    queryFn: ({ pageParam, signal }) => protectedCall(() => listAgenda(business.id, queryDate, professionalId, pageParam, signal, view)),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: page => page.next_cursor,
    enabled: Boolean(cursor),
  })
  const items = agenda.data?.pages.flatMap(page => page.items) ?? []
  const roster = (professionals.data?.pages.flatMap(page => page.items) ?? []).sort((a, b) => a.name.localeCompare(b.name, 'pt-BR'))
  const focused = roster.find(item => item.id === professionalId)
  const error = agenda.error ?? professionals.error
  // Dona e organizadora veem uma coluna por profissional (mesmo com uma só profissional);
  // o nome da conta logada nunca vira título de coluna.
  const active = roster.filter(item => item.active)
  const sideBySide = !professionalId && (active.length > 0 || items.length > 0)
  const noTeam = !professionalId && professionals.isSuccess && !professionals.hasNextPage && active.length === 0
  const scope = professionalId
    ? (focused?.name ?? 'profissional selecionada')
    : sideBySide ? 'equipe de hoje' : business.name
  const columns = columnsFor(sideBySide, roster, items, scope, cursor)
  const week = isDate(cursor) ? weekDays(cursor) : []
  const weekBoard = weekColumns(week, items, business.timezone)
  const bounds = gridBounds(view === 'week' ? items : columns.flatMap(column => column.items), view === 'week' ? week : [cursor], business.timezone)
  const hours = bounds.end - bounds.start
  const timezone = agenda.data?.pages[0]?.timezone ?? business.timezone
  const team = view === 'day' ? 'Equipe de hoje' : view === 'week' ? 'Equipe da semana' : 'Equipe do mês'
  const previousLabel = view === 'day' ? 'Dia anterior' : view === 'week' ? 'Semana anterior' : 'Mês anterior'
  const nextLabel = view === 'day' ? 'Próximo dia' : view === 'week' ? 'Próxima semana' : 'Próximo mês'
  const excluded = Boolean(professionalId) && professionals.isSuccess && !focused && items.length === 0
  const move = (delta: number) => { setPicked(null); setCursor(current => stepCursor(current, view, delta)) }
  const slotInstant = (date: string, minute: number) =>
    zonedInstant(`${date}T${String(Math.floor(minute / 60)).padStart(2, '0')}:${String(minute % 60).padStart(2, '0')}`, business.timezone)
  // Clicar num horário vazio abre o editor já com profissional, data e horário.
  const openSlot = (professional: string, date: string, minute: number) => {
    const start = slotInstant(date, minute)
    if (!start) return
    setEditor({ start, ...(professional ? { professionalId: professional } : {}) })
  }
  // Arrastar não salva sozinho: abre a edição com o novo horário para revisão e confirmação.
  const moveTo = (item: Appointment, professional: string, date: string, minute: number) => {
    const start = slotInstant(date, minute)
    if (!start || (start === businessInstant(item.start, business.timezone) && professional === item.professional_id)) return
    setEditor({ initial: item, start, professionalId: professional, moved: true })
  }
  return <section className="page-section agenda-page" aria-label="Agenda">
    {manages && <SetupGuide business={business} session={session} />}
    <div className="view-toolbar">
      <div className="view-toolbar-title">
        <h2>Agenda</h2>
        <p className="agenda-scope">
          {isDate(cursor) && <strong>{periodLabel(view, cursor)}</strong>}
          {!noTeam && <span>{professionalId ? <>Agenda de <strong>{scope}</strong></> : sideBySide ? team : <>Agenda de <strong>{scope}</strong></>}</span>}
          <span>Fuso horário: <strong>{timezone}</strong></span>
        </p>
      </div>
      <div className="view-toolbar-controls">
        <div className="agenda-period">
          <button type="button" aria-label={previousLabel} onClick={() => move(-1)}><Icon name="chevronLeft" /></button>
          {view === 'day' && <InputField label="Data da agenda" type="date" required value={cursor} onChange={event => { setPicked(null); setCursor(event.target.value) }} />}
          {view === 'week' && isDate(cursor) && <p className="agenda-period-readout">{periodLabel('week', cursor)}</p>}
          {view === 'month' && <SelectField label="Mês da agenda" value={isDate(cursor) ? String(Number(cursor.slice(5, 7))) : ''} onChange={event => {
            const month = Number(event.target.value)
            if (!isDate(cursor) || month < 1 || month > 12) return
            setPicked(null)
            setCursor(`${cursor.slice(0, 4)}-${String(month).padStart(2, '0')}-01`)
          }}>{MONTHS.map((name, index) => <option key={name} value={index + 1}>{name}</option>)}</SelectField>}
          <button type="button" aria-label={nextLabel} onClick={() => move(1)}><Icon name="chevronRight" /></button>
        </div>
        <SelectField label="Vista" value={view} onChange={event => {
          const next = event.target.value
          if (next === 'day' || next === 'week' || next === 'month') { setPicked(null); setView(next) }
        }}>
          <option value="day">Dia</option>
          <option value="week">Semana</option>
          <option value="month">Mês</option>
        </SelectField>
        <div className="agenda-filter">
        <SelectField label="Filtrar profissional" value={professionalId} onChange={event => setProfessionalId(event.target.value)}>
          <option value="">Todas as profissionais</option>
          {roster.map(item =>
            <option key={item.id} value={item.id}>{item.name}{item.active ? '' : ' (inativa)'}</option>)}
        </SelectField>
        </div>
        {professionals.hasNextPage && <button type="button" disabled={professionals.isFetchingNextPage} onClick={() => { void professionals.fetchNextPage() }}>Mais profissionais</button>}
        <button type="button" className="primary-button" disabled={editor !== undefined} onClick={() => setEditor({})}><Icon name="plus" />Novo agendamento</button>
      </div>
    </div>
    <div className="agenda-legend" aria-hidden="true">
      {Object.entries(statusLabels).map(([state, label]) => <span key={state} data-status={state} data-label={label} />)}
    </div>
    {editor && <div className="editor-drawer">
      <div className="editor-backdrop" aria-hidden="true" />
      <AppointmentEditor key={`${editor.initial?.id ?? 'new'}:${editor.start ?? ''}:${editor.professionalId ?? ''}`} business={business} session={session}
        initialClient={editor.client}
        {...(editor.initial ? { initial: editor.initial } : {})} initialDate={isDate(selected) ? selected : cursor}
        initialProfessionalId={editor.professionalId} initialStart={editor.start} moved={editor.moved} onClose={() => setEditor(undefined)} />
    </div>}
    {error && <ErrorState {...(error instanceof ApiError && error.requestId ? { requestId: error.requestId } : {})}
      onRetry={() => { void agenda.refetch(); void professionals.refetch() }}><p>{errorMessage(error)}</p></ErrorState>}
    {agenda.isPending && cursor && <PendingState label="Carregando agenda…" />}
    {!cursor && <p role="status">Selecione uma data para consultar a agenda.</p>}
    {excluded && agenda.isSuccess && <EmptyState title="Nenhum agendamento nesta data"><p>Não há agendamentos para a data e o filtro selecionados.</p></EmptyState>}
    {noTeam && agenda.isSuccess && items.length === 0 && <EmptyState title="Nenhuma profissional cadastrada">
      {manages
        ? <><p>Cadastre quem atende no negócio para começar a montar a agenda.</p><Link to={`/businesses/${business.id}/team`}>Cadastrar a equipe</Link></>
        : <p>A responsável pelo negócio ainda não cadastrou a equipe. Assim que houver profissionais, a agenda aparece aqui.</p>}
    </EmptyState>}
    {view === 'day' && agenda.isSuccess && isDate(cursor) && !excluded && !(noTeam && items.length === 0) && <DayGrid columns={columns} timezone={business.timezone} bounds={bounds} hours={hours}
      locked={editor !== undefined} onOpen={item => setEditor({ initial: item })}
      onSlot={(column, minute) => openSlot(sideBySide ? column.id : professionalId, column.date, minute)}
      onMove={(item, column, minute) => moveTo(item, sideBySide ? column.id : item.professional_id, column.date, minute)} />}
    {view === 'week' && agenda.isSuccess && isDate(queryDate) && !excluded && !(noTeam && items.length === 0) && <DayGrid columns={weekBoard} timezone={business.timezone} bounds={bounds} hours={hours}
      locked={editor !== undefined} onOpen={item => setEditor({ initial: item })} week
      onSlot={(column, minute) => openSlot(professionalId, column.date, minute)}
      onMove={(item, column, minute) => moveTo(item, item.professional_id, column.date, minute)} />}
    {view === 'month' && agenda.isSuccess && isDate(queryDate) && !excluded && !(noTeam && items.length === 0) && <MonthGrid cursor={queryDate} timezone={business.timezone} items={items} selected={selected} today={today}
      locked={editor !== undefined} onSelect={day => { setPicked(null); setCursor(day); setView('day') }} onOpen={item => setEditor({ initial: item })} />}
    {view === 'day' && agenda.hasNextPage && <button type="button" disabled={agenda.isFetchingNextPage} onClick={() => { void agenda.fetchNextPage() }}>Mais agendamentos</button>}
  </section>
}

function columnsFor(sideBySide: boolean, roster: Professional[], items: Appointment[], scope: string, date: string) {
  if (!sideBySide) return [{ id: 'day', name: scope, items, date }]
  const columns = new Map<string, { id: string; name: string; items: Appointment[]; date: string }>()
  // Profissionais ativas sempre têm coluna; inativas só aparecem quando têm atendimento no dia.
  for (const person of roster) if (person.active) columns.set(person.id, { id: person.id, name: person.name, items: [], date })
  for (const item of items) {
    const column = columns.get(item.professional_id)
    if (column) column.items.push(item)
    else {
      const person = roster.find(entry => entry.id === item.professional_id)
      columns.set(item.professional_id, { id: item.professional_id, name: person && !person.active ? `${person.name} (inativa)` : item.professional_name, items: [item], date })
    }
  }
  return [...columns.values()]
}

function weekColumns(days: string[], items: Appointment[], timezone: string) {
  return days.map(date => {
    const weekday = WEEKDAYS[(new Date(`${date}T12:00:00Z`).getUTCDay() + 6) % 7] ?? 'Seg'
    return {
      id: date,
      date,
      name: `${weekday} ${Number(date.slice(8))}`,
      items: items.filter(item => appointmentDates(item, timezone).includes(date)),
    }
  })
}

function nowOn(date: string, timezone: string, bounds: { start: number; end: number }, hours: number) {
  if (date !== businessDate(new Date(), timezone)) return null
  const local = businessInstant(new Date().toISOString(), timezone)
  const minute = Number(local.slice(11, 13)) * 60 + Number(local.slice(14, 16))
  const start = bounds.start * 60
  const span = hours * 60
  if (!Number.isFinite(minute) || minute < start || minute > start + span) return null
  return { top: ((minute - start) / span) * 100, label: local.slice(11, 16) }
}

function gridBounds(items: Appointment[], dates: string[], timezone: string) {
  let start = 8
  let end = 20
  for (const date of dates) {
    if (!isDate(date)) continue
    for (const item of items) {
      if (!appointmentDates(item, timezone).includes(date)) continue
      const span = spanOn(date, item.start, item.end, timezone)
      start = Math.min(start, Math.floor(span.startMin / 60))
      end = Math.max(end, Math.ceil(span.endMin / 60))
    }
  }
  if (end <= start) end = start + 1
  return { start, end }
}

type GridColumn = { id: string; name: string; items: Appointment[]; date: string }
const SNAP = 15

function DayGrid({ columns, timezone, bounds, hours, locked, onOpen, onSlot, onMove, week = false }: {
  columns: GridColumn[]
  timezone: string
  bounds: { start: number; end: number }
  hours: number
  locked: boolean
  onOpen: (item: Appointment) => void
  onSlot?: (column: GridColumn, minute: number) => void
  onMove?: (item: Appointment, column: GridColumn, minute: number) => void
  week?: boolean
}) {
  const [hover, setHover] = useState<{ column: string; minute: number }>()
  const [drag, setDrag] = useState<{ item: Appointment; grab: number }>()
  const minuteAt = (element: HTMLElement, clientY: number, grab = 0) => {
    const box = element.getBoundingClientRect()
    const ratio = box.height > 0 ? Math.min(Math.max((clientY - box.top) / box.height, 0), 1) : 0
    const raw = bounds.start * 60 + ratio * hours * 60 - grab
    const snapped = Math.round(raw / SNAP) * SNAP
    return Math.min(Math.max(snapped, bounds.start * 60), bounds.end * 60 - SNAP)
  }
  const label = (minute: number) => `${String(Math.floor(minute / 60)).padStart(2, '0')}:${String(minute % 60).padStart(2, '0')}`
  const labels = Array.from({ length: hours }, (_, index) => bounds.start + index)
  const shared = columns.every(column => column.date === columns[0]?.date) ? columns[0]?.date : undefined
  const now = shared ? nowOn(shared, timezone, bounds, hours) : null
  return <div className={`agenda-board${week ? ' is-week' : ''}`}>
    <div className="agenda-board-scroll" style={{ ['--agenda-columns' as string]: columns.length, ['--agenda-hours' as string]: hours }}>
    <div className="agenda-board-head">
      <div />
      {columns.map(column => <h3 key={column.id}>{column.name}</h3>)}
    </div>
    <div className="agenda-board-frame">
    <div className="agenda-board-body">
      <div className="agenda-gutter" aria-hidden="true">
        {labels.map(hour => <span key={hour}>{String(hour).padStart(2, '0')}:00</span>)}
      </div>
      {columns.map(column => {
        const columnNow = shared ? null : nowOn(column.date, timezone, bounds, hours)
        const hovering = hover?.column === column.id ? hover.minute : undefined
        return <div key={column.id} className={`agenda-column${drag ? ' is-dropping' : ''}${!locked && onSlot ? ' is-pickable' : ''}`} role="group" aria-label={column.name}
          onMouseMove={event => {
            if (locked || !onSlot || event.target !== event.currentTarget) { if (hover) setHover(undefined); return }
            const minute = minuteAt(event.currentTarget, event.clientY)
            if (hover?.column !== column.id || hover.minute !== minute) setHover({ column: column.id, minute })
          }}
          onMouseLeave={() => setHover(undefined)}
          onClick={event => {
            if (locked || !onSlot || event.target !== event.currentTarget) return
            onSlot(column, minuteAt(event.currentTarget, event.clientY))
          }}
          onDragOver={event => {
            if (!drag || locked) return
            event.preventDefault()
            event.dataTransfer.dropEffect = 'move'
            const minute = minuteAt(event.currentTarget, event.clientY, drag.grab)
            if (hover?.column !== column.id || hover.minute !== minute) setHover({ column: column.id, minute })
          }}
          onDrop={event => {
            if (!drag || locked || !onMove || !Number.isFinite(event.clientY)) return
            event.preventDefault()
            const minute = minuteAt(event.currentTarget, event.clientY, drag.grab)
            setDrag(undefined); setHover(undefined)
            onMove(drag.item, column, minute)
          }}>
        {hovering !== undefined && <div className={`agenda-slot-hint${drag ? ' is-drag' : ''}`} aria-hidden="true"
          style={{ top: `${((hovering - bounds.start * 60) / (hours * 60)) * 100}%`, height: `${((drag ? drag.item.duration_minutes : 30) / (hours * 60)) * 100}%` }}>
          <span>{label(hovering)}{drag ? '' : ' · novo'}</span></div>}
        {place(column.items, column.date, timezone).map(entry => {
          const top = ((entry.startMin - bounds.start * 60) / (hours * 60)) * 100
          const height = ((entry.endMin - entry.startMin) / (hours * 60)) * 100
          const width = 100 / entry.lanes
          const movable = !locked && Boolean(onMove) && ['scheduled', 'confirmed'].includes(entry.item.status)
          return <button key={entry.item.id} type="button" className="agenda-block" data-status={entry.item.status} disabled={locked}
            draggable={movable}
            onDragStart={event => {
              if (!movable) return
              const box = event.currentTarget.getBoundingClientRect()
              const grab = Math.round(((event.clientY - box.top) / Math.max(box.height, 1)) * entry.item.duration_minutes)
              event.dataTransfer.effectAllowed = 'move'
              event.dataTransfer.setData('text/plain', entry.item.id)
              setDrag({ item: entry.item, grab: Number.isFinite(grab) ? grab : 0 })
            }}
            onDragEnd={() => { setDrag(undefined); setHover(undefined) }}
            style={{
              top: `${top}%`, height: `${height}%`, left: `calc(${entry.lane * width}% + 3px)`,
              width: `calc(${width}% - 6px)`, zIndex: entry.lane + 1,
              ['--tone' as string]: toneFor(entry.item.professional_id),
            }}
            onClick={() => onOpen(entry.item)} aria-label={`Consultar agendamento de ${entry.item.client_name}`}>
            <strong>{entry.item.client_action === 'rescheduled' && entry.item.status === 'scheduled'
              ? <span className="agenda-flag" title="Remarcado pela cliente">Remarcou</span>
              : entry.item.source === 'public' && entry.item.status === 'scheduled' && <span className="agenda-flag" title="Pedido pelo link">Link</span>}
              {entry.item.series_id && <span className="agenda-repeat" title="Horário que se repete" aria-label="Recorrente">↻</span>}{entry.item.client_name}</strong>
            <span className="agenda-block-time">{clock(entry.item.start, timezone)}–{clock(entry.item.end, timezone)}</span>
            <span className="agenda-block-service">{entry.item.service_name}</span>
            <span className="agenda-block-details">
              <span>{formatInstant(entry.item.start, timezone)}</span>
              <span>até {formatInstant(entry.item.end, timezone)} (UTC{businessInstant(entry.item.end, timezone).slice(-6)})</span>
              <span>{entry.item.professional_name}</span>
              <span>{entry.item.service_name} · {entry.item.duration_minutes} min</span>
              <span className="status-badge" data-status={entry.item.status}>{statusLabels[entry.item.status]}</span>
            </span>
          </button>
        })}
        {columnNow && <div className="agenda-now agenda-now-column" style={{ top: `${columnNow.top}%` }} aria-hidden="true"><span>{columnNow.label}</span></div>}
      </div>
      })}
    </div>
    {now && <div className="agenda-now" style={{ top: `${now.top}%` }} aria-hidden="true"><span>{now.label}</span></div>}
    </div>
    </div>
  </div>
}

function MonthGrid({ cursor, timezone, items, selected, today, locked, onSelect, onOpen }: {
  cursor: string
  timezone: string
  items: Appointment[]
  selected: string
  today: string
  locked: boolean
  onSelect: (day: string) => void
  onOpen: (item: Appointment) => void
}) {
  const byDay = new Map<string, Appointment[]>()
  const month = cursor.slice(0, 7)
  for (const item of items) {
    for (const date of appointmentDates(item, timezone)) {
      if (!date.startsWith(month)) continue
      byDay.set(date, [...(byDay.get(date) ?? []), item])
    }
  }
  return <div className="agenda-month" role="grid" aria-label={periodLabel('month', cursor)}>
    <div className="agenda-month-grid">
      {WEEKDAYS.map(label => <div key={label} className="agenda-weekday" role="columnheader">{label}</div>)}
      {monthCells(cursor).map(cell => {
        const dayNumber = Number(cell.date.slice(8))
        if (!cell.inMonth) return <div key={cell.date} className="agenda-day is-outside" role="gridcell"><span className="agenda-outside-day">{dayNumber}</span></div>
        const dayItems = byDay.get(cell.date) ?? []
        const shown = dayItems.slice(0, 2)
        const extra = dayItems.length - shown.length
        const countLabel = dayItems.length === 1 ? '1 agendamento' : `${dayItems.length} agendamentos`
        return <div key={cell.date} role="gridcell" className={`agenda-day${cell.date === selected ? ' is-selected' : ''}${cell.date === today ? ' is-today' : ''}`}>
          <button type="button" className="agenda-day-pick" aria-pressed={cell.date === selected} aria-label={`${longDate(cell.date)}, ${countLabel}`} onClick={() => onSelect(cell.date)}>{dayNumber}</button>
          {shown.map(item => <button key={item.id} type="button" className="agenda-chip" data-status={item.status} disabled={locked}
            style={{ ['--tone' as string]: toneFor(item.professional_id) }}
            onClick={() => onOpen(item)} aria-label={`Consultar agendamento de ${item.client_name}`}><span>{item.client_name}</span></button>)}
          {extra > 0 && <span className="agenda-more">+{extra}</span>}
        </div>
      })}
    </div>
  </div>
}

