import { useState } from 'react'
import { useInfiniteQuery, useQuery } from '@tanstack/react-query'
import { businessDate, statusLabels } from '../api/agenda'
import { listCatalog } from '../api/catalog'
import type { Client } from '../api/clients'
import { getIndicators, isDate, isDays, listSegment, type SegmentFilters } from '../api/crm'
import type { Business, Session } from '../api/identity'
import { useAuth } from '../auth'
import { ClientProfile, displayDate, Failure } from '../clients/Clients'
import { EmptyState, PendingState } from '../components/feedback'
import { Form, InputField, SelectField, SubmitButton } from '../components/form'
import { businessQueryKey } from '../query'
import { PageHeader } from '../components/PageHeader'
import { formatMoney, periodPresets } from '../format'

export function CRM({ business, session }: { business: Business; session: Session }) {
  const { protectedCall } = useAuth()
  const context = { sessionKey: session.id, businessId: business.id }
  const [service, setService] = useState('')
  const [inactiveDays, setInactiveDays] = useState('')
  const [history, setHistory] = useState<SegmentFilters['history']>('all')
  const [filters, setFilters] = useState<SegmentFilters>({ service: '', inactiveDays: '', history: 'all' })
  const [invalid, setInvalid] = useState(false)
  const [selected, setSelected] = useState<Client>()
  const services = useInfiniteQuery({
    queryKey: businessQueryKey(context, 'catalog', 'services'), initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => protectedCall(() => listCatalog('services', business.id, pageParam, signal)),
    getNextPageParam: (page, _pages, _param, params) => page.next_cursor && !params.includes(page.next_cursor) ? page.next_cursor : undefined,
  })
  const clients = useInfiniteQuery({
    queryKey: businessQueryKey(context, 'crm', 'segment', filters), initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => protectedCall(() => listSegment(business.id, business.timezone, filters, pageParam, signal)),
    getNextPageParam: (page, _pages, _param, params) => page.next_cursor && !params.includes(page.next_cursor) ? page.next_cursor : undefined,
  })
  return <section className="page-section crm-page" aria-label="CRM e indicadores">
    <PageHeader title="CRM e indicadores"
      description="Acompanhe os números do período e encontre clientes por serviço e tempo sem voltar. Estar numa lista não significa que a cliente autorizou mensagens." />
    <IndicatorPanel business={business} session={session} />
    <Form className="filter-form" legend="Segmentar clientes" onSubmit={() => {
      setInvalid(true)
      if (inactiveDays && !isDays(inactiveDays)) return
      setSelected(undefined); setFilters({ service, inactiveDays, history })
    }}>
      <SelectField label="Serviço consumido" value={service} disabled={services.isPending || services.isError} onChange={e => setService(e.target.value)}>
        <option value="">Todos os serviços</option>
        {services.data?.pages.flatMap(p => p.items).map(s => <option key={s.id} value={s.id}>{s.name}{!s.active ? ' (inativo)' : ''}</option>)}
      </SelectField>
      {services.isPending && <PendingState label="Carregando serviços…" />}
      {services.isError && <Failure error={services.error} retry={() => { void services.refetch() }} />}
      {services.hasNextPage && <button type="button" disabled={services.isFetchingNextPage} onClick={() => { void services.fetchNextPage() }}>Mais serviços para filtrar</button>}
      <InputField label="Dias sem retornar" inputMode="numeric" value={inactiveDays} onChange={e => setInactiveDays(e.target.value)}
        hint="Opcional. Ex.: 30 para quem não volta há 30 dias ou mais."
        error={invalid && inactiveDays && !isDays(inactiveDays) ? 'Informe um número inteiro de dias, a partir de 1.' : undefined} />
      <SelectField label="Histórico de atendimento" value={history} onChange={e => setHistory(e.target.value as SegmentFilters['history'])}>
        <option value="all">Todas as clientes</option><option value="completed">Com atendimento concluído</option><option value="none">Sem atendimento concluído</option>
      </SelectField>
      <p>A lista mostra quem atende a todos os filtros juntos. Clientes que nunca concluíram um atendimento não entram no filtro de dias sem voltar.</p>
      <SubmitButton>Aplicar segmento</SubmitButton>
    </Form>
    {clients.isPending ? <PendingState label="Consultando segmento…" /> : clients.isError ? <Failure error={clients.error} retry={() => { void clients.refetch() }} /> :
      <><p>Atualizado em {displayDate(clients.data.pages[0]!.as_of, business.timezone)}</p>
        <ul className="record-list segment-list">{clients.data.pages.flatMap(p => p.items).map(c => <li key={c.id}>
          <strong>{c.name}</strong><span>{c.phone || 'Sem telefone'}</span>
          <span>{c.last_visit ? `Última visita concluída: ${displayDate(c.last_visit, business.timezone)}` : 'Sem atendimento concluído — fora da reativação por inatividade'}</span>
          <button type="button" onClick={() => setSelected(c)}>Ver perfil de {c.name}</button></li>)}</ul>
        {!clients.data.pages.some(p => p.items.length) && <EmptyState title="Nenhuma cliente no segmento"><p>Revise os filtros. Não há resultados para esta combinação.</p></EmptyState>}
        {clients.hasNextPage && <button type="button" disabled={clients.isFetchingNextPage} onClick={() => { void clients.fetchNextPage() }}>Mais clientes do segmento</button>}</>}
    {selected && <ClientProfile key={selected.id} business={business} session={session} initial={selected} saved={setSelected} close={() => setSelected(undefined)} />}
  </section>
}

function nextDay(date: string) {
  const value = new Date(`${date}T12:00:00Z`); value.setUTCDate(value.getUTCDate() + 1)
  return value.toISOString().slice(0, 10)
}
function previousDay(date: string) {
  const value = new Date(`${date}T12:00:00Z`); value.setUTCDate(value.getUTCDate() - 1)
  return value.toISOString().slice(0, 10)
}
function shortDate(date: string) {
  return `${date.slice(8, 10)}/${date.slice(5, 7)}/${date.slice(0, 4)}`
}

function IndicatorPanel({ business, session }: { business: Business; session: Session }) {
  const { protectedCall } = useAuth()
  const today = businessDate(new Date(), business.timezone)
  // A tela mostra o último dia incluído; a API recebe o limite exclusivo (dia seguinte).
  // Abre no mês corrente, que é como o negócio costuma acompanhar os números.
  const presets = periodPresets(today)
  const [from, setFrom] = useState(presets.month.from)
  const [to, setTo] = useState(presets.month.to)
  const [period, setPeriod] = useState({ from: presets.month.from, to: nextDay(presets.month.to) })
  const choose = (range: { from: string; to: string }) => { setInvalid(false); setFrom(range.from); setTo(range.to); setPeriod({ from: range.from, to: nextDay(range.to) }) }
  const active = (range: { from: string; to: string }) => period.from === range.from && period.to === nextDay(range.to)
  const [invalid, setInvalid] = useState(false)
  const indicators = useQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'crm', 'indicators', period),
    queryFn: ({ signal }) => protectedCall(() => getIndicators(business.id, business.timezone, period.from, period.to, signal)),
  })
  return <section className="indicator-panel" aria-label="Indicadores operacionais">
    <h3>Indicadores do período</h3>
    <p>Situação atual dos agendamentos marcados para começar dentro do período.</p>
    <div className="period-presets" role="group" aria-label="Períodos rápidos">
      {([['today', 'Hoje'], ['week', 'Últimos 7 dias'], ['month', 'Este mês'], ['previous', 'Mês passado']] as const).map(([key, label]) =>
        <button key={key} type="button" className="secondary-button" aria-pressed={active(presets[key])} onClick={() => choose(presets[key])}>{label}</button>)}
    </div>
    <Form className="filter-form" legend="Período dos indicadores" onSubmit={() => {
      setInvalid(true)
      if (!isDate(from) || !isDate(to) || from > to) return
      setPeriod({ from, to: nextDay(to) })
    }}>
      <InputField label="De" type="date" value={from} onChange={e => setFrom(e.target.value)}
        error={invalid && !isDate(from) ? 'Informe uma data inicial válida.' : undefined} />
      <InputField label="Até" type="date" value={to} onChange={e => setTo(e.target.value)}
        hint="Até o fim deste dia."
        error={invalid && (!isDate(to) || from > to) ? 'A data final não pode ser antes da inicial.' : undefined} />
      <SubmitButton>Consultar indicadores</SubmitButton>
    </Form>
    {indicators.isPending ? <PendingState label="Calculando indicadores…" /> : indicators.isError ? <Failure error={indicators.error} retry={() => { void indicators.refetch() }} /> :
      <><p className="crm-period">Período: {shortDate(indicators.data.from)} a {shortDate(previousDay(indicators.data.to))}</p>
        <dl className="indicator-counts">{Object.entries(statusLabels).map(([state, label]) => <div key={state} data-status={state}>
          <dt>{label}</dt><dd>{indicators.data.counts[state as keyof typeof statusLabels]}</dd></div>)}</dl>
        {indicators.data.revenue && <>
          <h4>Faturamento do período</h4>
          <dl className="money-counts">
            <div data-money="completed"><dt>Realizado</dt><dd>{formatMoney(indicators.data.revenue.completed_cents)}</dd></div>
            <div data-money="expected"><dt>Previsto (agendado e confirmado)</dt><dd>{formatMoney(indicators.data.revenue.expected_cents)}</dd></div>
            <div data-money="lost"><dt>Perdido com faltas</dt><dd>{formatMoney(indicators.data.revenue.no_show_cents)}</dd></div>
            <div data-money="deposits"><dt>Sinais recebidos</dt><dd>{formatMoney(indicators.data.revenue.deposits_paid_cents)}</dd></div>
          </dl>
          {indicators.data.revenue.unpriced > 0 && <p className="field-hint">{indicators.data.revenue.unpriced} {indicators.data.revenue.unpriced === 1 ? 'agendamento sem preço registrado ficou' : 'agendamentos sem preço registrado ficaram'} de fora. Cadastre preços em Serviços.</p>}
        </>}
        <h4>Atendimentos concluídos por serviço</h4>
        <p>Nome atual do catálogo, inclusive serviços inativos. O histórico individual conserva os nomes da ocasião.</p>
        {indicators.data.services.length ? <ul className="record-list service-share">{indicators.data.services.map(s => <li key={s.service_id}
          style={{ ['--share' as string]: `${Math.round(s.completed / Math.max(...indicators.data.services.map(x => x.completed)) * 100)}%` }}>
          <strong>{s.service_name}</strong><span>{s.completed} {s.completed === 1 ? 'atendimento' : 'atendimentos'}</span></li>)}</ul> : <p>Nenhum atendimento concluído neste período.</p>}
      </>}
  </section>
}
