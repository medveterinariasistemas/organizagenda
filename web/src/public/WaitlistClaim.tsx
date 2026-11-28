import { useEffect, useState } from 'react'
import { useParams } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { businessDate, businessInstant } from '../api/agenda'
import { ApiError } from '../api/client'
import { claimWaitlist, getWaitlistClaim, type WaitlistClaim as Claim } from '../api/growth'
import { EmptyState, ErrorState, PendingState } from '../components/feedback'
import { Icon } from '../components/Icon'
import { Logo } from '../brand/Logo'

const longDay = new Intl.DateTimeFormat('pt-BR', { weekday: 'long', day: 'numeric', month: 'long', timeZone: 'UTC' })
function when(instant: string, timezone: string) {
  return `${longDay.format(new Date(`${businessDate(new Date(instant), timezone)}T12:00:00Z`))}, às ${businessInstant(instant, timezone).slice(11, 16)}`
}

function failureText(error: unknown) {
  if (!(error instanceof ApiError)) return 'Não foi possível concluir. Verifique sua conexão e tente de novo.'
  switch (error.problem?.code) {
    case 'opening_taken': return 'Que pena: outra pessoa confirmou este horário antes. Fale com o estabelecimento para encontrar outro.'
    case 'rate_limited': return 'Muitas tentativas em pouco tempo. Tente novamente mais tarde.'
    case 'not_found': return 'Este link não está mais disponível.'
    default: return 'Não foi possível concluir agora. Tente novamente em instantes.'
  }
}

/** Link enviado a quem estava na lista de espera: quem confirmar primeiro fica com o horário. */
export function WaitlistClaim() {
  const { token = '' } = useParams()
  const valid = /^[a-z0-9]{24}$/.test(token)
  const cache = useQueryClient()
  const key = ['waitlist-claim', token]
  const claim = useQuery({ queryKey: key, enabled: valid, retry: false, queryFn: ({ signal }) => getWaitlistClaim(token, signal) })
  useEffect(() => { document.title = claim.data ? `Horário disponível · ${claim.data.business_name}` : 'Horário disponível' }, [claim.data])
  return <div className="public-shell">
    <header className="public-header">
      {claim.data ? <><span className="public-avatar" aria-hidden="true">{claim.data.business_name.trim().charAt(0).toLocaleUpperCase('pt-BR')}</span>
        <div><h1>{claim.data.business_name}</h1><p>Lista de espera</p></div></> : <h1>Horário disponível</h1>}
    </header>
    <main className="public-main" id="conteudo">
      {!valid ? <EmptyState title="Link inválido"><p>Confira o endereço recebido do estabelecimento.</p></EmptyState>
        : claim.isPending ? <PendingState label="Carregando…" />
          : claim.isError ? (claim.error instanceof ApiError && claim.error.status === 404
            ? <EmptyState title="Link não encontrado"><p>Este link não está ativo. Fale diretamente com o estabelecimento.</p></EmptyState>
            : <ErrorState onRetry={() => { void claim.refetch() }}><p>{failureText(claim.error)}</p></ErrorState>)
            : <Offer token={token} claim={claim.data} onChange={next => cache.setQueryData(key, next)} />}
    </main>
    <footer className="public-footer"><Logo tone="dark" mark={18} labelled={false} /><span>Agendamento online</span></footer>
  </div>
}

function Offer({ token, claim, onChange }: { token: string; claim: Claim; onChange: (next: Claim) => void }) {
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const first = claim.client_first_name
  return <div className="public-flow">
    <section className="public-card public-reservation" aria-label="Horário oferecido">
      {claim.state === 'open' && <span className="status-badge" data-status="scheduled">Disponível agora</span>}
      {claim.state === 'booked' && <span className="status-badge" data-status="confirmed">Reservado para você</span>}
      {(claim.state === 'taken' || claim.state === 'expired') && <span className="status-badge" data-status="canceled">{claim.state === 'taken' ? 'Já ocupado' : 'Expirado'}</span>}
      <h2>{claim.state === 'booked' ? `Pronto${first ? `, ${first}` : ''}! O horário é seu.` : `Olá${first ? `, ${first}` : ''}! Abriu uma vaga.`}</h2>
      <dl className="public-summary">
        <div><dt>Serviço</dt><dd>{claim.service_name}</dd></div>
        <div><dt>Com</dt><dd>{claim.professional_name}</dd></div>
        <div><dt>Quando</dt><dd>{when(claim.start, claim.timezone)}</dd></div>
      </dl>
      {error !== undefined && <p className="notice" role="alert">{failureText(error)}</p>}
      {claim.state === 'open' && <>
        <p className="field-hint">Esta vaga foi enviada para quem estava na lista de espera. Quem confirmar primeiro fica com ela.</p>
        <div className="public-actions">
          <button type="button" className="primary-button" disabled={pending} onClick={() => {
            setPending(true); setError(undefined)
            void claimWaitlist(token, new AbortController().signal).then(onChange).catch((failure: unknown) => {
              setError(failure)
              if (failure instanceof ApiError && failure.problem?.code === 'opening_taken') onChange({ ...claim, state: 'taken' })
            }).finally(() => setPending(false))
          }}><Icon name="check" />{pending ? 'Reservando…' : 'Quero este horário'}</button>
        </div>
      </>}
      {claim.state === 'booked' && <>
        <p className="notice notice--success" role="status"><Icon name="check" />Agendamento feito. O estabelecimento já vê na agenda.</p>
        {claim.manage_token && <div className="public-actions">
          <a className="secondary-button" href={`/reserva/${claim.manage_token}`}>Ver, remarcar ou cancelar</a>
        </div>}
      </>}
      {claim.state === 'taken' && <p className="field-hint">{error === undefined ? 'Outra pessoa confirmou este horário antes. Você continua na lista de espera para as próximas vagas.' : 'Você continua na lista de espera para as próximas vagas.'}</p>}
      {claim.state === 'expired' && <p className="field-hint">Este horário já passou ou foi fechado. Você continua na lista de espera.</p>}
    </section>
  </div>
}
