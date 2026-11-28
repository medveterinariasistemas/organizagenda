import { useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { useInfiniteQuery } from '@tanstack/react-query'
import { businessInstant } from '../api/agenda'
import { campaignStatus, listCampaigns } from '../api/campaigns'
import { listClients } from '../api/clients'
import { isID } from '../api/contracts'
import type { Business, Session } from '../api/identity'
import { attemptStates, listAttempts, listMessages, messageStates, type Message, type MessageFilters } from '../api/messages'
import { messagingReason } from '../api/messaging'
import { useAuth } from '../auth'
import { Failure } from '../clients/Clients'
import { EmptyState, PendingState } from '../components/feedback'
import { Form, InputField, SelectField, SubmitButton } from '../components/form'
import { businessQueryKey } from '../query'
import { PageHeader } from '../components/PageHeader'

interface Context { business: Business; session: Session }
const kinds = { scheduled_campaign: 'Campanha agendada', reactivation: 'Reativação automática', reminder: 'Lembrete de agendamento', confirmation: 'Confirmação automática' }
const jobStates: Record<string, string> = { pending: 'Pendente', running: 'Em processamento', done: 'Processamento encerrado',
  failed: 'Falha no processamento', canceled: 'Processamento cancelado', unknown: 'Resultado do processamento desconhecido' }
const warningLabels: Record<string, string> = {
  awaiting_reconciliation: 'Aguardando conciliação. Resultado desconhecido não é sucesso nem falha definitiva.',
  recipient_identity_unverified: 'Identidade da destinatária ainda não verificada pelo provedor.',
  contradictory_provider_evidence: 'Evidências contraditórias do provedor. É necessária conciliação.',
}
function Warnings({ values }: { values: string[] }) {
  return values.length > 0 && <ul aria-label="Alertas de conciliação" className="notice">{values.map((v, i) =>
    <li key={`${v}:${i}`}>{warningLabels[v] ?? `Alerta informado pelo servidor: ${v}`}</li>)}</ul>
}
function instant(value: string | null, timezone: string) { return value ? businessInstant(value, timezone) : 'Sem evidência registrada' }

export function Messages(context: Context) {
  const [params] = useSearchParams()
  return <FilteredMessages key={params.toString()} {...context} initial={{
    client_id: params.get('client_id') ?? '', campaign_id: params.get('campaign_id') ?? '', appointment_id: params.get('appointment_id') ?? '',
  }} />
}

function FilteredMessages({ initial, ...context }: Context & { initial: MessageFilters }) {
  const { business, session } = context
  const { protectedCall } = useAuth()
  const [filters, setFilters] = useState<MessageFilters>(initial)
  const [clientId, setClientId] = useState(initial.client_id)
  const [campaignId, setCampaignId] = useState(initial.campaign_id)
  const [appointmentId, setAppointmentId] = useState(initial.appointment_id)
  const [search, setSearch] = useState('')
  const [invalid, setInvalid] = useState(false)
  const scope = { sessionKey: session.id, businessId: business.id }
  const clients = useInfiniteQuery({
    queryKey: businessQueryKey(scope, 'communication-filters', 'clients', search.trim()), initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => protectedCall(() => listClients(business.id, search.trim(), pageParam, signal)),
    getNextPageParam: (p, _pages, _param, params) => p.next_cursor && !params.includes(p.next_cursor) ? p.next_cursor : undefined,
  })
  const campaigns = useInfiniteQuery({
    queryKey: businessQueryKey(scope, 'communication-filters', 'campaigns'), initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => protectedCall(() => listCampaigns(business.id, business.timezone, pageParam, signal)),
    getNextPageParam: (p, _pages, _param, params) => p.next_cursor && !params.includes(p.next_cursor) ? p.next_cursor : undefined,
  })
  const clientOptions = clients.data?.pages.flatMap(p => p.items) ?? []
  const campaignOptions = campaigns.data?.pages.flatMap(p => p.items) ?? []
  return <section className="page-section communications-page" aria-label="Histórico de comunicações">
    <PageHeader title="Histórico de comunicações"
      description="Aceite do canal não é entrega. Resultados desconhecidos aguardam conciliação; esta tela é somente de consulta e nunca repete envios." />
    <Form className="filter-form" legend="Filtrar comunicações" noValidate onSubmit={() => {
      setInvalid(true)
      if ([clientId, campaignId, appointmentId].some(id => id && !isID(id))) return
      setFilters({ client_id: clientId, campaign_id: campaignId, appointment_id: appointmentId })
    }}>
      <InputField label="Buscar cliente no histórico" value={search} onChange={e => setSearch(e.target.value)} />
      {clients.isError && <Failure error={clients.error} retry={() => { void clients.refetch() }} />}
      <SelectField label="Cliente das comunicações" value={clientId} onChange={e => setClientId(e.target.value)}>
        <option value="">Todas as clientes</option>
        {clientId && !clientOptions.some(c => c.id === clientId) && <option value={clientId}>Cliente selecionada · {clientId}</option>}
        {clientOptions.map(c => <option key={c.id} value={c.id}>{c.name}</option>)}
      </SelectField>
      {clients.hasNextPage && <button type="button" disabled={clients.isFetching} onClick={() => { void clients.fetchNextPage() }}>Mais clientes do histórico</button>}
      {campaigns.isError && <Failure error={campaigns.error} retry={() => { void campaigns.refetch() }} />}
      <SelectField label="Campanha das comunicações" value={campaignId} onChange={e => setCampaignId(e.target.value)}>
        <option value="">Todas as campanhas</option>
        {campaignId && !campaignOptions.some(c => c.id === campaignId) && <option value={campaignId}>Campanha selecionada · {campaignId}</option>}
        {campaignOptions.map(c => <option key={c.id} value={c.id}>{c.template_name} · {businessInstant(c.send_at, business.timezone)}</option>)}
      </SelectField>
      {campaigns.hasNextPage && <button type="button" disabled={campaigns.isFetching} onClick={() => { void campaigns.fetchNextPage() }}>Mais campanhas do histórico</button>}
      <InputField label="ID do agendamento" value={appointmentId} onChange={e => setAppointmentId(e.target.value)}
        hint="Opcional. Ao consultar os lembretes pela agenda, este filtro já vem preenchido."
        error={invalid && appointmentId && !isID(appointmentId) ? 'Informe um identificador de agendamento válido.' : undefined} />
      {invalid && [clientId, campaignId].some(id => id && !isID(id)) && <p className="field-error">Os identificadores do filtro são inválidos. Remova a seleção e revise.</p>}
      <SubmitButton>Aplicar filtros de comunicação</SubmitButton>
    </Form>
    <MessageList {...context} filters={filters} />
  </section>
}

export function AppointmentMessages({ business, session, appointmentId, revision }: Context & { appointmentId: string; revision: number }) {
  const [open, setOpen] = useState(false)
  return <section aria-label="Comunicação do agendamento">
    <h4>Lembretes do agendamento</h4>
    <p>Revisão atual da agenda: {revision}. Revisões anteriores são históricas e não representam o lembrete da nova data.</p>
    <button type="button" aria-expanded={open} onClick={() => setOpen(!open)}>{open ? 'Ocultar lembretes' : 'Consultar lembretes do agendamento'}</button>
    {open && <MessageList business={business} session={session} filters={{ client_id: '', campaign_id: '', appointment_id: appointmentId }} />}
    <Link to={`/businesses/${business.id}/messages?appointment_id=${appointmentId}`}>Abrir histórico deste agendamento</Link>
  </section>
}

function MessageList({ business, session, filters }: Context & { filters: MessageFilters }) {
  const { protectedCall } = useAuth()
  const query = useInfiniteQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'communications', filters),
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => protectedCall(() => listMessages(business.id, filters, pageParam, signal)),
    getNextPageParam: (p, _pages, _param, params) => p.next_cursor && !params.includes(p.next_cursor) ? p.next_cursor : undefined,
  })
  return <section aria-label="Resultados das comunicações">
    <button type="button" disabled={query.isFetching} onClick={() => { void query.refetch() }}>Atualizar resultados de comunicação</button>
    {query.isPending ? <PendingState label="Consultando comunicações…" /> : query.isError ? <Failure error={query.error} retry={() => { void query.refetch() }} /> :
      <><ul className="record-list">{query.data.pages.flatMap(p => p.items).map(message => <li key={message.id}>
        <MessageRecord business={business} session={session} message={message} />
      </li>)}</ul>
        {!query.data.pages.some(p => p.items.length) && <EmptyState title="Nenhuma comunicação registrada"><p>Não há registro para estes filtros. Isso não comprova envio, entrega ou falha. O planejamento de lembretes é assíncrono.</p></EmptyState>}
        {query.hasNextPage && <button type="button" disabled={query.isFetching} onClick={() => { void query.fetchNextPage() }}>Mais comunicações</button>}</>}
  </section>
}

function MessageRecord({ business, session, message: m }: Context & { message: Message }) {
  const [open, setOpen] = useState(false)
  return <article aria-label={`Comunicação ${m.id}`}>
    <h3>{kinds[m.kind]} · {m.template.name}</h3>
    <p><strong>{m.status === 'unknown' || m.warnings.includes('awaiting_reconciliation') ? 'Aguardando conciliação' : messageStates[m.status]}</strong></p>
    <Warnings values={m.warnings} />
    <dl className="communication-fields">
      <div><dt>Comunicação</dt><dd>{m.id} · versão {m.version}</dd></div>
      <div><dt>Negócio</dt><dd>{business.name} · {m.business_id}</dd></div>
      <div><dt>Cliente</dt><dd>{m.client_id}</dd></div>
      <div><dt>Finalidade</dt><dd>{m.purpose === 'campaign' ? 'Campanhas' : 'Lembretes'}</dd></div>
      <div><dt>Destino</dt><dd>{m.destination || 'Sem destino'}</dd></div>
      <div><dt>Versão do destino</dt><dd>{m.destination_version}</dd></div>
      <div><dt>Modelo</dt><dd>{m.template.name} · {m.template.language} · versão {m.template.version} · {m.template.id}</dd></div>
      <div><dt>Conta autorizadora</dt><dd>{m.authorizer_id}</dd></div>
      <div><dt>Configuração</dt><dd>Versão {m.configuration_version}</dd></div>
      <div><dt>Criada em</dt><dd>{instant(m.created_at, business.timezone)}</dd></div>
      <div><dt>Tentativas</dt><dd>{m.attempt_count} · última preparação: {instant(m.last_attempt_at, business.timezone)}</dd></div>
      <div><dt>Trabalho</dt><dd>{m.job_status ? jobStates[m.job_status] ?? `Estado informado pelo servidor: ${m.job_status}` : 'Sem trabalho registrado'}{m.job_reason && ` · ${messagingReason(m.job_reason)}`}</dd></div>
      <div><dt>Próxima avaliação</dt><dd>{instant(m.next_run_at, business.timezone)}</dd></div>
    </dl>
    <p>{m.destination_source === 'attempt' ? 'Destino registrado na tentativa.' : 'Destino atual da cliente; ainda não é evidência de envio.'} {
      m.template_source === 'attempt' ? 'Modelo registrado na tentativa.' : m.template_source === 'campaign' ? 'Modelo selecionado na campanha; não comprova submissão.' : 'Modelo da configuração atual; não comprova submissão.'}</p>
    {m.reason && <p>Motivo: {messagingReason(m.reason)}</p>}
    {m.campaign_id && <p>Campanha {m.campaign_id} · {m.campaign_status ? campaignStatus[m.campaign_status] : 'Estado não informado'}</p>}
    {m.appointment_id && <p>Agendamento {m.appointment_id} · revisão da agenda {m.schedule_revision}</p>}
    {m.cycle_appointment_id && <p>Atendimento que originou o ciclo: {m.cycle_appointment_id}</p>}
    <button type="button" aria-expanded={open} onClick={() => setOpen(!open)}>{open ? 'Ocultar tentativas' : 'Consultar tentativas'}</button>
    {open && <Attempts business={business} session={session} message={m} />}
  </article>
}

function Attempts({ business, session, message }: Context & { message: Message }) {
  const { protectedCall } = useAuth()
  const query = useInfiniteQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'communication-attempts', message.id, message.version),
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => protectedCall(() => listAttempts(business.id, message, pageParam, signal)),
    getNextPageParam: (p, _pages, _param, params) => p.next_cursor && !params.includes(p.next_cursor) ? p.next_cursor : undefined,
  })
  return <section aria-label="Tentativas da comunicação">
    <button type="button" disabled={query.isFetching} onClick={() => { void query.refetch() }}>Atualizar tentativas</button>
    {query.isPending ? <PendingState label="Consultando tentativas…" /> : query.isError ? <Failure error={query.error} retry={() => { void query.refetch() }} /> :
      <><ol>{query.data.pages.flatMap(p => p.items).map(a => <li key={a.id}>
        <h4>Tentativa {a.number} · {a.state === 'unknown' ? 'Aguardando conciliação' : attemptStates[a.state]}</h4>
        <p>Identificador da tentativa: {a.id}</p>
        <Warnings values={a.warnings} />
        <p>Aceite: {a.state === 'unknown' ? 'resultado desconhecido — aguarda conciliação' : a.acceptance_known ? 'comprovado pelo canal' : 'não comprovado'}.
          Entrega: {a.delivery_confirmed ? 'confirmada por evidência do provedor' : 'não confirmada'}.</p>
        <p>{a.destination} · versão do destino {a.destination_version} · canal {a.channel_id}</p>
        <p>Modelo: {a.template.name} · {a.template.language} · versão {a.template.version} · {a.template.id}</p>
        <p>Identidade da destinatária: {a.recipient_identity_verified ? 'verificada pelo provedor' : 'não verificada pelo provedor'}.</p>
        <dl>{([['Preparação', a.prepared_at], ['Início da submissão', a.submitted_at], ['Aceite', a.accepted_at],
          ['Entrega', a.delivered_at], ['Leitura', a.read_at], ['Falha', a.failed_at], ['Reavaliação permitida a partir de', a.retry_not_before]] as const).map(([label, value]) =>
          <div key={label}><dt>{label}</dt><dd>{instant(value, business.timezone)}</dd></div>)}</dl>
        {a.reason && <p>Motivo: {messagingReason(a.reason)}</p>}
        <p>{a.safe_to_retry ? 'O servidor registrou rejeição segura para reavaliação controlada, não uma autorização de reenvio manual.' : 'Sem autorização de repetição automática por esta tela.'}</p>
      </li>)}</ol>
        {!query.data.pages.some(p => p.items.length) && <p>Nenhuma tentativa registrada. Não houve submissão comprovada por este histórico.</p>}
        {query.hasNextPage && <button type="button" disabled={query.isFetching} onClick={() => { void query.fetchNextPage() }}>Mais tentativas</button>}</>}
  </section>
}
