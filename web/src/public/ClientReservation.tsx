import { useEffect, useMemo, useState } from 'react'
import { useParams } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { businessDate, businessInstant } from '../api/agenda'
import { ApiError } from '../api/client'
import {
  cancelClientAppointment, getClientAppointment, getClientAvailability, publicSlots, rescheduleClientAppointment,
  validManageToken, type ClientAppointment,
} from '../api/booking'
import { EmptyState, ErrorState, PendingState } from '../components/feedback'
import { Icon } from '../components/Icon'
import { Logo } from '../brand/Logo'
import { formatMoney } from '../format'
import { ContactBusiness } from './ContactBusiness'

function addDays(date: string, days: number) {
  const value = new Date(`${date}T12:00:00Z`)
  value.setUTCDate(value.getUTCDate() + days)
  return value.toISOString().slice(0, 10)
}
const weekday = new Intl.DateTimeFormat('pt-BR', { weekday: 'short', timeZone: 'UTC' })
const dayMonth = new Intl.DateTimeFormat('pt-BR', { day: '2-digit', month: 'short', timeZone: 'UTC' })
const longDay = new Intl.DateTimeFormat('pt-BR', { weekday: 'long', day: 'numeric', month: 'long', timeZone: 'UTC' })

function when(instant: string, timezone: string) {
  return `${longDay.format(new Date(`${businessDate(new Date(instant), timezone)}T12:00:00Z`))}, às ${businessInstant(instant, timezone).slice(11, 16)}`
}

const statusText: Record<ClientAppointment['status'], string> = {
  scheduled: 'Aguardando confirmação', confirmed: 'Confirmado', canceled: 'Cancelado', completed: 'Realizado', no_show: 'Não compareceu',
}

function failureText(error: unknown) {
  if (!(error instanceof ApiError)) return 'Não foi possível concluir. Verifique sua conexão e tente de novo.'
  switch (error.problem?.code) {
    case 'change_window_closed': return 'O prazo para mudar pelo link já passou. Fale diretamente com o estabelecimento.'
    case 'unavailable_time': case 'appointment_conflict': return 'Este horário acabou de ser ocupado. Escolha outro horário.'
    case 'appointment_state_conflict': return 'Este agendamento não pode mais ser alterado.'
    case 'rate_limited': return 'Muitas tentativas em pouco tempo. Tente novamente mais tarde.'
    case 'not_found': return 'Este link não está mais disponível.'
    default: return 'Não foi possível concluir agora. Tente novamente em instantes.'
  }
}

/** Link pessoal da cliente: ver o horário, remarcar ou cancelar sem login. */
export function ClientReservation() {
  const { token = '' } = useParams()
  const valid = validManageToken(token)
  const cache = useQueryClient()
  const key = ['client-reservation', token]
  const reservation = useQuery({ queryKey: key, enabled: valid, retry: false, queryFn: ({ signal }) => getClientAppointment(token, signal) })
  useEffect(() => { document.title = reservation.data ? `Meu agendamento · ${reservation.data.business_name}` : 'Meu agendamento' }, [reservation.data])
  return <div className="public-shell">
    <header className="public-header">
      {reservation.data ? <><span className="public-avatar" aria-hidden="true">{reservation.data.business_name.trim().charAt(0).toLocaleUpperCase('pt-BR')}</span>
        <div><h1>{reservation.data.business_name}</h1><p>Seu agendamento</p></div></> : <h1>Meu agendamento</h1>}
    </header>
    <main className="public-main" id="conteudo">
      {!valid ? <EmptyState title="Link inválido"><p>Confira o endereço recebido do estabelecimento.</p></EmptyState>
        : reservation.isPending ? <PendingState label="Carregando…" />
          : reservation.isError ? (reservation.error instanceof ApiError && reservation.error.status === 404
            ? <EmptyState title="Agendamento não encontrado"><p>Este link não está ativo. Fale diretamente com o estabelecimento.</p></EmptyState>
            : <ErrorState onRetry={() => { void reservation.refetch() }}><p>{failureText(reservation.error)}</p></ErrorState>)
            : <Manage token={token} reservation={reservation.data} onChange={next => cache.setQueryData(key, next)}
              onStale={() => { void reservation.refetch() }} />}
    </main>
    <footer className="public-footer"><Logo tone="dark" mark={18} labelled={false} /><span>Agendamento online</span></footer>
  </div>
}

function Manage({ token, reservation, onChange, onStale }: {
  token: string; reservation: ClientAppointment; onChange: (next: ClientAppointment) => void; onStale: () => void
}) {
  const [mode, setMode] = useState<'view' | 'reschedule' | 'cancel'>('view')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const [notice, setNotice] = useState('')
  const timezone = reservation.timezone
  const change = (operation: (signal: AbortSignal) => Promise<ClientAppointment>, message: string) => {
    if (pending) return
    setPending(true); setError(undefined); setNotice('')
    void operation(new AbortController().signal)
      .then(next => { onChange(next); setMode('view'); setNotice(message) })
      .catch((failure: unknown) => {
        setError(failure)
        // Página aberta há tempo: o prazo venceu ou o horário mudou. Volta à visão atual em vez de seguir escolhendo.
        if (failure instanceof ApiError && ['change_window_closed', 'appointment_state_conflict'].includes(failure.problem?.code ?? '')) {
          setMode('view'); onStale()
        }
      }).finally(() => setPending(false))
  }
  const active = reservation.status === 'scheduled' || reservation.status === 'confirmed'
  return <div className="public-flow">
    <section className="public-card public-reservation" aria-label="Seu agendamento">
      <span className="status-badge" data-status={reservation.status}>{statusText[reservation.status]}</span>
      <h2>{reservation.service_name}</h2>
      <dl className="public-summary">
        <div><dt>Cliente</dt><dd>{reservation.client_name}</dd></div>
        <div><dt>Com</dt><dd>{reservation.professional_name}</dd></div>
        <div><dt>Quando</dt><dd>{when(reservation.start, timezone)}</dd></div>
        {reservation.price_cents !== null && <div><dt>Valor</dt><dd>{formatMoney(reservation.price_cents)}</dd></div>}
      </dl>
      {notice && <p className="notice notice--success" role="status"><Icon name="check" />{notice}</p>}
      {reservation.client_action === 'rescheduled' && reservation.status === 'scheduled' && !notice &&
        <p className="notice notice--request">Você remarcou este horário. O estabelecimento vai confirmar.</p>}
      {error !== undefined && <ErrorState focus><p>{failureText(error)}</p></ErrorState>}
      {active && reservation.can_change && mode === 'view' && <>
        <div className="public-actions">
          <button type="button" className="primary-button" onClick={() => { setMode('reschedule'); setError(undefined); setNotice('') }}><Icon name="calendar" />Remarcar</button>
          <button type="button" className="secondary-button" onClick={() => { setMode('cancel'); setError(undefined); setNotice('') }}>Cancelar agendamento</button>
        </div>
        <p className="field-hint">Você pode mudar até {when(reservation.deadline, timezone)}.</p>
      </>}
      {active && !reservation.can_change && <>
        <p className="field-hint">O prazo para remarcar ou cancelar por aqui já passou. Fale diretamente com o estabelecimento.</p>
        <ContactBusiness phone={reservation.contact_phone}
          message={`Olá! Sou ${reservation.client_name} e tenho ${reservation.service_name} marcado para ${when(reservation.start, timezone)}. Preciso falar sobre o horário.`} />
      </>}
      {active && reservation.can_change && mode === 'view' && reservation.contact_phone && <ContactBusiness phone={reservation.contact_phone}
        message={`Olá! Sou ${reservation.client_name} e tenho ${reservation.service_name} marcado para ${when(reservation.start, timezone)}.`} />}
      {mode === 'cancel' && <div className="public-confirm" role="group" aria-label="Confirmar cancelamento">
        <p>Cancelar o horário de <strong>{when(reservation.start, timezone)}</strong>? O horário fica livre para outra pessoa.</p>
        <div className="public-actions">
          <button type="button" className="danger-button" disabled={pending}
            onClick={() => change(signal => cancelClientAppointment(token, signal), 'Agendamento cancelado. O estabelecimento foi avisado.')}>
            {pending ? 'Cancelando…' : 'Sim, cancelar'}</button>
          <button type="button" className="secondary-button" disabled={pending} onClick={() => setMode('view')}>Voltar</button>
        </div>
      </div>}
    </section>
    {mode === 'reschedule' && <Reschedule token={token} reservation={reservation} pending={pending} onBack={() => setMode('view')}
      onPick={start => change(signal => rescheduleClientAppointment(token, start, signal), 'Horário remarcado. O estabelecimento vai confirmar o novo horário.')} />}
  </div>
}

function Reschedule({ token, reservation, pending, onPick, onBack }: {
  token: string; reservation: ClientAppointment; pending: boolean; onPick: (start: string) => void; onBack: () => void
}) {
  const timezone = reservation.timezone
  const today = businessDate(new Date(), timezone)
  const days = useMemo(() => Array.from({ length: 21 }, (_, index) => addDays(today, index)), [today])
  const [date, setDate] = useState(today)
  const [start, setStart] = useState('')
  const availability = useQuery({
    queryKey: ['client-reservation', token, 'availability', date], retry: false,
    queryFn: ({ signal }) => getClientAvailability(token, date, signal),
  })
  const current = Date.parse(reservation.start)
  const slots = availability.data ? publicSlots(availability.data.intervals).filter(slot => Date.parse(slot) !== current) : []
  return <section className="public-card" aria-labelledby="remarcar-titulo">
    <h2 id="remarcar-titulo"><span className="public-step"><Icon name="calendar" /></span>Escolha o novo horário</h2>
    <p className="field-hint">Mesmo serviço e mesma profissional ({reservation.professional_name}).</p>
    <div className="public-days" role="radiogroup" aria-label="Dias">
      {days.map(day => <button key={day} type="button" role="radio" aria-checked={date === day} className="public-day"
        aria-label={longDay.format(new Date(`${day}T12:00:00Z`))} onClick={() => { setDate(day); setStart('') }}>
        <span>{day === today ? 'Hoje' : weekday.format(new Date(`${day}T12:00:00Z`)).replace('.', '')}</span>
        <strong>{dayMonth.format(new Date(`${day}T12:00:00Z`)).replace('.', '').replace(' de ', ' ')}</strong>
      </button>)}
    </div>
    {availability.isPending ? <PendingState label="Buscando horários…" /> : availability.isError
      ? <ErrorState onRetry={() => { void availability.refetch() }}><p>{failureText(availability.error)}</p></ErrorState>
      : slots.length ? <div className="public-slots" role="radiogroup" aria-label="Horários livres">
        {slots.map(slot => {
          const local = businessInstant(slot, timezone)
          return <button key={slot} type="button" role="radio" aria-checked={start === local} className="public-slot"
            onClick={() => setStart(local)}>{local.slice(11, 16)}</button>
        })}
      </div> : <p className="public-empty">Sem horários livres neste dia. Escolha outro dia.</p>}
    {start && <p className="public-selected">Novo horário: {longDay.format(new Date(`${start.slice(0, 10)}T12:00:00Z`))}, às {start.slice(11, 16)}</p>}
    <div className="public-actions">
      <button type="button" className="primary-button" disabled={!start || pending} onClick={() => onPick(start)}>{pending ? 'Remarcando…' : 'Confirmar novo horário'}</button>
      <button type="button" className="secondary-button" disabled={pending} onClick={onBack}>Voltar</button>
    </div>
  </section>
}
