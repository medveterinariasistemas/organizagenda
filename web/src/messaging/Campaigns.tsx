import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import { businessInstant, commandKey } from '../api/agenda'
import { formatInstant } from '../api/availability'
import { listCatalog } from '../api/catalog'
import { listClients, type Client } from '../api/clients'
import { isDays } from '../api/crm'
import { ApiError } from '../api/client'
import { campaignStatus, cancelCampaign, createCampaign, getCampaign, isFutureCampaignTime, listCampaigns, previewCampaign,
  type Audience, type Campaign, type CampaignInput, type CampaignPreview } from '../api/campaigns'
import { getChannel, listTemplates, messagingReason, type Channel, type MessageTemplate } from '../api/messaging'
import type { Business, Session } from '../api/identity'
import { errorMessage, useAuth } from '../auth'
import { EmptyState, ErrorState, PendingState, Toast } from '../components/feedback'
import { DateTimeField, Form, InputField, SelectField, SubmitButton } from '../components/form'
import { businessQueryKey } from '../query'
import { PageHeader } from '../components/PageHeader'

interface Context { business: Business; session: Session }
function Failure({ error, retry }: { error: unknown; retry?: () => void }) {
  const api = error instanceof ApiError ? error : undefined
  const code = api?.problem?.code
  const message = code === 'empty_audience' ? 'Nenhuma cliente corresponde ao público. Revise a seleção e os filtros.' :
    code === 'invalid_input' ? 'Confira o público, o modelo e o horário futuro com fuso. Os campos foram preservados.' :
    code === 'campaign_state_conflict' || code === 'version_conflict' ? 'A campanha mudou. Consulte o estado atual e confirme novamente antes de cancelar.' :
    code === 'channel_unavailable' || code === 'template_unavailable' ? messagingReason(code) : errorMessage(error)
  return <ErrorState focus {...(api?.requestId ? { requestId: api.requestId } : {})} {...(retry ? { onRetry: retry } : {})}>
    <p>{message}</p>{api?.problem?.field_errors && <ul aria-label="Campos com erro">{Object.entries(api.problem.field_errors).map(([field, text]) =>
      <li key={field}>{field}: {text}</li>)}</ul>}
  </ErrorState>
}
function audienceText(audience: Audience, services: Array<{ id: string; name: string }>) {
  const history = { all: 'todas as clientes', completed: 'com atendimento concluído', none: 'sem atendimento concluído' }
  return `${audience.mode === 'clients' ? `${audience.client_ids?.length} cliente(s) selecionada(s)` : 'Segmento'} · ${history[audience.history]}${
    audience.service_id ? ` · serviço consumido: ${services.find(s => s.id === audience.service_id)?.name ?? audience.service_id}` : ''}${
    audience.inactive_days ? ` · ${audience.inactive_days} dias sem retornar` : ''}`
}
export function Campaigns(context: Context) {
  const { business, session } = context
  const { protectedCall } = useAuth()
  const client = useQueryClient()
  const scope = { sessionKey: session.id, businessId: business.id }
  const key = businessQueryKey(scope, 'campaigns')
  const channel = useQuery({ queryKey: businessQueryKey(scope, 'messaging', 'channel'), queryFn: ({ signal }) => protectedCall(() => getChannel(business.id, signal)) })
  const templates = useQuery({
    queryKey: businessQueryKey(scope, 'messaging', 'campaign-templates', channel.data?.id, channel.data?.version), enabled: !!channel.data && !channel.isError,
    queryFn: ({ signal }) => {
      const current = channel.data
      if (!current) throw new ApiError('protocol', 'Canal não consultado.')
      return protectedCall(() => listTemplates(business.id, current.id, 'campaign', signal))
    },
  })
  const services = useInfiniteQuery({
    queryKey: businessQueryKey(scope, 'catalog', 'services'), initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => protectedCall(() => listCatalog('services', business.id, pageParam, signal)),
    getNextPageParam: (page, _pages, _param, params) => page.next_cursor && !params.includes(page.next_cursor) ? page.next_cursor : undefined,
  })
  const campaigns = useInfiniteQuery({
    queryKey: key, initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => protectedCall(() => listCampaigns(business.id, business.timezone, pageParam, signal)),
    getNextPageParam: (page, _pages, _param, params) => page.next_cursor && !params.includes(page.next_cursor) ? page.next_cursor : undefined,
  })
  const options = services.data?.pages.flatMap(p => p.items) ?? []
  return <section className="page-section campaign-page" aria-label="Campanhas agendadas">
    <PageHeader title="Campanhas agendadas"
      description="Uma campanha pontual guarda as clientes selecionadas e os filtros. Consentimento, destino, frequência, modelo e autorização serão revalidados no envio." />
    <p className="notice">Exclusões por consentimento ou frequência não são reagendadas automaticamente. Aceite do canal não significa entrega.</p>
    <Link to={`/businesses/${business.id}/whatsapp`}>Consultar canal e modelos no WhatsApp</Link>
    {channel.isPending && <PendingState label="Consultando canal…" />}
    {channel.isError && <Failure error={channel.error} retry={() => { void channel.refetch() }} />}
    {channel.isSuccess && !channel.data && <EmptyState title="Canal ainda não configurado"><p>Procure a administração. Não é possível agendar campanhas sem um canal oficial.</p></EmptyState>}
    {templates.isError && <Failure error={templates.error} retry={() => { void templates.refetch() }} />}
    {channel.data && templates.isPending && <PendingState label="Consultando modelos de marketing…" />}
    {services.isError && <Failure error={services.error} retry={() => { void services.refetch() }} />}
    <CampaignEditor {...context} channel={channel.isError ? null : channel.data ?? null} templates={templates.isError ? [] : templates.data ?? []}
      services={options} moreServices={services.hasNextPage ? () => { void services.fetchNextPage() } : undefined} servicesPending={services.isFetching}
      saved={async () => { await client.invalidateQueries({ queryKey: key }) }} />
    <section aria-label="Campanhas registradas">
      <h3>Campanhas registradas</h3>
      {campaigns.isPending ? <PendingState label="Consultando campanhas…" /> : campaigns.isError ? <Failure error={campaigns.error} retry={() => { void campaigns.refetch() }} /> :
        <><ul className="record-list">{campaigns.data.pages.flatMap(p => p.items).map(item => <li key={item.id}>
          <strong>{item.template_name} · {item.template_language}</strong>
          <span><span className="status-badge" data-campaign={item.status}>{campaignStatus[item.status]}</span> · envio em {formatInstant(item.send_at, business.timezone)}</span>
          <span>{audienceText(item.audience, options)} · {item.recipient_count} {item.recipient_count === 1 ? 'cliente selecionada' : 'clientes selecionadas'}</span>
          <span className="field-hint">Estado de processamento, não comprovação de entrega.</span>
          <Link to={`/businesses/${business.id}/messages?campaign_id=${item.id}`}>Consultar comunicações da campanha</Link>
          <CampaignCancellation {...context} item={item} saved={async () => { await client.invalidateQueries({ queryKey: key }) }} />
        </li>)}</ul>
          {!campaigns.data.pages.some(p => p.items.length) && <EmptyState title="Nenhuma campanha registrada"><p>Revise um público antes de agendar.</p></EmptyState>}
          {campaigns.hasNextPage && <button type="button" disabled={campaigns.isFetching} onClick={() => { void campaigns.fetchNextPage() }}>Mais campanhas</button>}</>}
    </section>
  </section>
}

function CampaignEditor({ business, session, channel, templates, services, moreServices, servicesPending, saved }: Context & {
  channel: Channel | null; templates: MessageTemplate[]; services: Array<{ id: string; name: string; active: boolean }>
  moreServices: (() => void) | undefined; servicesPending: boolean; saved: () => Promise<void>
}) {
  const { protectedCall } = useAuth()
  const client = useQueryClient()
  const [mode, setMode] = useState<Audience['mode']>('segment')
  const [history, setHistory] = useState<Audience['history']>('all')
  const [service, setService] = useState('')
  const [days, setDays] = useState('')
  const [search, setSearch] = useState('')
  const [selected, setSelected] = useState<Array<Pick<Client, 'id' | 'name'>>>([])
  const [template, setTemplate] = useState('')
  const [sendAt, setSendAt] = useState('')
  const [invalid, setInvalid] = useState(false)
  const [review, setReview] = useState<{ input: CampaignInput; preview: CampaignPreview; model: Pick<MessageTemplate, 'name' | 'language'> }>()
  const [pending, setPending] = useState(false)
  const [uncertain, setUncertain] = useState(false)
  const [error, setError] = useState<unknown>()
  const [created, setCreated] = useState<Campaign>()
  const busy = useRef(false), mounted = useRef(true), controller = useRef<AbortController | undefined>(undefined)
  const retryKey = useRef<{ fingerprint: string; key: string } | undefined>(undefined)
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; controller.current?.abort() } }, [])
  const clients = useInfiniteQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'clients', search.trim()),
    enabled: mode === 'clients', initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => protectedCall(() => listClients(business.id, search.trim(), pageParam, signal)),
    getNextPageParam: (page, _pages, _param, params) => page.next_cursor && !params.includes(page.next_cursor) ? page.next_cursor : undefined,
  })
  const model = templates.find(t => t.id === template && t.eligible)
  const input: CampaignInput = { template_id: template, send_at: sendAt, audience: {
    mode, history, ...(mode === 'clients' ? { client_ids: selected.map(c => c.id).sort() } : {}),
    ...(service ? { service_id: service } : {}), ...(days ? { inactive_days: Number(days) } : {}),
  } }
  function changed() { setReview(undefined); setError(undefined) }
  const valid = (!days || isDays(days)) && (mode === 'segment' || selected.length > 0) && !!model && !!channel?.active && isFutureCampaignTime(sendAt)
  async function run(confirm = false) {
    if (busy.current) return
    setInvalid(true)
    if (!confirm) {
      setReview(undefined)
      if (!valid) return
    }
    if (confirm && (!review || (!uncertain && !valid))) { setReview(undefined); return }
    busy.current = true
    const request = new AbortController(); controller.current = request
    setPending(true); setError(undefined)
    try {
      if (!confirm) {
        if (!model) throw new ApiError('protocol', 'Modelo não consultado.')
        const result = await protectedCall(() => previewCampaign(business.id, input, session.csrf_token, request.signal))
        if (!mounted.current || request.signal.aborted) return
        setReview({ input, preview: result, model: { name: model.name, language: model.language } })
      } else if (review) {
        retryKey.current = commandKey(retryKey.current, JSON.stringify(review.input))
        const token = retryKey.current.key
        const result = await protectedCall(() => createCampaign(business.id, business.timezone, review.input, session.csrf_token, token, request.signal))
        if (!mounted.current || request.signal.aborted) return
        setUncertain(false); setCreated(result); setReview(undefined)
        await saved()
      }
    } catch (failure) {
      if (!mounted.current || request.signal.aborted) return
      setError(failure)
      if (confirm && failure instanceof ApiError && (failure.kind !== 'http' || (failure.status ?? 0) >= 500)) setUncertain(true)
      else if (confirm) { setUncertain(false); setReview(undefined) }
      if (failure instanceof ApiError && (failure.status === 403 || failure.status === 404)) await client.invalidateQueries({
        queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'businesses'),
      })
    } finally {
      busy.current = false
      if (mounted.current && !request.signal.aborted) setPending(false)
    }
  }
  if (created) return <section aria-label="Campanha salva"><p role="status">Campanha agendada. Isso não confirma envio, aceite nem entrega.</p>
    <p>{created.template_name} · {businessInstant(created.send_at, business.timezone)} · {created.recipient_count} destinatária(s) selecionada(s).</p>
    <button type="button" disabled={pending} onClick={() => { setCreated(undefined); retryKey.current = undefined; setInvalid(false) }}>Preparar outra campanha</button></section>
  return <section aria-label="Preparar campanha">
    <h3>Preparar campanha</h3>
    <Form legend="Público e horário da campanha" aria-label="Público e horário da campanha" noValidate pending={pending} pendingLabel="Consultando ou salvando campanha…" onSubmit={() => { void run() }}>
      <fieldset disabled={uncertain}>
        <SelectField label="Tipo de público" value={mode} onChange={e => { setMode(e.target.value === 'clients' ? 'clients' : 'segment'); changed() }}>
          <option value="segment">Todas que correspondem ao segmento</option><option value="clients">Selecionar clientes específicas</option>
        </SelectField>
        {mode === 'clients' && <>
          <InputField label="Buscar clientes da campanha" type="search" value={search} onChange={e => setSearch(e.target.value)} />
          {clients.isPending ? <PendingState label="Buscando clientes…" /> : clients.isError ? <Failure error={clients.error} retry={() => { void clients.refetch() }} /> :
            <><ul className="record-list">{clients.data.pages.flatMap(p => p.items).map(c => <li key={c.id}>
              <label><input type="checkbox" checked={selected.some(s => s.id === c.id)} onChange={e => {
                const checked = e.target.checked
                setSelected(previous => checked ? [...previous.filter(s => s.id !== c.id), { id: c.id, name: c.name }] : previous.filter(s => s.id !== c.id)); changed()
              }} />{c.name}</label></li>)}</ul>
              {!clients.data.pages.some(p => p.items.length) && <p>Nenhuma cliente encontrada.</p>}
              {clients.hasNextPage && <button type="button" disabled={clients.isFetching} onClick={() => { void clients.fetchNextPage() }}>Mais clientes para selecionar</button>}</>}
          <ul aria-label="Clientes selecionadas">{selected.map(c => <li key={c.id}>{c.name} <button type="button" onClick={() => { setSelected(previous => previous.filter(s => s.id !== c.id)); changed() }}>Remover {c.name} da campanha</button></li>)}</ul>
          {invalid && !selected.length && <p className="field-error">Selecione pelo menos uma cliente.</p>}
        </>}
        <SelectField label="Histórico do público" value={history} onChange={e => { setHistory(e.target.value === 'completed' ? 'completed' : e.target.value === 'none' ? 'none' : 'all'); changed() }}>
          <option value="all">Todas as clientes</option><option value="completed">Com atendimento concluído</option><option value="none">Sem atendimento concluído</option>
        </SelectField>
        <SelectField label="Serviço consumido do público" value={service} onChange={e => { setService(e.target.value); changed() }}>
          <option value="">Todos os serviços</option>{services.map(s => <option key={s.id} value={s.id}>{s.name}{s.active ? '' : ' (inativo)'}</option>)}
        </SelectField>
        {moreServices && <button type="button" disabled={servicesPending} onClick={moreServices}>Mais serviços do público</button>}
        <InputField label="Dias sem retornar do público" inputMode="numeric" value={days} onChange={e => { setDays(e.target.value); changed() }}
          hint="Opcional. Ex.: 30 para quem não volta há 30 dias ou mais. Clientes sem atendimento concluído ficam de fora."
          error={invalid && days && !isDays(days) ? 'Informe um número inteiro de dias, a partir de 1.' : undefined} />
        <SelectField label="Modelo de marketing" value={template} onChange={e => { setTemplate(e.target.value); changed() }}
          error={invalid && (!model || !channel?.active) ? 'Selecione um modelo aprovado e revisado em um canal ativo.' : undefined}>
          <option value="">Selecione um modelo</option>{templates.map(t => <option key={t.id} value={t.id}>{t.name} · {t.language}{t.eligible ? '' : ' (bloqueado)'}</option>)}
        </SelectField>
        {!templates.length && <p>Nenhum modelo de marketing disponível. Consulte a administração.</p>}
        {channel && !channel.active && <p className="notice">{messagingReason(channel.blocked_reason)}</p>}
        <DateTimeField label="Data e hora do envio" value={sendAt} timezone={business.timezone} onValueChange={value => { setSendAt(value); changed() }}
          error={invalid && !isFutureCampaignTime(sendAt) ? 'Escolha uma data e hora no futuro.' : undefined} />
        <SubmitButton pending={pending} pendingLabel="Aguarde…">Consultar prévia</SubmitButton>
      </fieldset>
    </Form>
    {error !== undefined && <Failure error={error} />}
    {uncertain && <p className="notice">Resultado do agendamento não confirmado. Os campos estão preservados e bloqueados. Repetir a mesma solicitação reutiliza a chave original, sem duplicar a campanha; nada será repetido automaticamente.</p>}
    {review && <section aria-label="Revisar campanha">
      <h3>Revisar campanha</h3><p>{audienceText(review.input.audience, services)}</p>
      <p>Modelo: {review.model.name} · {review.model.language}</p>
      <p>Horário: {businessInstant(review.input.send_at, business.timezone)} · {business.timezone}</p>
      <p>Prévia em {businessInstant(review.preview.as_of, business.timezone)}: {review.preview.matched} no público · {review.preview.eligible} elegível(is) agora.</p>
      <ul aria-label="Exclusões da prévia">{review.preview.exclusions.map(e => <li key={e.reason}>{e.count} · {messagingReason(e.reason)}</li>)}</ul>
      {!review.preview.matched && <p className="notice">Público vazio. Revise os filtros antes de agendar.</p>}
      {review.preview.matched > 0 && !review.preview.eligible && <p>Nenhuma cliente está elegível agora. A elegibilidade pode mudar até o horário de envio; a prévia não garante entrega.</p>}
      <p>As destinatárias e os filtros serão reavaliados no envio. A contagem é informativa, não reserva frequência nem garante aceite ou entrega.</p>
      <button type="button" disabled={pending || review.preview.matched === 0} onClick={() => { void run(true) }}>{uncertain ? 'Repetir mesma solicitação' : 'Confirmar agendamento da campanha'}</button>
    </section>}
  </section>
}

function CampaignCancellation({ business, session, item, saved }: Context & { item: Campaign; saved: () => Promise<void> }) {
  const { protectedCall } = useAuth()
  const client = useQueryClient()
  const [base, setBase] = useState({ record: item, source: item })
  const [armed, setArmed] = useState(false), [pending, setPending] = useState(false), [stale, setStale] = useState(false), [uncertain, setUncertain] = useState(false)
  const [error, setError] = useState<unknown>(), [status, setStatus] = useState('')
  const busy = useRef(false), mounted = useRef(true), controller = useRef<AbortController | undefined>(undefined)
  const retryKey = useRef<{ fingerprint: string; key: string } | undefined>(undefined)
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; controller.current?.abort() } }, [])
  const current = uncertain || base.source === item || base.record.version > item.version ? base.record : item
  async function run(review = false) {
    if (busy.current || (!review && stale)) return
    busy.current = true
    const request = new AbortController(); controller.current = request
    setPending(true); setError(undefined); setStatus('')
    try {
      retryKey.current = commandKey(retryKey.current, JSON.stringify({ id: current.id, version: current.version }))
      const token = retryKey.current.key
      const result = await protectedCall(() => review ? getCampaign(business.id, business.timezone, current.id, request.signal) :
        cancelCampaign(business.id, business.timezone, current, session.csrf_token, token, request.signal))
      if (!mounted.current || request.signal.aborted) return
      setBase({ record: result, source: item }); setUncertain(false); setStale(false); setArmed(false)
      setStatus(review ? 'Estado atual consultado. Revise e confirme o cancelamento novamente.' : 'Cancelamento salvo. Resultados já submetidos foram preservados; isso não desfaz mensagens.')
      if (!review) await saved()
    } catch (failure) {
      if (!mounted.current || request.signal.aborted) return
      setError(failure); setBase({ record: current, source: item })
      if (review) { setStale(true); setUncertain(false) }
      else if (failure instanceof ApiError && (failure.kind !== 'http' || (failure.status ?? 0) >= 500)) setUncertain(true)
      else { setUncertain(false); setStale(true) }
      if (failure instanceof ApiError && (failure.status === 403 || failure.status === 404)) await client.invalidateQueries({
        queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'businesses'),
      })
    } finally {
      busy.current = false
      if (mounted.current && !request.signal.aborted) setPending(false)
    }
  }
  return <div>
    <p>Situação: {campaignStatus[current.status]}</p>
    {error !== undefined && <Failure error={error} />}
    {pending && <PendingState label="Consultando ou cancelando campanha…" />}
    {status && <Toast message={status} tone="info" />}
    {stale && <button type="button" disabled={pending} onClick={() => { void run(true) }}>Consultar campanha para revisão</button>}
    {uncertain ? <><p>Cancelamento não confirmado. Não repetiremos automaticamente; a mesma solicitação mantém a chave original.</p>
      <button type="button" disabled={pending} onClick={() => { void run() }}>Repetir mesmo cancelamento</button></> :
      (current.status === 'scheduled' || current.status === 'running') && !stale && (armed ?
        <section aria-label={`Confirmar cancelamento de ${item.template_name}`}><p>Interromper somente as mensagens ainda não submetidas? Envios existentes não serão desfeitos.</p>
          <button type="button" disabled={pending} onClick={() => { void run() }}>Confirmar cancelamento</button>
          <button type="button" disabled={pending} onClick={() => setArmed(false)}>Manter campanha</button></section> :
        <button type="button" disabled={pending} onClick={() => setArmed(true)}>Cancelar campanha {item.template_name}</button>)}
  </div>
}
