import { useState } from 'react'
import { Link } from 'react-router'
import { useQueries, useQuery } from '@tanstack/react-query'
import { listCatalog } from '../api/catalog'
import { listClients } from '../api/clients'
import { getWeek } from '../api/availability'
import { getBookingLink } from '../api/booking'
import type { Session, Workspace } from '../api/identity'
import { useAuth } from '../auth'
import { businessQueryKey } from '../query'
import { Icon } from '../components/Icon'

function dismissedKey(businessId: string) { return `organizei:primeiros-passos:${businessId}` }
function readDismissed(businessId: string) {
  try { return window.localStorage.getItem(dismissedKey(businessId)) === '1' } catch { return false }
}

/**
 * Passo a passo de primeiro acesso para a responsável. Só aparece enquanto
 * faltar algum passo e some de vez quando tudo estiver pronto ou for dispensado.
 */
export function SetupGuide({ business, session }: { business: Workspace; session: Session }) {
  const { protectedCall } = useAuth()
  const [dismissed, setDismissed] = useState(() => readDismissed(business.id))
  const key = (...parts: unknown[]) => businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'setup', ...parts)
  const enabled = !dismissed
  const team = useQuery({ queryKey: key('team'), enabled, queryFn: ({ signal }) => protectedCall(() => listCatalog('professionals', business.id, undefined, signal)) })
  const services = useQuery({ queryKey: key('services'), enabled, queryFn: ({ signal }) => protectedCall(() => listCatalog('services', business.id, undefined, signal)) })
  const clients = useQuery({ queryKey: key('clients'), enabled, queryFn: ({ signal }) => protectedCall(() => listClients(business.id, '', undefined, signal)) })
  const booking = useQuery({ queryKey: key('booking'), enabled, queryFn: ({ signal }) => protectedCall(() => getBookingLink(business.id, signal)) })
  // O passo de horários conta como feito se qualquer profissional ativa tiver expediente
  // (até 10 consultadas), não só a primeira da lista.
  const active = (team.data?.items ?? []).filter(item => item.active).slice(0, 10)
  const weeks = useQueries({
    queries: active.map(item => ({
      queryKey: key('week', item.id), enabled,
      queryFn: ({ signal }: { signal: AbortSignal }) => protectedCall(() => getWeek(business.id, item.id, signal)),
    })),
  })
  const hoursDone = weeks.some(week => Boolean(week.data?.intervals.length))
  if (dismissed || !team.isSuccess || !services.isSuccess || !clients.isSuccess || !booking.isSuccess || (!hoursDone && weeks.some(week => !week.isSuccess))) return null
  const base = `/businesses/${business.id}`
  const steps = [
    { done: team.data.items.some(item => item.active), label: 'Cadastre a equipe', hint: 'Quem atende no negócio.', to: `${base}/team` },
    { done: services.data.items.some(item => item.active), label: 'Cadastre os serviços', hint: 'Nome e duração de cada serviço.', to: `${base}/services` },
    { done: hoursDone, label: 'Defina os horários de atendimento', hint: 'Os dias e horários da semana padrão.', to: `${base}/availability` },
    { done: clients.data.items.length > 0, label: 'Cadastre a primeira cliente', hint: 'Ou crie direto ao agendar.', to: `${base}/clients/new` },
    { done: booking.data.enabled, label: 'Ative o link de agendamento', hint: 'As clientes marcam sozinhas, 24 horas por dia.', to: `${base}/booking` },
  ]
  const done = steps.filter(step => step.done).length
  if (done === steps.length) return null
  return <section className="setup-guide" aria-label="Primeiros passos">
    <header>
      <div>
        <h3>Primeiros passos</h3>
        <p>{done} de {steps.length} concluídos. Complete para começar a agendar.</p>
      </div>
      <button type="button" className="setup-dismiss" onClick={() => {
        try { window.localStorage.setItem(dismissedKey(business.id), '1') } catch { /* armazenamento indisponível */ }
        setDismissed(true)
      }}>Dispensar</button>
    </header>
    <div className="setup-progress" aria-hidden="true"><span style={{ width: `${(done / steps.length) * 100}%` }} /></div>
    <ol>{steps.map(step => <li key={step.label} className={step.done ? 'is-done' : ''}>
      <span className="setup-check" aria-hidden="true">{step.done ? <Icon name="check" /> : null}</span>
      {step.done ? <span><strong>{step.label}</strong><span className="visually-hidden"> (concluído)</span></span>
        : <Link to={step.to}><strong>{step.label}</strong><span>{step.hint}</span></Link>}
    </li>)}</ol>
    <p className="setup-extra"><Icon name="mail" /><span>CRM, campanhas e lembretes pelo WhatsApp são feitos pela organizadora de agendas. <Link to="/convites">Convide uma organizadora</Link>.</span></p>
  </section>
}
