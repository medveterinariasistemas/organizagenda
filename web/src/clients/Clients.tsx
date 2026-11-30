import { useEffect, useId, useRef, useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import { ApiError } from '../api/client'
import { clientHistory, consentHistory, getClient, getPermissions, isClient, listClients, saveClient, saveConsent, type Client, type ClientListItem, type Permission, type Permissions } from '../api/clients'
import type { Business, Session } from '../api/identity'
import { errorMessage, useAuth } from '../auth'
import { isInstant } from '../api/contracts'
import { getRelationship, listSegment } from '../api/crm'
import { EmptyState, ErrorState, PendingState, Toast } from '../components/feedback'
import { DateTimeField, Form, InputField, SelectField, SubmitButton } from '../components/form'
import { businessQueryKey } from '../query'
import { Icon } from '../components/Icon'
import { dayText, formatPhone, initials, isPhoneInput, publicPhone, sinceText } from '../format'

export const purposeLabel = { campaign: 'Campanhas', reminder: 'Lembretes' }
export const permissionLabel = { granted: 'Autorizado', revoked: 'Revogado', not_granted: 'Não autorizado' }
export function displayDate(value: string, timezone: string) {
  return new Intl.DateTimeFormat('pt-BR', { dateStyle: 'short', timeStyle: 'short', timeZone: timezone }).format(new Date(value))
}
export function Failure({ error, retry }: { error: unknown; retry?: () => void }) {
  const invalid = error instanceof ApiError && (error.status === 422 || error.status === 400)
  return <ErrorState {...(retry ? { onRetry: retry } : {})}>{invalid ? 'Confira os dados informados.' : errorMessage(error)}
    {error instanceof ApiError && error.problem?.field_errors && <ul>{Object.entries(error.problem.field_errors).map(([field, message]) =>
      <li key={field}>{field}: {message}</li>)}</ul>}</ErrorState>
}

type QuickFilter = 'all' | '30' | '60' | '90' | 'never'
const quickFilters: Array<{ value: QuickFilter; label: string }> = [
  { value: 'all', label: 'Todas' },
  { value: '30', label: 'Sem voltar há 30+ dias' },
  { value: '60', label: '60+ dias' },
  { value: '90', label: '90+ dias' },
  { value: 'never', label: 'Nunca atendidas' },
]

export function Clients({ business, session }: { business: Business; session: Session }) {
  const { protectedCall } = useAuth()
  const navigate = useNavigate()
  const [search, setSearch] = useState('')
  const [filter, setFilter] = useState('')
  const [quick, setQuick] = useState<QuickFilter>('all')
  const key = businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'clients', filter, quick)
  const openClient = (id: string) => navigate(`/businesses/${business.id}/clients/${id}`)
  const clients = useInfiniteQuery({
    queryKey: key, initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => protectedCall(async (): Promise<{ items: ClientListItem[]; next_cursor?: string }> => {
      if (quick === 'all') return listClients(business.id, filter, pageParam, signal)
      // Filtros rápidos usam o mesmo segmento do CRM (última visita concluída).
      return listSegment(business.id, business.timezone, quick === 'never'
        ? { service: '', inactiveDays: '', history: 'none' }
        : { service: '', inactiveDays: quick, history: 'completed' }, pageParam, signal)
    }),
    getNextPageParam: (page, _pages, _param, params) => page.next_cursor && !params.includes(page.next_cursor) ? page.next_cursor : undefined,
  })
  const rows = clients.data?.pages.flatMap(page => page.items) ?? []
  return <section className="page-section clients-page" aria-label="Clientes">
    <div className="view-toolbar">
      <div className="view-toolbar-title">
        <h2>Clientes</h2>
        <p className="agenda-scope">Cadastros das clientes do negócio. Não ter WhatsApp não impede agendamentos manuais.</p>
      </div>
      <div className="view-toolbar-controls">
        <Form className="filter-form toolbar-filter" legend="Buscar clientes" onSubmit={() => { setQuick('all'); setFilter(search.trim()) }}>
          <InputField label="Nome ou telefone" type="search" placeholder="Buscar por nome ou telefone" value={search} onChange={e => setSearch(e.target.value)} />
          <SubmitButton className="secondary-button"><Icon name="search" />Buscar</SubmitButton>
        </Form>
        <button type="button" className="primary-button" onClick={() => openClient('new')}><Icon name="plus" />Nova cliente</button>
      </div>
    </div>
    <div className="quick-filters" role="group" aria-label="Filtros rápidos">
      {quickFilters.map(option => <button key={option.value} type="button" aria-pressed={quick === option.value}
        onClick={() => { setQuick(option.value); if (option.value !== 'all') { setFilter(''); setSearch('') } }}>{option.label}</button>)}
    </div>
    <div className="clients-list">
      {clients.isPending ? <PendingState /> : clients.isError ? <Failure error={clients.error} retry={() => { void clients.refetch() }} /> :
        <>{rows.length > 0 && <div className="dense-wrap"><table className="dense-table">
          <thead><tr><th>Nome</th><th>Contato</th><th className="dense-optional">Última visita</th><th><span className="visually-hidden">Abrir</span></th></tr></thead>
          <tbody>{rows.map(item => <tr key={item.id} onClick={() => openClient(item.id)}>
            <td className="dense-primary"><span className="dense-person"><span className="dense-avatar" aria-hidden="true">{initials(item.name)}</span><span>{item.name}</span></span></td>
            <td className="dense-meta">{item.phone ? formatPhone(item.phone) : 'Sem telefone'}</td>
            <td className="dense-meta dense-optional">{item.last_visit
              ? <><span>{dayText(item.last_visit, business.timezone)}</span> <span className="dense-since">{sinceText(item.last_visit)}</span></>
              : item.last_visit === null ? <span className="dense-since">Nunca atendida</span> : null}</td>
            <td><button type="button" className="row-action" aria-label={`Abrir ${item.name}`} onClick={event => { event.stopPropagation(); openClient(item.id) }}>Abrir<Icon name="chevronRight" /></button></td>
          </tr>)}</tbody>
        </table></div>}
          {!rows.length && <EmptyState title="Nenhuma cliente encontrada"><p>{quick === 'all' ? 'Revise a busca ou cadastre uma cliente.' : 'Nenhuma cliente neste filtro agora.'}</p></EmptyState>}
          {clients.hasNextPage && <button type="button" disabled={clients.isFetchingNextPage} onClick={() => { void clients.fetchNextPage() }}>Carregar mais clientes</button>}</>}
    </div>
  </section>
}

function routeClient(state: unknown, clientId: string) {
  if (!state || typeof state !== 'object' || !('client' in state)) return undefined
  const value = (state as { client: unknown }).client
  return isClient(value) && value.id === clientId ? value : undefined
}

function routeNotice(state: unknown) {
  if (!state || typeof state !== 'object' || !('clientNotice' in state)) return ''
  const value = (state as { clientNotice: unknown }).clientNotice
  return typeof value === 'string' ? value : ''
}

export function ClientPage({ business, session, clientId }: { business: Business; session: Session; clientId: string }) {
  const { protectedCall } = useAuth()
  const location = useLocation()
  const isNew = clientId === 'new'
  const seed = isNew ? undefined : routeClient(location.state, clientId)
  const loaded = useQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'clients', 'record', clientId),
    enabled: !isNew,
    ...(seed ? { initialData: seed } : {}),
    queryFn: ({ signal }) => protectedCall(() => getClient(business.id, clientId, signal)),
  })
  if (!isNew && loaded.isPending) return <PendingState label="Carregando cliente…" />
  if (!isNew && loaded.isError) return <Failure error={loaded.error} retry={() => { void loaded.refetch() }} />
  if (!isNew && !loaded.data) return <Failure error={new Error('Cliente não encontrada.')} />
  return <ClientProfile key={clientId} layout="page" business={business} session={session} initial={isNew ? null : loaded.data!} saved={() => undefined} close={() => undefined} />
}

export function ClientProfile({ business, session, initial, saved, close, layout = 'panel' }: {
  business: Business; session: Session; initial: Client | null; saved: (item: Client) => void; close: () => void
  layout?: 'page' | 'panel'
}) {
  const { protectedCall } = useAuth()
  const navigate = useNavigate()
  const location = useLocation()
  const cache = useQueryClient()
  const prefix = businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'clients')
  // O histórico de comunicações é área da organizadora de agendas.
  const organizes = 'roles' in business && Array.isArray(business.roles) && business.roles.includes('organizer')
  const [current, setCurrent] = useState(initial)
  const [name, setName] = useState(initial?.name ?? '')
  const [phone, setPhone] = useState(initial?.phone ?? '')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const [stale, setStale] = useState(false)
  const [status, setStatus] = useState(() => layout === 'page' ? routeNotice(location.state) : '')
  const [validation, setValidation] = useState(false)
  const controller = useRef<AbortController | null>(null)
  const heading = useRef<HTMLHeadingElement>(null)
  const formId = useId()
  useEffect(() => { heading.current?.focus(); return () => controller.current?.abort() }, [])
  const run = async (operation: (signal: AbortSignal) => Promise<void>, reviewing = false) => {
    if (controller.current || (needsReview && !reviewing)) return
    const request = new AbortController(); controller.current = request
    setPending(true); setError(undefined); setStatus('')
    try { await protectedCall(() => operation(request.signal)) }
    catch (failure) {
      if (!request.signal.aborted) {
        setError(failure)
        if (failure instanceof ApiError && failure.status === 409) setStale(true)
      }
    } finally { if (!request.signal.aborted) setPending(false); controller.current = null }
  }
  const permissions = useQuery({
    queryKey: [...prefix, current?.id, 'permissions'], enabled: Boolean(current),
    queryFn: ({ signal }) => protectedCall(() => getPermissions(business.id, current!.id, signal)),
  })
  const relationship = useQuery({
    queryKey: [...prefix, current?.id, 'relationship'], enabled: Boolean(current),
    queryFn: ({ signal }) => protectedCall(() => getRelationship(business.id, current!.id, business.timezone, signal)),
  })
  const destinationMismatch = Boolean(current && permissions.data &&
    (current.destination_version !== permissions.data.destination_version || (current.phone ?? '') !== permissions.data.destination))
  const needsReview = stale || destinationMismatch
  const history = useInfiniteQuery({
    queryKey: [...prefix, current?.id, 'history'], enabled: Boolean(current), initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => protectedCall(() => clientHistory(business.id, current!.id, pageParam, signal)),
    getNextPageParam: (page, _pages, _param, params) => page.next_cursor && !params.includes(page.next_cursor) ? page.next_cursor : undefined,
  })
  const events = useInfiniteQuery({
    queryKey: [...prefix, current?.id, 'consent-history'], enabled: Boolean(current), initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => protectedCall(() => consentHistory(business.id, current!.id, pageParam, signal)),
    getNextPageParam: (page, _pages, _param, params) => page.next_cursor && !params.includes(page.next_cursor) ? page.next_cursor : undefined,
  })
  const title = current ? current.name : 'Nova cliente'
  const messages = current ? `/businesses/${business.id}/messages?client_id=${current.id}` : ''
  const saveLabel = pending ? 'Salvando…' : 'Salvar'
  const review = () => {
    if (!current) return
    void run(async signal => {
      const latest = await getClient(business.id, current.id, signal)
      if (signal.aborted) return
      setCurrent(latest); setName(latest.name); setPhone(latest.phone ?? '')
      const refreshed = await permissions.refetch()
      if (refreshed.isError) throw refreshed.error
      await cache.invalidateQueries({ queryKey: prefix })
      setStale(false)
      setStatus('Cadastro e permissões atualizados. Revise os dados antes de enviar novamente.')
    }, true)
  }
  return <section className={layout === 'page' ? 'state-panel client-profile is-page' : 'state-panel client-profile'} aria-label="Perfil da cliente">
    {layout === 'page' ? <header className="client-page-bar">
      <Link className="client-back" to={`/businesses/${business.id}/clients`}>Voltar</Link>
      <h2 ref={heading} tabIndex={-1}>{title}</h2>
      <button type="submit" form={formId} className="primary-button" disabled={pending || needsReview}>{saveLabel}</button>
    </header> : <header className="client-profile-bar">
      <h2 ref={heading} tabIndex={-1}>{title}</h2>
      <div className="client-profile-actions">
        {current && organizes && <Link className="client-messages-link" to={messages}>Consultar comunicações</Link>}
        <button type="button" disabled={pending} onClick={close}>Fechar perfil</button>
        <button type="submit" form={formId} className="primary-button" disabled={pending || needsReview}>{saveLabel}</button>
      </div>
    </header>}
    {layout === 'page' && current && organizes && <p className="client-page-secondary">
      <Link className="client-messages-link" to={messages}>Consultar comunicações</Link>
    </p>}
    {error !== undefined && <Failure error={error} />}
    {needsReview && <div role="alert"><p>O cadastro, destino ou consentimento mudou. Revise os dados atuais; nenhuma autorização será reenviada automaticamente.</p>
      <button type="button" onClick={review}>Revisar dados atuais</button></div>}
    {status && <Toast message={status} tone={/^(Cliente salva|Consentimento registrado)\.$/.test(status) ? 'success' : 'info'} />}
    <Form id={formId} legend="Dados" pending={pending} onSubmit={() => {
      setValidation(true)
      if (!name.trim() || (phone.trim() && !isPhoneInput(phone))) return
      void run(async signal => {
        const result = await saveClient(business.id, current?.id, name.trim(), publicPhone(phone), current?.version, session.csrf_token, signal)
        if (signal.aborted) return
        const changed = current && result.destination_version !== current.destination_version
        const created = !current
        const message = changed
          ? 'Telefone alterado. As permissões anteriores não valem para este destino; registre nova autorização por finalidade.'
          : 'Cliente salva.'
        setCurrent(result); setName(result.name); setPhone(result.phone ?? ''); saved(result)
        setStatus(message)
        if (layout === 'page' && created) {
          navigate(`/businesses/${business.id}/clients/${result.id}`, { replace: true, state: { clientNotice: message, client: result } })
          return
        }
        await cache.invalidateQueries({ queryKey: prefix })
      })
    }}>
      <InputField label="Nome da cliente" value={name} maxLength={160} onChange={e => setName(e.target.value)} error={validation && !name.trim() ? 'Informe o nome.' : undefined} />
      <InputField label="Telefone WhatsApp" type="tel" value={phone} onChange={e => setPhone(e.target.value)}
        inputMode="tel" placeholder="(27) 99999-9999"
        hint="Opcional, com DDD. Número de fora do Brasil: comece com + e o código do país. Trocar o número pede novo consentimento."
        error={validation && phone.trim() && !isPhoneInput(phone) ? 'Confira o telefone com DDD.' : undefined} />
    </Form>
    {current && <>
      <nav className="profile-sections" aria-label="Seções do perfil">
        <a href="#perfil-resumo">Resumo</a><a href="#perfil-historico">Histórico</a><a href="#perfil-whatsapp">WhatsApp</a>
      </nav>
      <h3 id="perfil-resumo">Resumo</h3>
      {relationship.isPending ? <PendingState label="Consultando atendimentos…" /> : relationship.isError ?
        <Failure error={relationship.error} retry={() => { void relationship.refetch() }} /> : relationship.data.last_visit ? <>
          <dl className="profile-stats">
            <div><dt>Atendimentos</dt><dd>{relationship.data.completed_count ?? '—'}</dd></div>
            <div><dt>Última visita</dt><dd title={displayDate(relationship.data.last_visit, relationship.data.timezone)}>{dayText(relationship.data.last_visit, relationship.data.timezone)}<span>{sinceText(relationship.data.last_visit)}</span></dd></div>
            {relationship.data.first_visit && <div><dt>Cliente desde</dt><dd>{dayText(relationship.data.first_visit, relationship.data.timezone)}</dd></div>}
            {relationship.data.top_service_name && <div><dt>Serviço mais feito</dt><dd>{relationship.data.top_service_name}</dd></div>}
          </dl>
        </> : <p className="profile-line">Sem atendimento concluído. Fora da reativação por inatividade.</p>}
      <h3 id="perfil-historico">Histórico</h3>
      {history.isPending ? <PendingState /> : history.isError ? <Failure error={history.error} retry={() => { void history.refetch() }} /> :
        <>{history.data.pages.some(p => p.items.length) ? <ul className="record-list">{history.data.pages.flatMap(p => p.items).map(item => <li key={item.id}>
          <strong>{item.service_name}</strong><span>{item.professional_name} · {item.client_name}</span>
          <span>{displayDate(item.occurred_at, business.timezone)} · {item.duration_minutes} min</span></li>)}</ul> :
          <p className="profile-line">Nenhum atendimento concluído.</p>}
          {history.hasNextPage && <button type="button" disabled={history.isFetchingNextPage} onClick={() => { void history.fetchNextPage() }}>Mais atendimentos</button>}</>}
      <h3 id="perfil-whatsapp">WhatsApp</h3>
      {permissions.isPending ? <PendingState /> : permissions.isError ? <Failure error={permissions.error} retry={() => { void permissions.refetch() }} /> :
        <>{!permissions.data.destination && <p className="profile-line">Sem destino válido: envios bloqueados. Salve um telefone e registre nova autorização.</p>}
          <p className="profile-line">Número para mensagens: <strong>{permissions.data.destination ? formatPhone(permissions.data.destination) : 'sem telefone'}</strong></p>
          {permissions.data.permissions.map(permission => <ConsentForm key={`${permission.purpose}:${permissions.data.destination_version}:${permission.version}`}
            permission={permission} current={permissions.data} timezone={business.timezone} disabled={pending || needsReview || permissions.isFetching}
            save={(state, source, occurredAt) => { void run(async signal => {
              await saveConsent(business.id, current.id, permission, permissions.data, state, source, occurredAt, session.csrf_token, signal)
              if (signal.aborted) return
              await cache.invalidateQueries({ queryKey: prefix })
              setStatus('Consentimento registrado.')
            }) }} />)}</>}
      <h4>Registros de consentimento</h4>
      {events.isPending ? <PendingState /> : events.isError ? <Failure error={events.error} retry={() => { void events.refetch() }} /> :
        <>{events.data.pages.some(p => p.items.length) ? <ul className="record-list">{events.data.pages.flatMap(p => p.items).map(event => <li key={event.id}>
          <strong>{purposeLabel[event.purpose]} · {permissionLabel[event.state]}</strong><span>{formatPhone(event.destination)}</span>
          <span>Origem: {event.source} · {displayDate(event.occurred_at, business.timezone)}</span>
          <span>Registrado: {displayDate(event.recorded_at, business.timezone)}</span></li>)}</ul> :
          <p className="profile-line">Nenhum consentimento registrado.</p>}
          {events.hasNextPage && <button type="button" disabled={events.isFetchingNextPage} onClick={() => { void events.fetchNextPage() }}>Mais consentimentos</button>}</>}
    </>}
  </section>
}

function ConsentForm({ permission, current, timezone, disabled, save }: {
  permission: Permission; current: Permissions; timezone: string; disabled: boolean
  save: (state: 'granted' | 'revoked', source: string, occurredAt: string) => void
}) {
  const [state, setState] = useState<'granted' | 'revoked'>('granted')
  const [source, setSource] = useState('')
  const [date, setDate] = useState('')
  const [invalid, setInvalid] = useState(false)
  // An explicit offset avoids silently interpreting evidence in the browser's timezone.
  const validDate = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,6})?(?:Z|[+-]\d{2}:\d{2})$/.test(date) &&
    isInstant(date) && Date.parse(date) <= Date.now()
  return <Form legend={purposeLabel[permission.purpose]} onSubmit={() => {
    setInvalid(true)
    if (disabled || !current.destination || !source.trim() || !validDate) return
    save(state, source.trim(), date)
  }}>
    <p>Permissão: <strong>{permissionLabel[permission.state]}</strong></p>
    {permission.last_event && <p>Origem: {permission.last_event.source} · {displayDate(permission.last_event.occurred_at, timezone)}</p>}
    <SelectField label={`Ação para ${purposeLabel[permission.purpose]}`} value={state} disabled={disabled || !current.destination} onChange={e => setState(e.target.value as 'granted' | 'revoked')}>
      <option value="granted">Registrar autorização</option><option value="revoked">Registrar revogação</option>
    </SelectField>
    <InputField label={`Origem de ${purposeLabel[permission.purpose]}`} value={source} maxLength={160} disabled={disabled || !current.destination}
      placeholder="Ex.: conversa no WhatsApp, ficha assinada" hint="Como a autorização foi obtida."
      onChange={e => setSource(e.target.value)} error={invalid && !source.trim() ? 'Informe como a autorização foi obtida.' : undefined} />
    <DateTimeField label={`Data de ${purposeLabel[permission.purpose]}`} value={date} timezone={timezone} disabled={disabled || !current.destination}
      hint="Quando a cliente autorizou ou revogou."
      onValueChange={setDate} error={invalid && !validDate ? 'Informe quando aconteceu (não pode ser no futuro).' : undefined} />
    <SubmitButton disabled={disabled || !current.destination}>Salvar {purposeLabel[permission.purpose]}</SubmitButton>
  </Form>
}
