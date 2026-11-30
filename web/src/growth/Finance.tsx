import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { businessDate } from '../api/agenda'
import { downloadFinance, getFinance, type FinanceGroup } from '../api/growth'
import type { Session, Workspace } from '../api/identity'
import { errorMessage, useAuth } from '../auth'
import { ErrorState, PendingState } from '../components/feedback'
import { InputField } from '../components/form'
import { Icon } from '../components/Icon'
import { PageHeader } from '../components/PageHeader'
import { dayText, formatMoney } from '../format'
import { businessQueryKey } from '../query'

const monthName = new Intl.DateTimeFormat('pt-BR', { month: 'long', year: 'numeric', timeZone: 'UTC' })
const monthShort = new Intl.DateTimeFormat('pt-BR', { month: 'short', timeZone: 'UTC' })
const dayShort = new Intl.DateTimeFormat('pt-BR', { weekday: 'short', day: '2-digit', timeZone: 'UTC' })
export function monthLabel(month: string) {
  const text = monthName.format(new Date(`${month}-15T12:00:00Z`))
  return text.charAt(0).toLocaleUpperCase('pt-BR') + text.slice(1)
}
export function shiftMonth(month: string, delta: number) {
  const [year, value] = month.split('-').map(Number) as [number, number]
  const date = new Date(Date.UTC(year, value - 1 + delta, 15))
  return date.toISOString().slice(0, 7)
}

/** Valor em destaque: "R$" mais claro, reais grandes e centavos pequenos. */
function BigMoney({ cents }: { cents: number }) {
  const negative = cents < 0
  const abs = Math.abs(cents)
  return <span className="big-money"><span className="big-money-currency">{negative ? '−R$' : 'R$'}</span>
    <span className="big-money-units">{Math.floor(abs / 100).toLocaleString('pt-BR')}</span>
    <span className="big-money-cents">,{String(abs % 100).padStart(2, '0')}</span></span>
}

/** Variação contra o mês anterior, em %; sem base de comparação, nada. */
function Trend({ now, before }: { now: number; before: number | undefined }) {
  if (!before) return null
  const change = Math.round(((now - before) / before) * 100)
  const tone = change > 0 ? 'up' : change < 0 ? 'down' : 'flat'
  return <span className="trend-chip" data-tone={tone} title="Comparado ao mês anterior">
    {change > 0 ? '↗' : change < 0 ? '↘' : '→'} {Math.abs(change)}%<span className="visually-hidden"> em relação ao mês anterior</span></span>
}

function Groups({ title, items }: { title: string; items: FinanceGroup[] }) {
  const max = Math.max(1, ...items.map(item => item.revenue_cents))
  return <section className="finance-card" aria-label={title}>
    <h3>{title}</h3>
    {!items.length ? <p className="field-hint">Nada concluído neste mês.</p>
      : <ul className="finance-bars">{items.map(item => <li key={item.id}>
        <span className="finance-bar-label">{item.name}<small>{item.completed} {item.completed === 1 ? 'atendimento' : 'atendimentos'}</small></span>
        <span className="finance-bar-track" aria-hidden="true"><span style={{ width: `${(item.revenue_cents / max) * 100}%` }} /></span>
        <strong>{formatMoney(item.revenue_cents)}</strong>
      </li>)}</ul>}
  </section>
}

/** Financeiro simples (só a responsável): receita por dia e por mês, sinais recebidos e planilha. */
export function Finance({ business, session }: { business: Workspace; session: Session }) {
  const { protectedCall } = useAuth()
  const current = businessDate(new Date(), business.timezone).slice(0, 7)
  const [month, setMonth] = useState(current)
  const [exporting, setExporting] = useState(false)
  const [exportError, setExportError] = useState<unknown>()
  const finance = useQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'finance', month),
    queryFn: ({ signal }) => protectedCall(() => getFinance(business.id, month, signal)),
  })
  const data = finance.data
  const activeDays = data?.days.filter(day => day.revenue_cents || day.expected_cents || day.deposits_cents || day.completed || day.no_show || day.canceled) ?? []
  const maxDay = Math.max(1, ...(data?.days.map(day => Math.max(day.revenue_cents, day.expected_cents)) ?? [1]))
  const maxMonth = Math.max(1, ...(data?.months.map(item => item.revenue_cents) ?? [1]))
  const previous = data?.months.find(item => item.month === shiftMonth(month, -1))
  return <section className="finance-page">
    <PageHeader title="Financeiro"
      description="Quanto entrou com os atendimentos realizados, o que ainda está previsto e os sinais recebidos. Os valores vêm do preço de cada serviço."
      action={<button type="button" className="secondary-button" disabled={exporting} onClick={() => {
        setExporting(true); setExportError(undefined)
        void protectedCall(() => downloadFinance(business.id, month, new AbortController().signal)).catch(setExportError).finally(() => setExporting(false))
      }}><Icon name="download" />{exporting ? 'Gerando…' : 'Exportar planilha'}</button>} />
    <div className="finance-toolbar">
      <div className="period-pills" role="group" aria-label="Período">
        <button type="button" aria-pressed={month === current} onClick={() => setMonth(current)}>Este mês</button>
        <button type="button" aria-pressed={month === shiftMonth(current, -1)} onClick={() => setMonth(shiftMonth(current, -1))}>Mês passado</button>
      </div>
      <div className="month-stepper">
        <button type="button" className="secondary-button" aria-label="Mês anterior" onClick={() => setMonth(value => shiftMonth(value, -1))}><Icon name="chevronLeft" /></button>
        <strong className="finance-month">{monthLabel(month)}</strong>
        <button type="button" className="secondary-button" aria-label="Próximo mês" onClick={() => setMonth(value => shiftMonth(value, 1))}><Icon name="chevronRight" /></button>
      </div>
      <InputField label="Outro mês" type="month" value={month} max={shiftMonth(current, 12)} onChange={event => { if (/^\d{4}-\d{2}$/.test(event.target.value)) setMonth(event.target.value) }} />
    </div>
    {exportError !== undefined && <p className="field-error" role="alert">{errorMessage(exportError)}</p>}
    {finance.isPending ? <PendingState label="Calculando…" />
      : finance.isError ? <ErrorState onRetry={() => { void finance.refetch() }}><p>{errorMessage(finance.error)}</p></ErrorState>
        : data && <>
          <dl className="finance-hero">
            <div>
              <div className="finance-hero-text">
                <dt>Receita realizada</dt>
                <dd><BigMoney cents={data.totals.revenue_cents} /><Trend now={data.totals.revenue_cents} before={previous?.revenue_cents} /></dd>
                <small>{data.totals.completed} {data.totals.completed === 1 ? 'atendimento concluído' : 'atendimentos concluídos'}</small>
              </div>
              <span className="finance-hero-icon" data-tone="solid" aria-hidden="true"><Icon name="money" /></span>
            </div>
            <div>
              <div className="finance-hero-text">
                <dt>Ainda previsto</dt>
                <dd><BigMoney cents={data.totals.expected_cents} /></dd>
                <small>Agendados e confirmados do mês</small>
              </div>
              <span className="finance-hero-icon" aria-hidden="true"><Icon name="calendar" /></span>
            </div>
          </dl>
          <dl className="finance-stats">
            <div><dt>Atendimentos</dt><dd>{data.totals.completed}</dd></div>
            <div><dt>Sinais recebidos</dt><dd>{formatMoney(data.totals.deposits_cents)}</dd><small>{data.pending_deposit_cents ? `${formatMoney(data.pending_deposit_cents)} a receber` : 'Nenhum sinal pendente'}</small></div>
            <div><dt>Ticket médio</dt><dd>{formatMoney(data.ticket_cents)}</dd></div>
            <div><dt>Faltas</dt><dd>{data.totals.no_show}</dd></div>
            <div><dt>Cancelamentos</dt><dd>{data.totals.canceled}</dd></div>
          </dl>
          {data.unpriced > 0 && <p className="notice">{data.unpriced} {data.unpriced === 1 ? 'atendimento concluído não tem' : 'atendimentos concluídos não têm'} preço no serviço e não {data.unpriced === 1 ? 'entrou' : 'entraram'} na receita. Cadastre o preço em Serviços.</p>}
          <div className="finance-grid">
            <section className="finance-card finance-card--wide" aria-label="Receita por dia">
              <div className="finance-card-head">
                <h3><Icon name="trend" />Receita por dia</h3>
                <span className="chart-legend" aria-hidden="true"><span data-kind="done" />Realizado<span data-kind="expected" />Previsto</span>
              </div>
              {!activeDays.length ? <p className="field-hint">Nenhum movimento neste mês.</p>
                : <><div className="day-chart" aria-hidden="true">
                  {data.days.map((day, index) => <div className="day-chart-col" key={day.date}>
                    <span className="day-chart-bar" data-kind="expected" style={{ height: `${(Math.max(day.revenue_cents, day.expected_cents) / maxDay) * 100}%` }} />
                    <span className="day-chart-bar" data-kind="done" style={{ height: `${(day.revenue_cents / maxDay) * 100}%` }} />
                    {(index === 0 || (index + 1) % 5 === 0) && <span className="day-chart-label">{day.date.slice(8, 10)}/{day.date.slice(5, 7)}</span>}
                  </div>)}
                </div>
                <details className="finance-details"><summary>Ver detalhes por dia</summary><div className="finance-table-wrap"><table className="finance-table">
                  <thead><tr><th scope="col">Dia</th><th scope="col">Realizado</th><th scope="col" className="finance-col-bar"><span className="visually-hidden">Gráfico</span></th><th scope="col">Previsto</th><th scope="col">Sinais</th><th scope="col">Atend.</th></tr></thead>
                  <tbody>{activeDays.map(day => <tr key={day.date}>
                    <th scope="row">{dayShort.format(new Date(`${day.date}T12:00:00Z`)).replace('.', '')}</th>
                    <td>{formatMoney(day.revenue_cents)}</td>
                    <td className="finance-col-bar"><span className="finance-day-bar" aria-hidden="true">
                      <span data-kind="done" style={{ width: `${(day.revenue_cents / maxDay) * 100}%` }} />
                      <span data-kind="expected" style={{ width: `${(day.expected_cents / maxDay) * 100}%` }} />
                    </span></td>
                    <td>{day.expected_cents ? formatMoney(day.expected_cents) : '—'}</td>
                    <td>{day.deposits_cents ? formatMoney(day.deposits_cents) : '—'}</td>
                    <td>{day.completed}{day.no_show ? <small> · {day.no_show} falta{day.no_show > 1 ? 's' : ''}</small> : null}</td>
                  </tr>)}</tbody>
                  <tfoot><tr><th scope="row">Total</th><td>{formatMoney(data.totals.revenue_cents)}</td><td className="finance-col-bar" /><td>{formatMoney(data.totals.expected_cents)}</td><td>{formatMoney(data.totals.deposits_cents)}</td><td>{data.totals.completed}</td></tr></tfoot>
                </table></div></details></>}
            </section>
            <section className="finance-card" aria-label="Últimos 12 meses">
              <h3>Últimos 12 meses</h3>
              <ol className="finance-months">{data.months.map(item => <li key={item.month} data-current={item.month === month || undefined}>
                <button type="button" onClick={() => setMonth(item.month)} aria-label={`${monthLabel(item.month)}: ${formatMoney(item.revenue_cents)}`}>
                  <span className="finance-month-bar" aria-hidden="true"><span style={{ height: `${Math.max(2, (item.revenue_cents / maxMonth) * 100)}%` }} /></span>
                  <span className="finance-month-label">{monthShort.format(new Date(`${item.month}-15T12:00:00Z`)).replace('.', '')}</span>
                </button>
              </li>)}</ol>
            </section>
            <Groups title="Por serviço" items={data.services} />
            <Groups title="Por profissional" items={data.professionals} />
            <section className="finance-card" aria-label="Sinais recebidos">
              <h3>Sinais recebidos</h3>
              {!data.deposits.length ? <p className="field-hint">Nenhum sinal registrado neste mês.</p>
                : <ul className="finance-deposits">{data.deposits.map(item => <li key={item.appointment_id}>
                  <div><strong>{item.client_name}</strong><span>{item.service_name} · {dayText(item.start, data.timezone)}</span></div>
                  <strong>{formatMoney(item.amount_cents)}</strong>
                </li>)}</ul>}
            </section>
          </div>
        </>}
  </section>
}
