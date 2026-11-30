import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import { listCatalog, type CatalogKind } from '../api/catalog'
import {
  createClosure, deleteBlock, deleteClosure, formatInstant, getAvailability, getBlock, getWeek, isDate, listBlocks, listClosures,
  localInput, minuteText, parseMinute, saveBlock, saveWeek, validWeek, zonedInstant,
  type Block, type Closure, type WeeklyAvailability, type WorkingInterval,
} from '../api/availability'
import { isInstant } from '../api/contracts'
import { ApiError } from '../api/client'
import type { Business, Session } from '../api/identity'
import { errorMessage, useAuth } from '../auth'
import { EmptyState, ErrorState, PendingState, Toast } from '../components/feedback'
import { DateTimeField, Form, InputField, SelectField, SubmitButton } from '../components/form'
import { businessQueryKey, discardUnobserved } from '../query'
import { Icon } from '../components/Icon'
import { PageHeader } from '../components/PageHeader'

interface Context { business: Business; session: Session }
interface ProfessionalContext extends Context { professionalId: string }
const days = ['Domingo', 'Segunda-feira', 'Terça-feira', 'Quarta-feira', 'Quinta-feira', 'Sexta-feira', 'Sábado']
function key({ business, session }: Context, ...parts: unknown[]) {
  return businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'availability', ...parts)
}
function Failure({ error, business, retry }: { error: unknown; business: Business; retry?: () => void }) {
  const api = error instanceof ApiError ? error : undefined
  return <ErrorState focus {...(api?.requestId ? { requestId: api.requestId } : {})} {...(retry ? { onRetry: retry } : {})}>
    <p>{api?.problem?.code === 'availability_conflict'
      ? 'A alteração foi rejeitada: estas reservas precisam continuar disponíveis. Nenhuma mudança foi salva.'
      : api?.status === 422 || api?.status === 400
        ? 'Confira os campos informados. Seus dados foram mantidos e nenhuma alteração foi confirmada.'
        : errorMessage(error)}</p>
    {api?.problem?.field_errors && <ul aria-label="Campos com erro">{Object.entries(api.problem.field_errors).map(([field, message]) =>
      <li key={field}><strong>{field}</strong>: {message}</li>)}</ul>}
    {api?.problem?.conflicts?.length ? <ul aria-label="Reservas em conflito">{api.problem.conflicts.map(conflict =>
      <li key={conflict.id}>Reserva <code>{conflict.id}</code>: {formatInstant(conflict.start, business.timezone)} até {formatInstant(conflict.end, business.timezone)} ({business.timezone})</li>)}</ul> : null}
  </ErrorState>
}

function useCommand(context: ProfessionalContext) {
  const { protectedCall } = useAuth()
  const client = useQueryClient()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const [stale, setStale] = useState(false)
  const [status, setStatus] = useState('')
  const controller = useRef<AbortController | null>(null)
  const mounted = useRef(true)
  const busy = useRef(false)
  useEffect(() => {
    mounted.current = true
    return () => { mounted.current = false; controller.current?.abort() }
  }, [])
  async function run<T>(operation: (signal: AbortSignal) => Promise<T>, success: (value: T) => void, message: string, review = false) {
    if (busy.current || (stale && !review)) return
    busy.current = true
    const request = new AbortController()
    controller.current = request
    setPending(true); setError(undefined); setStatus('')
    try {
      const value = await protectedCall(() => operation(request.signal))
      if (!mounted.current || request.signal.aborted) return
      success(value); setStale(false); setStatus(message)
      if (!review) await Promise.all([
        client.invalidateQueries({ queryKey: key(context, context.professionalId) }),
        client.invalidateQueries({ queryKey: businessQueryKey({ sessionKey: context.session.id, businessId: context.business.id }, 'catalog', 'professionals') }),
      ])
    } catch (failure) {
      if (!mounted.current || request.signal.aborted) return
      setError(failure)
      if (failure instanceof ApiError) {
        if (failure.kind !== 'http' || failure.status === 412 ||
          (failure.status === 409 && failure.problem?.code !== 'availability_conflict')) setStale(true)
        if (failure.status === 403) await client.invalidateQueries({
          queryKey: businessQueryKey({ sessionKey: context.session.id, businessId: '@selection' }, 'businesses'),
        })
      }
    } finally {
      busy.current = false
      if (mounted.current && !request.signal.aborted) setPending(false)
    }
  }
  return { run, pending, error, stale, status, clear() { setError(undefined); setStale(false); setStatus('') } }
}
function CommandFeedback({ command, context, review }: { command: ReturnType<typeof useCommand>; context: Context; review: () => void }) {
  return <>
    {command.error !== undefined && <Failure error={command.error} business={context.business} />}
    {command.stale && <div className="notice">
      <p>Os dados podem ter mudado ou o resultado não pôde ser confirmado. A operação não será repetida automaticamente. Consulte o estado salvo e revise antes de tentar novamente.</p>
      <button type="button" disabled={command.pending} onClick={review}>Atualizar para revisão</button>
    </div>}
    {command.status && <Toast message={command.status} tone={/com sucesso\.$/.test(command.status) ? 'success' : 'info'} />}
  </>
}
function useOptions(context: Context, kind: CatalogKind) {
  const { protectedCall } = useAuth()
  return useInfiniteQuery({
    queryKey: businessQueryKey({ sessionKey: context.session.id, businessId: context.business.id }, 'catalog', kind),
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => protectedCall(() => listCatalog(kind, context.business.id, pageParam, signal)),
    getNextPageParam: (last, _pages, _param, params) => last.next_cursor && !params.includes(last.next_cursor) ? last.next_cursor : undefined,
    retry: false,
  })
}
function OptionsFeedback({ query, context, noun }: { query: ReturnType<typeof useOptions>; context: Context; noun: string }) {
  return <>
    {query.isPending && <PendingState label={`Consultando ${noun}…`} />}
    {query.isError && <Failure error={query.error} business={context.business} retry={() => { void query.refetch() }} />}
    {query.hasNextPage && <button type="button" className="secondary-button" disabled={query.isFetchingNextPage} onClick={() => { void query.fetchNextPage() }}>
      {query.isFetchingNextPage ? 'Carregando…' : `Carregar mais ${noun}`}
    </button>}
  </>
}
export function Availability(context: Context) {
  const professionals = useOptions(context, 'professionals')
  const [professionalId, setProfessionalId] = useState('')
  const options = professionals.data?.pages.flatMap(page => page.items).filter(item => item.active).sort((a, b) => a.name.localeCompare(b.name, 'pt-BR')) ?? []
  return <section className="availability page-section" aria-label="Disponibilidade">
    <PageHeader title="Disponibilidade"
      description={<>Organize a semana e as exceções de cada profissional. Horários no fuso <strong>{context.business.timezone}</strong>.</>} />
    <SelectField label="Profissional" value={professionalId} onChange={event => setProfessionalId(event.target.value)}>
      <option value="">Selecione uma profissional</option>
      {options.map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
    </SelectField>
    <OptionsFeedback query={professionals} context={context} noun="profissionais" />
    {professionals.isSuccess && !options.length && <EmptyState title="Nenhuma profissional ativa"><p>Cadastre ou reative uma profissional na Equipe.</p></EmptyState>}
    {professionalId && options.some(item => item.id === professionalId) && <ProfessionalAvailability key={professionalId} {...context} professionalId={professionalId} />}
    <BusinessClosures {...context} />
  </section>
}
function ProfessionalAvailability(context: ProfessionalContext) {
  const { protectedCall } = useAuth()
  const client = useQueryClient()
  // Ao trocar de profissional, libera o que era da anterior (sem quebrar a remontagem do modo de desenvolvimento).
  useEffect(() => () => discardUnobserved(client, key(context, context.professionalId)),
    [client, context.business.id, context.session.id, context.professionalId])
  const week = useQuery({
    queryKey: key(context, context.professionalId, 'week'),
    queryFn: ({ signal }) => protectedCall(() => getWeek(context.business.id, context.professionalId, signal)),
    retry: false,
  })
  return <div className="availability-sections">
    {week.isPending && <PendingState label="Consultando semana de trabalho…" />}
    {week.isError && <Failure error={week.error} business={context.business} retry={() => { void week.refetch() }} />}
    {week.data && <WeekEditor context={context} initial={week.data} />}
    <Blocks context={context} />
    <AvailabilityPreview context={context} />
  </div>
}
interface Row { weekday: number; start: string; end: string; id: number }
function WeekEditor({ context, initial }: { context: ProfessionalContext; initial: WeeklyAvailability }) {
  const [saved, setSaved] = useState(initial)
  const sequence = useRef(initial.intervals.length)
  const [rows, setRows] = useState<Row[]>(() => initial.intervals.map((item, id) => ({
    id, weekday: item.weekday, start: minuteText(item.start_minute), end: minuteText(item.end_minute),
  })))
  const [validation, setValidation] = useState(false)
  const command = useCommand(context)
  const intervals = rows.map(row => ({ weekday: row.weekday, start_minute: parseMinute(row.start), end_minute: parseMinute(row.end, true) }))
  const valid = validWeek(intervals)
  // Intervalos válidos que se cruzam com outro do mesmo dia (adjacentes não contam).
  const spans = rows.map(row => ({ row, start: parseMinute(row.start), end: parseMinute(row.end, true) }))
  const proper = (span: { start: number; end: number }) => Number.isFinite(span.start) && Number.isFinite(span.end) && span.end > span.start
  const overlapping = new Set(spans.filter(a => proper(a) && spans.some(b => b !== a && b.row.weekday === a.row.weekday && proper(b) &&
    b.start < a.end && b.end > a.start)).map(span => span.row.id))
  const problemDays = days.filter((_, weekday) => spans.some(span => span.row.weekday === weekday && (!proper(span) || overlapping.has(span.row.id))))
  // Leva ao primeiro campo com problema, e não só ao aviso no fim da página.
  const focusProblem = () => (document.querySelector('.availability-card [aria-invalid="true"]') as HTMLElement | null ?? document.getElementById('week-validation'))?.focus()
  useEffect(() => {
    if (validation && !valid) focusProblem()
  }, [validation, valid])
  /** Novo intervalo: depois do último do dia, com 1h de pausa, para não nascer sobreposto. */
  const nextInterval = (weekday: number) => {
    const ends = rows.filter(row => row.weekday === weekday).map(row => parseMinute(row.end, true)).filter(Number.isFinite)
    if (!ends.length) return { start: '09:00', end: '18:00' }
    const last = Math.max(...ends)
    const start = last + 60 <= 23 * 60 ? last + 60 : last
    if (start >= 1440) return { start: '', end: '' }
    const end = Math.min(Math.max(start + 60, 18 * 60), 1440)
    return { start: minuteText(start), end: end === 1440 ? '24:00' : minuteText(end) }
  }
  const update = (id: number, patch: Partial<Row>) => setRows(current => current.map(row => row.id === id ? { ...row, ...patch } : row))
  // Copiar o expediente de um dia para outros, em vez de redigitar a semana inteira.
  const [copying, setCopying] = useState<number | null>(null)
  const [targets, setTargets] = useState<number[]>([])
  const startCopy = (weekday: number) => { setCopying(weekday); setTargets([]) }
  const applyCopy = () => {
    if (copying === null || !targets.length) return
    setRows(current => {
      const source = current.filter(row => row.weekday === copying)
      const kept = current.filter(row => !targets.includes(row.weekday))
      const copies = targets.flatMap(weekday => source.map(row => ({ ...row, weekday, id: sequence.current++ })))
      return [...kept, ...copies]
    })
    setCopying(null)
  }
  return <section className="availability-card" aria-label="Semana de trabalho">
    <h3>Semana de trabalho</h3>
    <p>Use HH:MM; o fim aceita 24:00. Para atravessar a meia-noite, divida em dois dias. Intervalos adjacentes são permitidos, sobrepostos não.</p>
    <Form aria-label="Editar semana" legend="Intervalos semanais" pending={command.pending} noValidate onSubmit={() => {
      setValidation(true)
      if (!valid) { focusProblem(); return }
      void command.run(signal => saveWeek(context.business.id, context.professionalId, saved.version, intervals, context.session.csrf_token, signal),
        setSaved, 'Semana salva com sucesso.')
    }}>
      {days.map((day, weekday) => <div className="weekday" key={day}>
        <h4>{day}</h4>
        {!rows.some(row => row.weekday === weekday) && <p className="field-hint">Sem expediente</p>}
        {rows.filter(row => row.weekday === weekday).map((row, index) => {
          const interval = { weekday, start_minute: parseMinute(row.start), end_minute: parseMinute(row.end, true) }
          const invalidStart = !Number.isFinite(interval.start_minute)
          const invalidEnd = !Number.isFinite(interval.end_minute) || interval.end_minute <= interval.start_minute
          const overlaps = !invalidStart && !invalidEnd && overlapping.has(row.id)
          return <div className="weekly-row" key={row.id}>
            <InputField label={`Início ${day} ${index + 1}`} type="text" placeholder="09:00" inputMode="text" maxLength={5} value={row.start}
              error={validation && invalidStart ? 'Use HH:MM entre 00:00 e 23:59.' : validation && overlaps ? 'Este intervalo se sobrepõe a outro do mesmo dia.' : undefined}
              onChange={event => update(row.id, { start: event.target.value })} />
            <InputField label={`Fim ${day} ${index + 1}`} type="text" placeholder="18:00" inputMode="text" maxLength={5} value={row.end}
              error={validation && invalidEnd ? 'Informe um fim após o início, até 24:00.' : undefined} onChange={event => update(row.id, { end: event.target.value })} />
            <button type="button" className="secondary-button" onClick={() => setRows(current => current.filter(item => item.id !== row.id))}>Remover {day} {index + 1}</button>
          </div>
        })}
        <div className="weekday-actions">
          <button type="button" className="secondary-button" onClick={() => setRows(current => [...current, {
            id: sequence.current++, weekday, ...nextInterval(weekday),
          }])}>Adicionar intervalo {day}</button>
          {rows.some(row => row.weekday === weekday) && copying !== weekday &&
            <button type="button" className="secondary-button" onClick={() => startCopy(weekday)}><Icon name="copy" />Copiar {day} para…</button>}
        </div>
        {copying === weekday && <fieldset className="weekday-copy">
          <legend>Copiar os horários de {day} para</legend>
          <div className="weekday-copy-presets">
            <button type="button" className="secondary-button" onClick={() => setTargets([1, 2, 3, 4, 5].filter(item => item !== weekday))}>Segunda a sexta</button>
            <button type="button" className="secondary-button" onClick={() => setTargets([1, 2, 3, 4, 5, 6].filter(item => item !== weekday))}>Segunda a sábado</button>
            <button type="button" className="secondary-button" onClick={() => setTargets([0, 1, 2, 3, 4, 5, 6].filter(item => item !== weekday))}>Todos os dias</button>
          </div>
          <div className="weekday-copy-days">{days.map((other, index) => index === weekday ? null :
            <label key={other}><input type="checkbox" checked={targets.includes(index)}
              onChange={event => setTargets(current => event.target.checked ? [...current, index] : current.filter(item => item !== index))} />{other}</label>)}</div>
          <p className="field-hint">Os horários atuais dos dias marcados serão substituídos. Nada é salvo até você clicar em “Salvar semana”.</p>
          <div className="form-actions">
            <button type="button" className="primary-button" disabled={!targets.length} onClick={applyCopy}>Aplicar cópia</button>
            <button type="button" className="secondary-button" onClick={() => setCopying(null)}>Cancelar cópia</button>
          </div>
        </fieldset>}
      </div>)}
      {validation && !valid && <p id="week-validation" role="alert" tabIndex={-1} className="field-error">Revise os horários{problemDays.length ? ` de ${problemDays.join(', ')}` : ''}: fim após início e sem sobreposição no mesmo dia.</p>}
      {!rows.length && <p className="notice">Ao salvar a lista vazia, todo o expediente semanal será removido. Bloqueios independentes serão preservados.</p>}
      <SubmitButton pending={command.pending} disabled={command.stale}>Salvar semana</SubmitButton>
    </Form>
    <CommandFeedback context={context} command={command} review={() => {
      void command.run(signal => getWeek(context.business.id, context.professionalId, signal), setSaved,
        'Semana atualizada para revisão. Seu rascunho foi preservado; compare com a semana salva abaixo e confirme novamente.', true)
    }} />
    <details><summary>Ver semana salva</summary><SavedWeek intervals={saved.intervals} timezone={saved.timezone} /></details>
  </section>
}
function SavedWeek({ intervals, timezone }: { intervals: WorkingInterval[]; timezone: string }) {
  return <><p>Fuso: {timezone}</p>{intervals.length ? <ul>{intervals.map((item, index) =>
    <li key={index}>{days[item.weekday]}: {minuteText(item.start_minute)} até {minuteText(item.end_minute)}</li>)}</ul> : <p>Nenhum expediente salvo.</p>}</>
}
function Blocks({ context }: { context: ProfessionalContext }) {
  const { protectedCall } = useAuth()
  const [editing, setEditing] = useState<Block>()
  const [start, setStart] = useState('')
  const [end, setEnd] = useState('')
  const [validation, setValidation] = useState(false)
  const [removing, setRemoving] = useState<Block>()
  const [reviewed, setReviewed] = useState<Block>()
  const command = useCommand(context)
  const dialog = useRef<HTMLDialogElement>(null)
  const trigger = useRef<HTMLElement | null>(null)
  const blocks = useInfiniteQuery({
    queryKey: key(context, context.professionalId, 'blocks'), initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => protectedCall(() => listBlocks(context.business.id, context.professionalId, pageParam, signal)),
    getNextPageParam: (last, _pages, _param, params) => last.next_cursor && !params.includes(last.next_cursor) ? last.next_cursor : undefined,
    retry: false,
  })
  useEffect(() => {
    if (!removing) return
    trigger.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
    dialog.current?.showModal()
    return () => { if (trigger.current?.isConnected) trigger.current.focus() }
  }, [removing])
  const validStart = isInstant(start)
  const validEnd = isInstant(end) && (!validStart || Date.parse(end) > Date.parse(start))
  const reset = () => { setEditing(undefined); setStart(''); setEnd(''); setValidation(false); setReviewed(undefined) }
  const begin = (item: Block) => {
    if (command.pending) return
    command.clear(); setEditing(item); setStart(item.start); setEnd(item.end); setValidation(false); setReviewed(undefined)
    document.getElementById('block-start')?.focus()
  }
  const review = () => {
    const target = removing ?? editing
    if (target) {
      void command.run(signal => getBlock(context.business.id, context.professionalId, target.id, signal), current => {
        setReviewed(current)
        if (editing && !removing) setEditing(current)
        if (removing) setRemoving(current)
      }, 'Bloqueio atualizado para revisão. Compare o estado salvo com seu rascunho antes de confirmar novamente.', true)
    } else {
      void command.run(async () => {
        const result = await blocks.refetch()
        if (!result.isSuccess) throw result.error
      }, () => {}, 'Lista atualizada para revisão. Confira se o bloqueio já foi criado antes de tentar novamente.', true)
    }
  }
  return <section className="availability-card" aria-label="Bloqueios por data">
    <h3>Bloqueios por data</h3>
    <p>Folgas, compromissos e outras pausas fora da semana padrão. Os horários seguem o relógio do negócio, não o do seu aparelho.</p>
    <Form aria-label={editing ? 'Editar bloqueio' : 'Criar bloqueio'} legend={editing ? 'Editar bloqueio' : 'Novo bloqueio'} pending={command.pending} noValidate onSubmit={() => {
      setValidation(true)
      if (!validStart || !validEnd) { document.getElementById(!validStart ? 'block-start' : 'block-end')?.focus(); return }
      void command.run(signal => saveBlock(context.business.id, context.professionalId, editing, start, end, context.session.csrf_token, signal),
        reset, editing ? 'Bloqueio atualizado com sucesso.' : 'Bloqueio criado com sucesso.')
    }}>
      <DateTimeField id="block-start" label="Início do bloqueio" value={start} timezone={context.business.timezone}
        error={validation && !validStart ? 'Informe a data e a hora de início.' : undefined} onValueChange={setStart} />
      <DateTimeField id="block-end" label="Fim do bloqueio" value={end} timezone={context.business.timezone}
        error={validation && !validEnd ? 'O fim precisa ser depois do início.' : undefined} onValueChange={setEnd} />
      {validStart && validEnd && <p className="field-hint">Bloqueia de {formatInstant(start, context.business.timezone)} até {formatInstant(end, context.business.timezone)}.</p>}
      <div className="form-actions"><SubmitButton pending={command.pending} disabled={command.stale || Boolean(removing)}>{editing ? 'Salvar bloqueio' : 'Criar bloqueio'}</SubmitButton>
        <button type="button" className="secondary-button" onClick={() => { reset(); setRemoving(undefined); command.clear() }}>Cancelar edição do bloqueio</button></div>
    </Form>
    <CommandFeedback context={context} command={command} review={review} />
    {reviewed && <div className="notice"><p>Como está salvo agora: {formatInstant(reviewed.start, context.business.timezone)} até {formatInstant(reviewed.end, context.business.timezone)}</p></div>}
    {blocks.isPending && <PendingState label="Consultando bloqueios…" />}
    {blocks.isError && <Failure error={blocks.error} business={context.business} retry={() => { void blocks.refetch() }} />}
    {blocks.isSuccess && !blocks.data.pages.some(page => page.items.length) && <EmptyState title="Nenhum bloqueio cadastrado"><p>Esta profissional não tem folgas ou pausas extras marcadas.</p></EmptyState>}
    <ul className="block-list">{blocks.data?.pages.flatMap(page => page.items).map(item =>
      <li key={item.id}><p>{formatInstant(item.start, context.business.timezone)} até {formatInstant(item.end, context.business.timezone)}</p>
        <div className="form-actions"><button type="button" className="secondary-button" aria-label={`Editar bloqueio ${item.id}`} disabled={command.pending || command.stale} onClick={() => begin(item)}>Editar</button>
          <button type="button" className="secondary-button" disabled={command.pending || command.stale} onClick={() => {
            command.clear(); setRemoving(item); setReviewed(undefined)
          }} aria-label={`Remover bloqueio ${item.id}`}>Remover</button></div>
      </li>)}</ul>
    {blocks.hasNextPage && <button type="button" disabled={blocks.isFetchingNextPage} onClick={() => { void blocks.fetchNextPage() }}>
      {blocks.isFetchingNextPage ? 'Carregando…' : 'Carregar mais bloqueios'}</button>}
    {removing && <dialog ref={dialog} aria-labelledby="remove-block-title" onCancel={event => { if (command.pending) event.preventDefault(); else setRemoving(undefined) }}>
      <h3 id="remove-block-title">Remover este bloqueio?</h3>
      <p>{formatInstant(removing.start, context.business.timezone)} até {formatInstant(removing.end, context.business.timezone)}</p>
      <p>Reservas e outros bloqueios serão preservados.</p>
      <div className="form-actions"><button type="button" autoFocus disabled={command.pending || command.stale} onClick={() => {
        void command.run(signal => deleteBlock(context.business.id, removing, context.session.csrf_token, signal),
          () => { setRemoving(undefined); reset() }, 'Bloqueio removido com sucesso.')
        // Close before presenting an error or review, keeping those controls reachable.
        dialog.current?.close()
      }}>Confirmar remoção</button>
        <button type="button" className="secondary-button" disabled={command.pending} onClick={() => setRemoving(undefined)}>Voltar</button></div>
    </dialog>}
    {removing && !command.pending && <button type="button" className="secondary-button" disabled={command.stale} onClick={() => dialog.current?.showModal()}>Revisar remoção</button>}
  </section>
}
function AvailabilityPreview({ context }: { context: ProfessionalContext }) {
  const { protectedCall } = useAuth()
  const services = useOptions(context, 'services')
  const [date, setDate] = useState('')
  const [serviceId, setServiceId] = useState('')
  const [validation, setValidation] = useState(false)
  const [selection, setSelection] = useState<{ date: string; serviceId: string }>()
  const query = useQuery({
    queryKey: key(context, context.professionalId, 'preview', selection?.date, selection?.serviceId),
    queryFn: ({ signal }) => protectedCall(() => getAvailability(context.business.id, context.professionalId, selection!.serviceId, selection!.date, signal)),
    enabled: Boolean(selection), retry: false,
  })
  const options = services.data?.pages.flatMap(page => page.items).filter(item => item.active).sort((a, b) => a.name.localeCompare(b.name, 'pt-BR')) ?? []
  let result: ReactNode = null
  if (selection) {
    if (query.isPending) result = <PendingState label="Consultando horários disponíveis…" />
    else if (query.isError) result = <Failure error={query.error} business={context.business} retry={() => { void query.refetch() }} />
    else if (query.data) result = <div>
      <h4>Disponibilidade em {selection.date.split('-').reverse().join('/')}</h4>
      <p>Fuso: {query.data.timezone} · duração integral: {query.data.duration_minutes} minutos. Consulta informativa; nenhuma reserva foi feita.</p>
      {query.data.intervals.length ? <ul>{query.data.intervals.map(item => <li key={item.start}>
        Janela livre: {formatInstant(item.start, query.data.timezone)} até {formatInstant(item.end, query.data.timezone)}.
        {' '}Último início possível: {formatInstant(item.latest_start, query.data.timezone)}.
        {' '}UTC: <code>{new Date(item.start).toISOString()}</code> até <code>{new Date(item.latest_start).toISOString()}</code>.
      </li>)}</ul> : <EmptyState title="Nenhum horário disponível"><p>Não há janela que comporte o serviço inteiro nesta data.</p></EmptyState>}
    </div>
  }
  return <section className="availability-card" aria-label="Consultar horários">
    <h3>Consultar horários</h3>
    <Form aria-label="Consultar disponibilidade" legend="Data e serviço" noValidate onSubmit={() => {
      setValidation(true)
      if (!isDate(date) || !serviceId) return
      if (selection?.date === date && selection.serviceId === serviceId) void query.refetch()
      else setSelection({ date, serviceId })
    }}>
      <InputField label="Data da consulta" type="date" value={date} error={validation && !isDate(date) ? 'Selecione uma data válida.' : undefined}
        onChange={event => { setDate(event.target.value); setSelection(undefined) }} />
      <SelectField label="Serviço da consulta" value={serviceId} error={validation && !serviceId ? 'Selecione um serviço ativo.' : undefined}
        onChange={event => { setServiceId(event.target.value); setSelection(undefined) }}>
        <option value="">Selecione um serviço</option>{options.map(item => <option key={item.id} value={item.id}>{item.name}{'duration_minutes' in item ? ` · ${item.duration_minutes} min` : ''}</option>)}
      </SelectField>
      <SubmitButton pending={Boolean(selection) && query.isFetching} pendingLabel="Consultando…">Consultar disponibilidade</SubmitButton>
    </Form>
    <OptionsFeedback context={context} query={services} noun="serviços" />
    {services.isSuccess && !options.length && <p>Nenhum serviço ativo. Cadastre um serviço para consultar os horários.</p>}
    {result}
  </section>
}

const dayFormatter = (timezone: string) => new Intl.DateTimeFormat('pt-BR', { weekday: 'short', day: '2-digit', month: '2-digit', year: 'numeric', timeZone: timezone })
function nextDay(date: string) {
  return new Date(Date.parse(`${date}T12:00:00Z`) + 86_400_000).toISOString().slice(0, 10)
}
/** Período de dias inteiros, do primeiro ao último dia (incluído), no relógio do negócio. */
function closurePeriod(closure: Closure, timezone: string) {
  const first = dayFormatter(timezone).format(new Date(closure.start))
  const lastInstant = new Date(Date.parse(closure.end) - 1)
  const last = dayFormatter(timezone).format(lastInstant)
  const whole = localInput(closure.start, timezone).endsWith('T00:00') && localInput(closure.end, timezone).endsWith('T00:00')
  if (!whole) return `${formatInstant(closure.start, timezone)} até ${formatInstant(closure.end, timezone)}`
  return first === last ? first : `${first} a ${last}`
}

/** Feriados e folgas do negócio inteiro: ninguém da equipe atende e o link não oferece horários. */
function BusinessClosures(context: Context) {
  const { protectedCall } = useAuth()
  const client = useQueryClient()
  const [from, setFrom] = useState('')
  const [to, setTo] = useState('')
  const [reason, setReason] = useState('')
  const [validation, setValidation] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const [status, setStatus] = useState('')
  const closures = useQuery({
    queryKey: key(context, 'closures'),
    queryFn: ({ signal }) => protectedCall(() => listClosures(context.business.id, signal)),
    retry: false,
  })
  const last = to || from
  const validFrom = isDate(from)
  const validTo = isDate(last) && validFrom && last >= from
  async function run(operation: (signal: AbortSignal) => Promise<unknown>, message: string, after: () => void) {
    if (pending) return
    const controller = new AbortController()
    setPending(true); setError(undefined); setStatus('')
    try {
      await protectedCall(() => operation(controller.signal))
      after(); setStatus(message)
      await Promise.all([
        client.invalidateQueries({ queryKey: key(context, 'closures') }),
        client.invalidateQueries({ queryKey: businessQueryKey({ sessionKey: context.session.id, businessId: context.business.id }, 'agenda') }),
      ])
    } catch (failure) {
      setError(failure)
    } finally {
      setPending(false)
    }
  }
  return <section className="availability-card closures-card" aria-label="Feriados e folgas do negócio">
    <h3>Feriados e folgas do negócio</h3>
    <p>Fecha a agenda de toda a equipe nos dias escolhidos: ninguém pode ser agendado e o link público não mostra horários.</p>
    <Form aria-label="Fechar a agenda" legend="Fechar a agenda" pending={pending} noValidate onSubmit={() => {
      setValidation(true)
      if (!validFrom || !validTo) { document.getElementById(!validFrom ? 'closure-from' : 'closure-to')?.focus(); return }
      const start = zonedInstant(`${from}T00:00`, context.business.timezone)
      const end = zonedInstant(`${nextDay(last)}T00:00`, context.business.timezone)
      void run(signal => createClosure(context.business.id, start, end, reason.trim(), context.session.csrf_token, signal),
        'Agenda fechada com sucesso.', () => { setFrom(''); setTo(''); setReason(''); setValidation(false) })
    }}>
      <div className="form-row">
        <InputField id="closure-from" label="Primeiro dia" type="date" required value={from}
          error={validation && !validFrom ? 'Informe o primeiro dia.' : undefined} onChange={event => setFrom(event.target.value)} />
        <InputField id="closure-to" label="Último dia (opcional)" type="date" value={to} min={from || undefined}
          error={validation && validFrom && !validTo ? 'O último dia não pode ser antes do primeiro.' : undefined} onChange={event => setTo(event.target.value)} />
      </div>
      <InputField label="Motivo" maxLength={120} placeholder="Ex.: Natal, férias coletivas" value={reason} hint="Opcional. Só a equipe vê."
        onChange={event => setReason(event.target.value)} />
      <SubmitButton pending={pending}>Fechar a agenda</SubmitButton>
    </Form>
    {error !== undefined && <Failure error={error} business={context.business} />}
    {error instanceof ApiError && error.problem?.code === 'availability_conflict' && <p className="field-hint">Remarque ou cancele esses atendimentos antes de fechar a agenda nesses dias.</p>}
    {status && <Toast message={status} tone="success" />}
    {closures.isPending && <PendingState label="Consultando feriados e folgas…" />}
    {closures.isError && <Failure error={closures.error} business={context.business} retry={() => { void closures.refetch() }} />}
    {closures.isSuccess && !closures.data.length && <p className="field-hint">Nenhum feriado ou folga marcado daqui para frente.</p>}
    {closures.isSuccess && closures.data.length > 0 && <ul className="block-list closure-list">{closures.data.map(item => <li key={item.id}>
      <p><strong>{closurePeriod(item, context.business.timezone)}</strong>{item.reason ? ` · ${item.reason}` : ''}</p>
      <div className="form-actions"><button type="button" className="secondary-button" disabled={pending}
        aria-label={`Reabrir ${closurePeriod(item, context.business.timezone)}`}
        onClick={() => { void run(signal => deleteClosure(context.business.id, item, context.session.csrf_token, signal), 'Agenda reaberta nesses dias.', () => {}) }}>Reabrir</button></div>
    </li>)}</ul>}
  </section>
}
