import { useEffect, useMemo, useRef, useState } from 'react'
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  appointmentHistory, availableStarts, businessDate, businessInstant, cancelFollowing, clientLink, commandKey, createSeries, getAppointment, listClients,
  recordOutcome, saveAppointment, setDepositPaid, statusLabels, type Appointment, type AppointmentStatus,
} from '../api/agenda'
import { manageUrl } from '../api/booking'
import { getClient, saveClient } from '../api/clients'
import { formatInstant, getAvailability, isDate } from '../api/availability'
import { listCatalog, offers } from '../api/catalog'
import { ApiError } from '../api/client'
import type { Business, Session } from '../api/identity'
import { errorMessage, useAuth } from '../auth'
import { EmptyState, ErrorState, PendingState, Toast } from '../components/feedback'
import { Form, InputField, SelectField, SubmitButton } from '../components/form'
import { businessQueryKey } from '../query'
import { AppointmentMessages } from '../messaging/Messages'
import { Icon } from '../components/Icon'
import { confirmationMessage, dayText, formatMoney, isPhoneInput, publicPhone, whatsappUrl } from '../format'

/** Cadastro rápido de cliente sem sair do agendamento. Não é um <form>: fica dentro do formulário da reserva. */
function QuickClient({ business, session, search, onCreated }: {
  business: Business; session: Session; search: string; onCreated: (client: { id: string; name: string }) => void
}) {
  const { protectedCall } = useAuth()
  const looksLikePhone = /^[\d\s()+.-]{8,}$/.test(search.trim())
  const [open, setOpen] = useState(false)
  const [name, setName] = useState('')
  const [phone, setPhone] = useState('')
  const [checked, setChecked] = useState(false)
  const [pending, setPending] = useState(false)
  const [failure, setFailure] = useState('')
  const invalidName = !name.trim()
  const invalidPhone = Boolean(phone.trim()) && !isPhoneInput(phone)
  if (!open) return <button type="button" className="secondary-button" onClick={() => {
    setName(looksLikePhone ? '' : search.trim()); setPhone(looksLikePhone ? search.trim() : ''); setChecked(false); setFailure(''); setOpen(true)
  }}><Icon name="plus" />Cadastrar nova cliente</button>
  return <div className="quick-client" role="group" aria-label="Nova cliente">
    <InputField label="Nome da nova cliente" value={name} maxLength={160} onChange={event => setName(event.target.value)}
      error={checked && invalidName ? 'Informe o nome.' : undefined} />
    <InputField label="WhatsApp da nova cliente" type="tel" inputMode="tel" placeholder="(27) 99999-9999" value={phone}
      onChange={event => setPhone(event.target.value)} hint="Opcional, com DDD."
      error={checked && invalidPhone ? 'Confira o telefone com DDD.' : undefined} />
    {failure && <p className="field-error" role="alert">{failure}</p>}
    <div className="form-actions">
      <button type="button" className="primary-button" disabled={pending} onClick={() => {
        setChecked(true)
        if (invalidName || invalidPhone) return
        setPending(true); setFailure('')
        void protectedCall(() => saveClient(business.id, undefined, name.trim(), publicPhone(phone), undefined, session.csrf_token, new AbortController().signal))
          .then(client => { setOpen(false); onCreated({ id: client.id, name: client.name }) })
          .catch((error: unknown) => setFailure(errorMessage(error)))
          .finally(() => setPending(false))
      }}>{pending ? 'Cadastrando…' : 'Cadastrar e selecionar'}</button>
      <button type="button" className="secondary-button" disabled={pending} onClick={() => setOpen(false)}>Cancelar</button>
    </div>
  </div>
}

/** "09:00"; em horas repetidas (fim do horário de verão) acrescenta o offset para diferenciar. */
function startLabel(value: string, all: string[]) {
  const clock = value.slice(11, 16)
  const repeated = all.filter(item => item.slice(0, 16) === value.slice(0, 16)).length > 1
  return repeated ? `${clock} (UTC${value.slice(-6)})` : clock
}

/** Opções em ordem alfabética, independentemente da ordem de cadastro. */
const byName = <T extends { name: string }>(items: T[]) => [...items].sort((a, b) => a.name.localeCompare(b.name, 'pt-BR'))

const auditActions: Record<string, string> = {
  'appointment.created': 'Agendamento criado', 'appointment.updated': 'Agendamento atualizado',
  'appointment.confirmed': 'Agendamento confirmado', 'appointment.canceled': 'Agendamento cancelado',
  'appointment.completed': 'Atendimento realizado', 'appointment.no_show': 'Não compareceu',
  'appointment.requested': 'Pedido pelo link de agendamento',
  'appointment.deposit_paid': 'Sinal registrado como pago', 'appointment.deposit_cleared': 'Pagamento do sinal desfeito',
  'appointment.client_rescheduled': 'Remarcado pela cliente', 'appointment.client_canceled': 'Cancelado pela cliente',
  'appointment.client_link_shared': 'Link pessoal enviado à cliente',
}

type Repeat = 'none' | '1' | '2' | '4'
const repeatLabels: Record<Repeat, string> = { none: 'Não repetir', '1': 'Toda semana', '2': 'A cada 2 semanas', '4': 'A cada 4 semanas' }
const auditOrigins: Record<string, string> = {
  account: 'Conta autorizada', bootstrap: 'Configuração inicial', worker: 'Processamento automático', webhook: 'Integração',
  public: 'Cliente pelo link',
}

export function AppointmentEditor({ business, session, initial, initialDate, initialProfessionalId, initialStart, initialClient, moved = false, onClose }: {
  business: Business; session: Session; initial?: Appointment; initialDate: string
  /** Pré-preenchimento ao clicar num horário vazio ou arrastar um agendamento. */
  initialProfessionalId?: string | undefined; initialStart?: string | undefined; moved?: boolean | undefined; onClose: () => void
  /** Cliente pré-selecionada (por exemplo, recém-convertida a partir de um lead). */
  initialClient?: { id: string; name: string } | undefined
}) {
  const { protectedCall } = useAuth()
  const cache = useQueryClient()
  const context = { sessionKey: session.id, businessId: business.id }
  const key = (...parts: unknown[]) => businessQueryKey(context, 'agenda', ...parts)
  const [base, setBase] = useState(initial)
  const [clientId, setClientId] = useState(initial?.client_id ?? initialClient?.id ?? '')
  const [selectedClient, setSelectedClient] = useState(initial ? { id: initial.client_id, name: initial.client_name } : initialClient)
  const [professionalId, setProfessionalId] = useState(initialProfessionalId ?? initial?.professional_id ?? '')
  const [serviceId, setServiceId] = useState(initial?.service_id ?? '')
  const startSeed = initialStart ?? initial?.start
  const [date, setDate] = useState(startSeed ? businessDate(new Date(startSeed), business.timezone) : initialDate)
  const [start, setStart] = useState(startSeed ? businessInstant(startSeed, business.timezone) : '')
  const [search, setSearch] = useState('')
  const [outcome, setOutcome] = useState<Exclude<AppointmentStatus, 'scheduled'>>('confirmed')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const [status, setStatus] = useState('')
  const [stale, setStale] = useState(false)
  const [reviewed, setReviewed] = useState<Appointment>()
  const [repeat, setRepeat] = useState<Repeat>('none')
  const [repeatCount, setRepeatCount] = useState('4')
  const [confirmation, setConfirmation] = useState<{ appointmentId: string; version: number; message: string; url: string }>()
  const [endingSeries, setEndingSeries] = useState(false)
  const heading = useRef<HTMLHeadingElement>(null)
  const request = useRef<AbortController | null>(null)
  const mounted = useRef(false)
  const busy = useRef(false)
  const retryKey = useRef<{ fingerprint: string; key: string } | undefined>(undefined)
  useEffect(() => {
    mounted.current = true
    heading.current?.focus()
    return () => { mounted.current = false; request.current?.abort() }
  }, [])
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => { if (event.key === 'Escape' && !busy.current) onClose() }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])
  const terminal = base !== undefined && !['scheduled', 'confirmed'].includes(base.status)
  const started = base !== undefined && Date.parse(base.start) <= Date.now()
  const dropped = base !== undefined && (base.status === 'canceled' || base.status === 'no_show')
  const [confirmCancel, setConfirmCancel] = useState(false)
  const clients = useInfiniteQuery({
    queryKey: key('clients', search),
    queryFn: ({ pageParam, signal }) => protectedCall(() => listClients(business.id, search, pageParam, signal)),
    initialPageParam: undefined as string | undefined, getNextPageParam: page => page.next_cursor,
  })
  const professionals = useInfiniteQuery({
    queryKey: key('professionals'),
    queryFn: ({ pageParam, signal }) => protectedCall(() => listCatalog('professionals', business.id, pageParam, signal)),
    initialPageParam: undefined as string | undefined, getNextPageParam: page => page.next_cursor,
  })
  const services = useInfiniteQuery({
    queryKey: key('services'),
    queryFn: ({ pageParam, signal }) => protectedCall(() => listCatalog('services', business.id, pageParam, signal)),
    initialPageParam: undefined as string | undefined, getNextPageParam: page => page.next_cursor,
  })
  const availability = useQuery({
    queryKey: key('starts', professionalId, serviceId, date, base?.id, base?.version),
    queryFn: ({ signal }) => protectedCall(() => getAvailability(business.id, professionalId, serviceId, date, signal, base?.id)),
    enabled: !terminal && Boolean(professionalId && serviceId && isDate(date)),
  })
  const history = useInfiniteQuery({
    queryKey: key('history', base?.id),
    queryFn: ({ pageParam, signal }) => protectedCall(() => appointmentHistory(business.id, base!.id, pageParam, signal)),
    initialPageParam: undefined as string | undefined, getNextPageParam: page => page.next_cursor,
    enabled: Boolean(base),
  })
  const clientOptions = byName(clients.data?.pages.flatMap(page => page.items) ?? [])
  const allProfessionals = professionals.data?.pages.flatMap(page => page.items) ?? []
  // Só quem faz o serviço escolhido, e só os serviços que a profissional escolhida faz.
  const chosenProfessional = allProfessionals.find(item => item.id === professionalId)
  const professionalOptions = byName(allProfessionals.filter(item => (item.active || item.id === base?.professional_id) &&
    (!serviceId || offers(item, serviceId) || item.id === base?.professional_id)))
  const serviceOptions = byName(services.data?.pages.flatMap(page => page.items).filter(item => (item.active || item.id === base?.service_id) &&
    (!chosenProfessional || offers(chosenProfessional, item.id) || item.id === base?.service_id)) ?? [])
  const phone = useQuery({
    queryKey: key('client-phone', base?.client_id),
    queryFn: ({ signal }) => protectedCall(() => getClient(business.id, base!.client_id, signal)),
    enabled: Boolean(base && ['scheduled', 'confirmed'].includes(base.status)),
    retry: false,
  })
  const starts = useMemo(() => availability.data ? availableStarts(availability.data.intervals, date, availability.data.timezone, 5) : [], [availability.data, date])
  const originalStart = base ? businessInstant(base.start, business.timezone) : ''
  const sameReservation = Boolean(base && professionalId === base.professional_id && serviceId === base.service_id && start === originalStart)
  const dirty = Boolean(base && (clientId !== base.client_id || !sameReservation))
  const selectedStartValid = sameReservation || (availability.isSuccess && !availability.isFetching && starts.includes(start))
  const input = { client_id: clientId, professional_id: professionalId, service_id: serviceId, start }
  const fields = error instanceof ApiError ? error.problem?.field_errors : undefined
  const duration = base && serviceId === base.service_id ? base.duration_minutes : availability.data?.duration_minutes

  async function run(operation: (signal: AbortSignal) => Promise<Appointment>, message: string | (() => string), review = false) {
    if (busy.current || (stale && !review)) return
    busy.current = true
    const controller = new AbortController()
    request.current = controller
    setPending(true); setError(undefined); setStatus('')
    try {
      const result = await protectedCall(() => operation(controller.signal))
      if (!mounted.current || controller.signal.aborted) return
      if (review) {
        setReviewed(result)
      } else {
        setBase(result); setStale(false); setReviewed(undefined)
        setStart(businessInstant(result.start, business.timezone))
        setDate(businessDate(new Date(result.start), business.timezone))
        setStatus(typeof message === 'function' ? message() : message)
        await Promise.all([
          cache.invalidateQueries({ queryKey: key('day') }),
          cache.invalidateQueries({ queryKey: key('month') }),
          cache.invalidateQueries({ queryKey: key('week') }),
          cache.invalidateQueries({ queryKey: key('history', result.id) }),
          cache.invalidateQueries({ queryKey: businessQueryKey(context, 'communications') }),
          cache.invalidateQueries({ queryKey: key('starts') }),
          cache.invalidateQueries({ queryKey: businessQueryKey(context, 'availability') }),
        ])
      }
    } catch (failure) {
      if (!mounted.current || controller.signal.aborted) return
      setError(failure)
      if (failure instanceof ApiError) {
        if (failure.problem?.code === 'version_conflict' || failure.problem?.code === 'appointment_state_conflict' || failure.status === 412) {
          setStale(true); setReviewed(undefined)
        }
        if (failure.status === 403) await cache.invalidateQueries({
          queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'businesses'),
        })
      }
    } finally {
      busy.current = false
      if (mounted.current && !controller.signal.aborted) setPending(false)
    }
  }
  function idempotency(fingerprint: string) {
    retryKey.current = commandKey(retryKey.current, fingerprint)
    return retryKey.current.key
  }
  const failures = [clients.error, professionals.error, services.error, availability.error, history.error].filter(Boolean)
  return <section className="appointment-editor" aria-label="Operação de agendamento">
    <header className="editor-head">
      <div>
        <h3 ref={heading} tabIndex={-1}>{base ? 'Consultar e editar agendamento' : 'Novo agendamento'}</h3>
        {base ? <p className="editor-sub"><span className="status-badge" data-status={base.status}>{statusLabels[base.status]}</span> {base.client_name}</p>
          : <p className="editor-sub">Os horários livres são conferidos de novo ao salvar.</p>}
      </div>
      <button type="button" className="editor-close" disabled={pending} onClick={onClose} aria-label="Fechar agendamento"><Icon name="close" /></button>
    </header>
    {base?.client_action === 'rescheduled' && base.status === 'scheduled' ? <p className="notice notice--request">A cliente remarcou pelo link pessoal. Confirme o novo horário em “Registrar resultado”.</p>
      : base?.source === 'public' && base.status === 'scheduled' && <p className="notice notice--request">Pedido feito pelo link de agendamento. Confirme ou cancele em “Registrar resultado”.</p>}
    {base?.client_action === 'canceled' && base.status === 'canceled' && <p className="notice">A cliente cancelou pelo link pessoal.</p>}
    {moved && !terminal && <p className="notice">Novo horário escolhido ao arrastar. Confira os dados e clique em “Salvar agendamento” para confirmar a mudança.</p>}
    {terminal && <p className="notice">Este agendamento já foi encerrado ({statusLabels[base.status].toLocaleLowerCase('pt-BR')}) e não pode mais ser alterado.</p>}
    {error !== undefined && <ErrorState focus {...(error instanceof ApiError && error.requestId ? { requestId: error.requestId } : {})}>
      <p>{stale ? 'Este agendamento foi alterado por outra pessoa ou não permite esta ação. Carregue a versão atual e revise antes de salvar. O que você preencheu foi mantido.'
        : error instanceof ApiError && ['appointment_conflict', 'unavailable_time'].includes(error.problem?.code ?? '')
          ? 'Este horário acabou de ser ocupado. O que você preencheu foi mantido; escolha outro horário.'
          : errorMessage(error)}</p>
      {fields && <ul aria-label="Campos com erro">{Object.entries(fields).map(([field, message]) => <li key={field}>{field}: {message}</li>)}</ul>}
      {error instanceof ApiError && error.problem?.conflicts?.length ? <ul aria-label="Reservas em conflito">{error.problem.conflicts.map(conflict =>
        <li key={conflict.id}>Outro agendamento: {formatInstant(conflict.start, business.timezone)} até {formatInstant(conflict.end, business.timezone)}</li>)}</ul> : null}
      {error instanceof ApiError && error.kind !== 'http' && <p>Não deu para confirmar se salvou. Pode tentar de novo com segurança: não haverá agendamento duplicado.</p>}
    </ErrorState>}
    {failures.length > 0 && <ErrorState onRetry={() => {
      void clients.refetch(); void professionals.refetch(); void services.refetch()
      if (base) void history.refetch()
      if (professionalId && serviceId && isDate(date) && !terminal) void availability.refetch()
    }}><p>{errorMessage(failures[0])}</p></ErrorState>}
    {stale && base && <div className="notice">
      <button type="button" disabled={pending} onClick={() => { void run(signal => getAppointment(business.id, base.id, signal), '', true) }}>Carregar versão atual</button>
      {reviewed && <>
        <h4>Versão atual</h4>
        <p>{reviewed.client_name} · {reviewed.professional_name} · {reviewed.service_name} · {reviewed.duration_minutes} min</p>
        <p>{formatInstant(reviewed.start, business.timezone)} até {formatInstant(reviewed.end, business.timezone)}</p>
        <p>{statusLabels[reviewed.status]}</p>
        <button type="button" onClick={() => { setBase(reviewed); setReviewed(undefined); setStale(false); setError(undefined) }}>Usar versão revisada e manter minha entrada</button>
      </>}
    </div>}
    {status && <Toast message={status} tone={/^(Agendamento (criado|atualizado)|Resultado registrado|Sinal)|cadastrada e selecionada\.$/.test(status) ? 'success' : 'info'} />}
    {!terminal && <Form legend={base ? 'Editar reserva' : 'Criar reserva'} aria-label={base ? 'Editar reserva' : 'Criar reserva'} pending={pending}
      onSubmit={() => {
        if (!selectedStartValid || stale) return
        const count = Number(repeatCount)
        if (!base && repeat !== 'none') {
          if (!Number.isInteger(count) || count < 2 || count > 12) return
          const everyWeeks = Number(repeat) as 1 | 2 | 4
          const token = idempotency(JSON.stringify({ operation: 'series', everyWeeks, count, ...input }))
          let summary = ''
          void run(async signal => {
            const result = await createSeries(business.id, input, everyWeeks, count, session.csrf_token, token, signal)
            const skipped = result.skipped.map(item => dayText(item.start, business.timezone)).join(', ')
            summary = `${result.created.length} agendamentos criados (${repeatLabels[repeat].toLocaleLowerCase('pt-BR')}).` +
              (skipped ? ` Pulados por falta de horário: ${skipped}.` : '')
            return result.created[0]!
          }, () => summary)
          return
        }
        const fingerprint = JSON.stringify({ operation: base ? 'edit' : 'create', id: base?.id, version: base?.version, ...input })
        const token = idempotency(fingerprint)
        void run(signal => saveAppointment(business.id, base, input, session.csrf_token, token, signal), base ? 'Agendamento atualizado.' : 'Agendamento criado.')
      }}>
      <InputField label="Buscar cliente" type="search" maxLength={160} value={search} onChange={event => setSearch(event.target.value)} />
      <SelectField label="Cliente do agendamento" required value={clientId} error={fields?.client_id} onChange={event => {
        setClientId(event.target.value)
        const selected = clientOptions.find(item => item.id === event.target.value)
        setSelectedClient(selected ? { id: selected.id, name: selected.name } : undefined)
      }}>
        <option value="">Selecione uma cliente</option>
        {selectedClient && !clientOptions.some(item => item.id === selectedClient.id) && <option value={selectedClient.id}>{selectedClient.name} (selecionada)</option>}
        {clientOptions.map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
      </SelectField>
      {clients.hasNextPage && <button type="button" disabled={clients.isFetchingNextPage} onClick={() => { void clients.fetchNextPage() }}>Mais clientes</button>}
      {search.trim() && clients.isSuccess && !clientOptions.length && <p className="field-hint">Nenhuma cliente encontrada com “{search.trim()}”.</p>}
      {!base && <QuickClient business={business} session={session} search={search} onCreated={client => {
        setClientId(client.id); setSelectedClient(client); setSearch('')
        void cache.invalidateQueries({ queryKey: key('clients') })
        void cache.invalidateQueries({ queryKey: businessQueryKey(context, 'clients') })
        setStatus(`${client.name} cadastrada e selecionada.`)
      }} />}
      <SelectField label="Profissional do agendamento" required value={professionalId} error={fields?.professional_id}
        onChange={event => { setProfessionalId(event.target.value); setStart('') }}>
        <option value="">Selecione uma profissional</option>
        {base && !professionalOptions.some(item => item.id === base.professional_id) && <option value={base.professional_id}>{base.professional_name} (reserva atual)</option>}
        {professionalOptions.map(item => <option key={item.id} value={item.id}>{item.name}{item.active ? '' : ' (inativa)'}</option>)}
      </SelectField>
      {professionals.hasNextPage && <button type="button" disabled={professionals.isFetchingNextPage} onClick={() => { void professionals.fetchNextPage() }}>Mais profissionais</button>}
      <SelectField label="Serviço do agendamento" required value={serviceId} error={fields?.service_id}
        onChange={event => { setServiceId(event.target.value); setStart('') }}>
        <option value="">Selecione um serviço</option>
        {base && !serviceOptions.some(item => item.id === base.service_id) && <option value={base.service_id}>{base.service_name} (reserva atual)</option>}
        {serviceOptions.map(item => <option key={item.id} value={item.id}>{item.name}{item.active ? '' : ' (inativo)'}</option>)}
      </SelectField>
      {services.hasNextPage && <button type="button" disabled={services.isFetchingNextPage} onClick={() => { void services.fetchNextPage() }}>Mais serviços</button>}
      <InputField label="Data do agendamento" type="date" required value={date} onChange={event => { setDate(event.target.value); setStart('') }} />
      {availability.isFetching && <PendingState label="Consultando horários disponíveis…" />}
      {professionalId && serviceId && isDate(date) && <button type="button" disabled={availability.isFetching}
        onClick={() => { void availability.refetch() }}>Atualizar horários disponíveis</button>}
      {availability.isSuccess && !starts.length && <EmptyState title="Nenhum horário disponível"><p>Escolha outra data, profissional ou serviço.</p></EmptyState>}
      {duration && <p className="field-hint">Duração: {duration} min{base && serviceId === base.service_id ? ' (mantida do agendamento original)' : ''}</p>}
      <SelectField label="Horário disponível" required value={start} error={fields?.start}
        onChange={event => setStart(event.target.value)}>
        <option value="">Selecione um horário</option>
        {start && !starts.includes(start) && <option value={start}>{startLabel(start, [start])}{sameReservation ? ' (reserva atual)' : ' (revalidar disponibilidade)'}</option>}
        {starts.map(value => <option key={value} value={value}>{startLabel(value, starts)}</option>)}
      </SelectField>
      {!base && <div className="form-row">
        <SelectField label="Repetir" value={repeat} onChange={event => setRepeat(event.target.value as Repeat)}>
          {(['none', '1', '2', '4'] as Repeat[]).map(value => <option key={value} value={value}>{repeatLabels[value]}</option>)}
        </SelectField>
        {repeat !== 'none' && <InputField label="Quantas vezes" type="number" min={2} max={12} step={1} value={repeatCount}
          hint="Contando a primeira, até 12. Semanas sem horário livre são puladas."
          error={!Number.isInteger(Number(repeatCount)) || Number(repeatCount) < 2 || Number(repeatCount) > 12 ? 'Use de 2 a 12.' : undefined}
          onChange={event => setRepeatCount(event.target.value)} />}
      </div>}
      {selectedStartValid && start && duration && <p className="editor-summary">Das {startLabel(start, [start])} às {startLabel(businessInstant(new Date(Date.parse(start) + duration * 60_000).toISOString(), business.timezone), [])}</p>}
      <SubmitButton pending={pending} disabled={stale || !selectedStartValid || !clientId || !professionalId || !serviceId}>Salvar agendamento</SubmitButton>
    </Form>}
    {base && !terminal && <Form legend="Registrar resultado" aria-label="Registrar resultado" pending={pending} onSubmit={() => {
      if (dirty || stale) return
      // "Realizado"/"Não compareceu" só depois do início: evita o erro do servidor (que pareceria conflito de edição).
      if ((outcome === 'completed' || outcome === 'no_show') && !started) return
      // Cancelar não tem volta: pede uma segunda confirmação.
      if (outcome === 'canceled' && !confirmCancel) { setConfirmCancel(true); return }
      setConfirmCancel(false)
      const fingerprint = JSON.stringify({ operation: 'outcome', id: base.id, version: base.version, status: outcome })
      const token = idempotency(fingerprint)
      void run(signal => recordOutcome(business.id, base, outcome, session.csrf_token, token, signal), 'Resultado registrado.')
    }}>
      {dirty && <p>Salve ou revise as alterações da reserva antes de registrar um resultado.</p>}
      <SelectField label="Resultado do atendimento" value={outcome} error={fields?.status} required onChange={event => {
        setOutcome(event.target.value as Exclude<AppointmentStatus, 'scheduled'>); setConfirmCancel(false)
      }}>
        <option value="confirmed" disabled={base.status === 'confirmed'}>Confirmar</option>
        <option value="canceled">Cancelar</option>
        <option value="completed" disabled={!started}>Realizado{started ? '' : ' (depois do início)'}</option>
        <option value="no_show" disabled={!started}>Não compareceu{started ? '' : ' (depois do início)'}</option>
      </SelectField>
      <p className="field-hint">“Realizado” e “Não compareceu” só podem ser marcados depois do horário de início.</p>
      {confirmCancel && <p className="notice" role="alert">Cancelar o horário de {base.client_name} em {dayText(base.start, business.timezone)} às {businessInstant(base.start, business.timezone).slice(11, 16)}?
        O horário fica livre e não dá para desfazer. Avise a cliente pelo WhatsApp.</p>}
      <div className="form-actions">
        <SubmitButton pending={pending} disabled={stale || dirty || (base.status === 'confirmed' && outcome === 'confirmed')}>
          {confirmCancel ? 'Sim, cancelar agendamento' : 'Registrar resultado'}</SubmitButton>
        {confirmCancel && <button type="button" className="secondary-button" disabled={pending} onClick={() => setConfirmCancel(false)}>Voltar</button>}
      </div>
    </Form>}
    {base && !terminal && <section className="editor-share" aria-label="Confirmação com a cliente">
      <h4>Confirmação com a cliente</h4>
      <p className="field-hint">Mensagem pronta com o horário e o link pessoal, onde a cliente pode remarcar ou cancelar sozinha.</p>
      {confirmation?.appointmentId === base.id && confirmation.version === base.version ? <>
        <div className="form-actions">
          <a className="button-link whatsapp-button" href={confirmation.url} target="_blank" rel="noopener noreferrer">
            <Icon name="message" />Abrir no WhatsApp</a>
          <button type="button" className="secondary-button" onClick={() => {
            void navigator.clipboard?.writeText(confirmation.message).then(() => setStatus('Mensagem copiada.'), () => setStatus('Não foi possível copiar: selecione o texto abaixo.'))
          }}>Copiar mensagem</button>
        </div>
        <p className="share-preview">{confirmation.message}</p>
        {!phone.data?.phone && <p className="field-hint">A cliente não tem telefone cadastrado: escolha o contato no WhatsApp.</p>}
      </> : <button type="button" disabled={pending || stale || dirty} onClick={() => {
        const current = base
        void (async () => {
          setError(undefined)
          try {
            const link = await protectedCall(() => clientLink(business.id, current, session.csrf_token, new AbortController().signal))
            const message = confirmationMessage({
              clientName: current.client_name, serviceName: current.service_name, professionalName: current.professional_name,
              businessName: business.name, start: current.start, timezone: business.timezone,
              manageUrl: manageUrl(link.token), cutoffHours: link.cutoff_hours,
            })
            if (mounted.current) setConfirmation({ appointmentId: current.id, version: current.version, message, url: whatsappUrl(phone.data?.phone, message) })
          } catch (failure) {
            if (mounted.current) setError(failure)
          }
        })()
      }}>Preparar confirmação no WhatsApp</button>}
    </section>}
    {base?.series_id && !terminal && <section className="editor-series" aria-label="Recorrência">
      <h4>Recorrência</h4>
      <p className="field-hint">Este horário se repete. Cancelar aqui cancela este e os próximos da mesma série; os anteriores ficam como estão.</p>
      {!endingSeries ? <button type="button" className="secondary-button" disabled={pending || stale || dirty}
        onClick={() => setEndingSeries(true)}>Cancelar este e os próximos</button>
        : <div className="form-actions">
          <button type="button" className="danger-button" disabled={pending || stale || dirty} onClick={() => {
            let total = 0
            setEndingSeries(false)
            void run(async signal => {
              const result = await cancelFollowing(business.id, base, session.csrf_token, signal)
              total = result.canceled.length
              return result.canceled.find(item => item.id === base.id) ?? result.canceled[0]!
            }, () => `${total} ${total === 1 ? 'agendamento cancelado' : 'agendamentos cancelados'} na recorrência.`)
          }}>Confirmar cancelamento</button>
          <button type="button" className="secondary-button" onClick={() => setEndingSeries(false)}>Voltar</button>
        </div>}
    </section>}
    {base && typeof base.price_cents === 'number' && <section className="editor-money" aria-label="Valor e sinal">
      <h4>Valor</h4>
      <dl>
        <div><dt>Serviço</dt><dd>{formatMoney(base.price_cents)}</dd></div>
        {typeof base.deposit_cents === 'number' && <div><dt>Sinal</dt><dd>{formatMoney(base.deposit_cents)}
          <span className="status-badge" data-deposit={base.deposit_paid_at ? 'paid' : dropped ? 'none' : 'pending'}>
            {base.deposit_paid_at ? 'Pago' : dropped ? 'Não cobrado' : 'Pendente'}</span></dd></div>}
      </dl>
      {/* Cancelado ou falta: não há sinal a receber; só dá para desfazer um pagamento já registrado. */}
      {typeof base.deposit_cents === 'number' && (!dropped || base.deposit_paid_at) && <button type="button" disabled={pending || stale || dirty} onClick={() => {
        const paid = Boolean(base.deposit_paid_at)
        void run(signal => setDepositPaid(business.id, base, !paid, session.csrf_token, signal), paid ? 'Sinal marcado como pendente.' : 'Sinal registrado como pago.')
      }}>{base.deposit_paid_at ? 'Desfazer pagamento do sinal' : 'Marcar sinal como pago'}</button>}
      <p className="field-hint">Controle manual: o sistema não recebe nem movimenta pagamentos.</p>
    </section>}
    {base && <AppointmentMessages key={base.id} business={business} session={session} appointmentId={base.id} revision={base.schedule_revision} />}
    {base && <section aria-label="Auditoria do agendamento">
      <h4>Histórico de alterações</h4>
      {history.isPending && <PendingState label="Carregando auditoria…" />}
      {history.isSuccess && !history.data.pages.some(page => page.items.length) && <p>Nenhuma alteração registrada.</p>}
      <ol>{history.data?.pages.flatMap(page => page.items).map(event => <li key={event.id}>
        {formatInstant(event.occurred_at, business.timezone)} · {auditActions[event.action] ?? event.action} · {event.actor_name ?? auditOrigins[event.origin]}
      </li>)}</ol>
      {history.hasNextPage && <button type="button" disabled={history.isFetchingNextPage} onClick={() => { void history.fetchNextPage() }}>Mais alterações</button>}
    </section>}
  </section>
}
