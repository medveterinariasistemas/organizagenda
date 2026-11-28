import { useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ApiError } from '../api/client'
import type { Session, Workspace } from '../api/identity'
import {
  currentMonth, getMyResults, getOrganizerReport, getOrganizerResults, getProfessionalResults, isMonth, monthLabel, parsePercent, percentText,
  setOrganizerTerms, shiftMonth, type Metrics, type OrganizerResult, type Terms,
} from '../api/prospecting'
import { errorMessage, useAuth } from '../auth'
import { EmptyState, ErrorState, PendingState, Toast } from '../components/feedback'
import { Form, InputField, SubmitButton } from '../components/form'
import { Icon } from '../components/Icon'
import { PageHeader } from '../components/PageHeader'
import { formatMoney, initials, longStart, moneyInput, parseMoney } from '../format'
import { isID } from '../api/contracts'
import { statusLabels } from '../api/agenda'
import { businessQueryKey } from '../query'

function MonthSwitcher({ month, onChange, limit }: { month: string; onChange: (month: string) => void; limit: string }) {
  return <div className="month-switcher" role="group" aria-label="Mês">
    <button type="button" aria-label="Mês anterior" onClick={() => onChange(shiftMonth(month, -1))}><Icon name="chevronLeft" /></button>
    <strong aria-live="polite">{monthLabel(month)}</strong>
    <button type="button" aria-label="Próximo mês" disabled={month >= limit} onClick={() => onChange(shiftMonth(month, 1))}><Icon name="chevronRight" /></button>
  </div>
}

const plural = (count: number, one: string, many: string) => `${count} ${count === 1 ? one : many}`

function feeBreakdown(terms: Terms, metrics: Metrics) {
  const parts = []
  if (terms.monthly_fee_cents) parts.push(`${formatMoney(terms.monthly_fee_cents)} de mensalidade`)
  if (terms.commission_bps) parts.push(`${formatMoney(metrics.commission_cents)} de comissão (${percentText(terms.commission_bps)} de ${formatMoney(metrics.revenue_cents)})`)
  return parts.length ? parts.join(' + ') : 'Mensalidade e comissão ainda não definidas.'
}

function MetricGrid({ metrics, showShare }: { metrics: Metrics; showShare: boolean }) {
  const share = metrics.business_revenue_cents ? Math.round(metrics.revenue_cents / metrics.business_revenue_cents * 100) : 0
  return <dl className="result-metrics">
    <div><dt>Agendamentos criados</dt><dd>{metrics.created}</dd>
      <p>{plural(metrics.created_completed, 'realizado', 'realizados')} · {plural(metrics.created_canceled, 'cancelado', 'cancelados')}</p></div>
    <div><dt>Reativações</dt><dd>{metrics.reactivations}</dd><p>Clientes que voltaram após a mensagem automática</p></div>
    <div><dt>Leads</dt><dd>{metrics.leads_created}</dd><p>{plural(metrics.leads_converted, 'convertido', 'convertidos')} em clientes</p></div>
    <div data-money="revenue"><dt>Receita gerada</dt><dd>{formatMoney(metrics.revenue_cents)}</dd>
      <p>{showShare && metrics.business_revenue_cents ? `${share}% da receita realizada do negócio` : 'Atendimentos realizados atribuídos'}</p></div>
    <div><dt>Receita prevista</dt><dd>{formatMoney(metrics.expected_cents)}</dd><p>Agendados e confirmados ainda por acontecer</p></div>
  </dl>
}

function TermsForm({ business, session, organizer, onSaved }: {
  business: Workspace; session: Session; organizer: OrganizerResult; onSaved: (terms: Terms) => void
}) {
  const { protectedCall } = useAuth()
  const [fee, setFee] = useState(organizer.terms.monthly_fee_cents ? moneyInput(organizer.terms.monthly_fee_cents) : '')
  const [percent, setPercent] = useState(organizer.terms.commission_bps ? (organizer.terms.commission_bps / 100).toLocaleString('pt-BR') : '')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const [validation, setValidation] = useState(false)
  const feeCents = fee.trim() ? parseMoney(fee) : 0
  const bps = percent.trim() ? parsePercent(percent) : 0
  return <Form legend="Mensalidade e comissão" aria-label={`Mensalidade e comissão de ${organizer.account_name}`} className="terms-form" pending={pending}
    onSubmit={() => {
      setValidation(true)
      if (feeCents === null || bps === null) return
      setPending(true); setError(undefined)
      const controller = new AbortController()
      void protectedCall(() => setOrganizerTerms(business.id, organizer.account_id, { monthly_fee_cents: feeCents, commission_bps: bps },
        organizer.terms.version, session.csrf_token, controller.signal)).then(onSaved).catch(setError).finally(() => setPending(false))
    }}>
    {error !== undefined && <ErrorState {...(error instanceof ApiError && error.requestId ? { requestId: error.requestId } : {})}>
      <p>{error instanceof ApiError && error.problem?.code === 'version_conflict' ? 'Os valores foram alterados em outra tela. Recarregue a página.' : errorMessage(error)}</p>
    </ErrorState>}
    <div className="form-row">
      <InputField label="Mensalidade (R$)" inputMode="decimal" placeholder="0,00" value={fee} onChange={event => setFee(event.target.value)}
        error={validation && feeCents === null ? 'Valor inválido. Ex.: 350,00' : undefined} />
      <InputField label="Comissão (%)" inputMode="decimal" placeholder="0" value={percent} onChange={event => setPercent(event.target.value)}
        hint="Sobre a receita gerada por ela no mês" error={validation && bps === null ? 'Use de 0 a 100, com até duas casas.' : undefined} />
    </div>
    <SubmitButton pending={pending}>Salvar valores</SubmitButton>
  </Form>
}

/** Resultado de cada organizadora no negócio. A dona vê todas e define os valores. */
export function OrganizerResults({ business, session }: { business: Workspace; session: Session }) {
  const { protectedCall } = useAuth()
  const cache = useQueryClient()
  const today = currentMonth(business.timezone)
  const [month, setMonth] = useState(today)
  const [editing, setEditing] = useState<string>()
  const [status, setStatus] = useState('')
  const key = businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'organizer-results')
  const results = useQuery({
    queryKey: [...key, month],
    queryFn: ({ signal }) => protectedCall(() => getOrganizerResults(business.id, month, signal)),
  })
  const owner = business.roles.includes('owner')
  return <section className="page-section results-page" aria-label="Resultados da organizadora">
    <PageHeader title={owner ? 'Resultados das organizadoras' : 'Meu resultado neste negócio'}
      description={owner
        ? 'O que cada organizadora gerou no mês e quanto pagar a ela: mensalidade fixa mais comissão sobre a receita que ela trouxe.'
        : 'O que você gerou neste negócio no mês e o valor combinado com a responsável.'}
      action={<MonthSwitcher month={month} onChange={setMonth} limit={today} />} />
    {results.isPending ? <PendingState label="Calculando resultados…" /> : results.isError
      ? <ErrorState onRetry={() => { void results.refetch() }}><p>{errorMessage(results.error)}</p></ErrorState>
      : !results.data.items.length
        ? <EmptyState title={owner ? 'Nenhuma organizadora vinculada' : 'Sem resultado para mostrar'}>
          <p>{owner ? 'Quando a administração vincular uma organizadora a este negócio, o resultado dela aparece aqui.' : 'Sua conta não organiza a agenda deste negócio.'}</p>
        </EmptyState>
        : <ul className="result-cards">{results.data.items.map(item => <li key={item.account_id} className="result-card">
          <div className="result-card-head">
            <span className="sidebar-context-avatar" aria-hidden="true">{initials(item.account_name)}</span>
            <div><h3>{item.account_name}</h3><p>Organizadora · {monthLabel(month)}</p></div>
            <div className="result-due">
              <span>Valor a pagar no mês</span>
              <strong>{formatMoney(item.metrics.fee_due_cents)}</strong>
            </div>
          </div>
          <p className="result-breakdown">{feeBreakdown(item.terms, item.metrics)}</p>
          <MetricGrid metrics={item.metrics} showShare />
          {item.metrics.unpriced > 0 && <p className="notice">{item.metrics.unpriced} {item.metrics.unpriced === 1 ? 'atendimento realizado está' : 'atendimentos realizados estão'} sem preço e não {item.metrics.unpriced === 1 ? 'entra' : 'entram'} na receita. Cadastre o preço dos serviços.</p>}
          <Link className="result-report-link" to={`/businesses/${business.id}/results/relatorio?month=${month}&account=${item.account_id}`}>
            <Icon name="printer" />Relatório do mês (imprimir ou PDF)</Link>
          {results.data.can_edit_terms && (editing === item.account_id
            ? <TermsForm business={business} session={session} organizer={item} onSaved={() => {
              setEditing(undefined); setStatus(`Valores de ${item.account_name} salvos.`); void cache.invalidateQueries({ queryKey: key })
            }} />
            : <button type="button" className="secondary-button" onClick={() => setEditing(item.account_id)}>
              {item.terms.version ? 'Alterar mensalidade e comissão' : 'Definir mensalidade e comissão'}</button>)}
        </li>)}</ul>}
    {owner && <ProfessionalCommissions business={business} session={session} month={month} />}
    <section className="how-it-works" aria-label="Como calculamos">
      <h3>Como calculamos</h3>
      <ul>
        <li><strong>Atribuídos a ela:</strong> agendamentos que ela criou na agenda e os de clientes que voltaram em até 30 dias depois da mensagem de reativação configurada por ela.</li>
        <li><strong>Receita gerada:</strong> soma do preço dos atendimentos atribuídos que foram realizados no mês (pela data do atendimento).</li>
        <li><strong>Valor a pagar:</strong> mensalidade + comissão sobre a receita gerada. Os valores atuais valem para o mês exibido.</li>
      </ul>
    </section>
    {status && <Toast message={status} />}
  </section>
}

/** Visão consolidada da organizadora: todos os negócios em que ela organiza a agenda. */
export function MyResults({ session }: { session: Session }) {
  const { protectedCall } = useAuth()
  const today = currentMonth()
  const [month, setMonth] = useState(today)
  const results = useQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'my-results', month),
    queryFn: ({ signal }) => protectedCall(() => getMyResults(month, signal)),
  })
  return <section className="page-section results-page my-results" aria-labelledby="my-results-title">
    <div className="page-heading">
      <div>
        <p className="eyebrow">Organizadora</p>
        <h1 id="my-results-title">Meus resultados</h1>
        <p className="page-description">O que você gerou em cada negócio e quanto tem a receber no mês.</p>
      </div>
      <div className="page-heading-action"><MonthSwitcher month={month} onChange={setMonth} limit={today} /></div>
    </div>
    {results.isPending ? <PendingState label="Calculando resultados…" /> : results.isError
      ? <ErrorState onRetry={() => { void results.refetch() }}><p>{errorMessage(results.error)}</p></ErrorState>
      : !results.data.items.length
        ? <EmptyState title="Você ainda não organiza nenhuma agenda"><p>Quando a administração vincular sua conta como organizadora de um negócio, seus resultados aparecem aqui.</p></EmptyState>
        : <>
          <dl className="result-totals" aria-label="Totais do mês">
            <div data-tone="brand"><dt>A receber no mês</dt><dd>{formatMoney(results.data.totals.fee_due_cents)}</dd></div>
            <div><dt>Receita gerada</dt><dd>{formatMoney(results.data.totals.revenue_cents)}</dd></div>
            <div><dt>Agendamentos criados</dt><dd>{results.data.totals.created}</dd></div>
            <div><dt>Reativações</dt><dd>{results.data.totals.reactivations}</dd></div>
            <div><dt>Leads convertidos</dt><dd>{results.data.totals.leads_converted}</dd></div>
          </dl>
          <div className="dense-wrap">
            <table className="dense-table result-table">
              <caption className="visually-hidden">Resultado por negócio em {monthLabel(month)}</caption>
              <thead><tr>
                <th scope="col">Negócio</th><th scope="col">Agendamentos</th><th scope="col">Reativações</th><th scope="col">Leads</th>
                <th scope="col">Receita gerada</th><th scope="col">Mensalidade</th><th scope="col">Comissão</th><th scope="col">A receber</th>
              </tr></thead>
              <tbody>{results.data.items.map(item => <tr key={item.id}>
                <td className="dense-primary" data-label="Negócio"><Link to={`/businesses/${item.id}/results`}>{item.name}</Link></td>
                <td data-label="Agendamentos"><span>{item.metrics.created}<span className="cell-sub">{plural(item.metrics.created_completed, 'realizado', 'realizados')}</span></span></td>
                <td data-label="Reativações">{item.metrics.reactivations}</td>
                <td data-label="Leads"><span>{item.metrics.leads_created}<span className="cell-sub">{plural(item.metrics.leads_converted, 'convertido', 'convertidos')}</span></span></td>
                <td data-label="Receita gerada">{formatMoney(item.metrics.revenue_cents)}</td>
                <td data-label="Mensalidade">{item.terms.version ? formatMoney(item.terms.monthly_fee_cents) : '—'}</td>
                <td data-label="Comissão">{item.terms.commission_bps ? <span>{formatMoney(item.metrics.commission_cents)}<span className="cell-sub">{percentText(item.terms.commission_bps)}</span></span> : '—'}</td>
                <td data-label="A receber"><strong>{formatMoney(item.metrics.fee_due_cents)}</strong></td>
              </tr>)}</tbody>
            </table>
          </div>
          {results.data.items.some(item => !item.terms.version) && <p className="notice">Em alguns negócios a responsável ainda não definiu sua mensalidade e comissão.</p>}
        </>}
  </section>
}

/** Somente a responsável: o que cada profissional realizou no mês e a comissão dela. */
function ProfessionalCommissions({ business, session, month }: { business: Workspace; session: Session; month: string }) {
  const { protectedCall } = useAuth()
  const results = useQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'professional-results', month),
    queryFn: ({ signal }) => protectedCall(() => getProfessionalResults(business.id, month, signal)),
  })
  return <section className="professional-results" aria-labelledby="professional-results-title">
    <div className="section-heading">
      <h3 id="professional-results-title">Comissões das profissionais</h3>
      <p className="field-hint">Atendimentos realizados no mês (pela data do atendimento). A porcentagem de cada uma é definida na Equipe.</p>
    </div>
    {results.isPending ? <PendingState label="Calculando comissões…" /> : results.isError
      ? <ErrorState onRetry={() => { void results.refetch() }}><p>{errorMessage(results.error)}</p></ErrorState>
      : !results.data.items.length ? <p className="field-hint">Nenhuma profissional cadastrada.</p>
        : <div className="dense-wrap">
          <table className="dense-table result-table">
            <caption className="visually-hidden">Comissões das profissionais em {monthLabel(month)}</caption>
            <thead><tr><th scope="col">Profissional</th><th scope="col">Realizados</th><th scope="col">Faltas</th>
              <th scope="col">Receita</th><th scope="col">Comissão</th><th scope="col">A pagar</th></tr></thead>
            <tbody>{results.data.items.map(item => <tr key={item.professional_id}>
              <td className="dense-primary" data-label="Profissional">{item.name}{item.active ? '' : ' (inativa)'}</td>
              <td data-label="Realizados"><span>{item.completed}{item.unpriced > 0 && <span className="cell-sub">{item.unpriced} sem preço</span>}</span></td>
              <td data-label="Faltas">{item.no_show}</td>
              <td data-label="Receita">{formatMoney(item.revenue_cents)}</td>
              <td data-label="Comissão">{item.commission_bps ? percentText(item.commission_bps) : <Link to={`/businesses/${business.id}/team`}>Definir</Link>}</td>
              <td data-label="A pagar"><strong>{formatMoney(item.commission_cents)}</strong></td>
            </tr>)}</tbody>
            <tfoot><tr><th scope="row">Total</th><td data-label="Realizados">{results.data.totals.completed}</td><td data-label="Faltas">{results.data.totals.no_show}</td>
              <td data-label="Receita">{formatMoney(results.data.totals.revenue_cents)}</td><td />
              <td data-label="A pagar"><strong>{formatMoney(results.data.totals.commission_cents)}</strong></td></tr></tfoot>
          </table>
        </div>}
  </section>
}

/** Relatório mensal de uma organizadora, pronto para imprimir ou salvar em PDF pelo navegador. */
export function OrganizerReportPage({ business, session }: { business: Workspace; session: Session }) {
  const { protectedCall } = useAuth()
  const [params] = useSearchParams()
  const month = params.get('month') ?? ''
  const account = params.get('account') ?? ''
  const valid = isMonth(month) && isID(account)
  const report = useQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'organizer-report', account, month),
    queryFn: ({ signal }) => protectedCall(() => getOrganizerReport(business.id, account, month, signal)),
    enabled: valid,
  })
  const back = <Link className="report-back" to={`/businesses/${business.id}/results`}><Icon name="chevronLeft" />Voltar aos resultados</Link>
  if (!valid) return <section className="page-section">{back}<EmptyState title="Relatório inválido"><p>Abra o relatório pela página de resultados.</p></EmptyState></section>
  if (report.isPending) return <section className="page-section">{back}<PendingState label="Montando relatório…" /></section>
  if (report.isError) return <section className="page-section">{back}<ErrorState onRetry={() => { void report.refetch() }}><p>{errorMessage(report.error)}</p></ErrorState></section>
  const { organizer, appointments } = report.data
  const metrics = organizer.metrics
  const completed = appointments.filter(item => item.status === 'completed')
  return <section className="page-section report-page" aria-label="Relatório mensal">
    <div className="report-toolbar">
      {back}
      <button type="button" className="primary-button" onClick={() => window.print()}><Icon name="printer" />Imprimir ou salvar PDF</button>
    </div>
    <article className="report-sheet">
      <header className="report-head">
        <div>
          <p className="eyebrow">Relatório mensal da organizadora</p>
          <h1>{organizer.account_name}</h1>
          <p>{report.data.business_name} · {monthLabel(month)}</p>
        </div>
        <div className="report-due"><span>Valor do mês</span><strong>{formatMoney(metrics.fee_due_cents)}</strong></div>
      </header>
      <p className="report-breakdown">{feeBreakdown(organizer.terms, metrics)}</p>
      <dl className="report-metrics">
        <div><dt>Agendamentos criados</dt><dd>{metrics.created}</dd></div>
        <div><dt>Realizados</dt><dd>{metrics.created_completed}</dd></div>
        <div><dt>Cancelados</dt><dd>{metrics.created_canceled}</dd></div>
        <div><dt>Reativações</dt><dd>{metrics.reactivations}</dd></div>
        <div><dt>Leads (convertidos)</dt><dd>{metrics.leads_created} ({metrics.leads_converted})</dd></div>
        <div><dt>Receita gerada</dt><dd>{formatMoney(metrics.revenue_cents)}</dd></div>
        <div><dt>Receita prevista</dt><dd>{formatMoney(metrics.expected_cents)}</dd></div>
        <div><dt>Receita do negócio</dt><dd>{formatMoney(metrics.business_revenue_cents)}</dd></div>
      </dl>
      <h2>Atendimentos atribuídos ({appointments.length})</h2>
      {!appointments.length ? <p>Nenhum atendimento atribuído a ela neste mês.</p> : <table className="report-table">
        <thead><tr><th scope="col">Quando</th><th scope="col">Cliente</th><th scope="col">Serviço</th><th scope="col">Profissional</th>
          <th scope="col">Situação</th><th scope="col">Origem</th><th scope="col">Valor</th></tr></thead>
        <tbody>{appointments.map(item => <tr key={item.id}>
          <td>{longStart(item.start, report.data.timezone)}</td><td>{item.client_name}</td><td>{item.service_name}</td><td>{item.professional_name}</td>
          <td>{statusLabels[item.status]}</td><td>{item.reason === 'created' ? 'Agendou' : 'Reativação'}</td>
          <td>{item.price_cents === null ? '—' : formatMoney(item.price_cents)}</td>
        </tr>)}</tbody>
        <tfoot><tr><th scope="row" colSpan={6}>Receita dos realizados ({completed.length})</th><td>{formatMoney(metrics.revenue_cents)}</td></tr></tfoot>
      </table>}
      <footer className="report-foot">
        <p>Atribuídos: agendamentos criados por ela e retornos em até 30 dias após a reativação configurada por ela. Receita: atendimentos realizados no mês, pelo preço da reserva.</p>
        <p>Gerado em {new Intl.DateTimeFormat('pt-BR', { dateStyle: 'short', timeStyle: 'short', timeZone: report.data.timezone }).format(new Date(report.data.generated_at))}.</p>
      </footer>
    </article>
  </section>
}
