import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { businessDate } from '../api/agenda'
import { ApiError } from '../api/client'
import { listCatalog, offers, type Professional, type Service } from '../api/catalog'
import { listClients } from '../api/clients'
import {
  addToWaitlist, getWaitlist, removeFromWaitlist, waitlistUrl, type WaitlistEntry, type WaitlistOffer, type WaitlistOpening,
} from '../api/growth'
import type { Session, Workspace } from '../api/identity'
import { errorMessage, useAuth } from '../auth'
import { EmptyState, ErrorState, PendingState, Toast } from '../components/feedback'
import { Form, InputField, SelectField, SubmitButton, TextareaField } from '../components/form'
import { Icon } from '../components/Icon'
import { PageHeader } from '../components/PageHeader'
import { formatPhone, longStart, sinceText, whatsappUrl } from '../format'
import { businessQueryKey } from '../query'

function addDays(date: string, days: number) {
  const value = new Date(`${date}T12:00:00Z`)
  value.setUTCDate(value.getUTCDate() + days)
  return value.toISOString().slice(0, 10)
}
const shortDay = new Intl.DateTimeFormat('pt-BR', { day: '2-digit', month: 'short', timeZone: 'UTC' })
function dayLabel(date: string) { return shortDay.format(new Date(`${date}T12:00:00Z`)).replace('.', '') }

function failureText(error: unknown) {
  if (typeof error === 'string') return error
  if (error instanceof ApiError) {
    if (error.problem?.code === 'invalid_input') return 'Confira os dados: período de até 120 dias, a partir de hoje, e uma profissional que faça o serviço.'
    if (error.problem?.code === 'version_conflict') return 'Esta entrada mudou. Atualize a página.'
  }
  return errorMessage(error)
}

export function offerMessage(offer: WaitlistOffer, opening: WaitlistOpening, business: Workspace) {
  const first = offer.client_name.trim().split(/\s+/)[0] ?? ''
  return `Olá${first ? `, ${first}` : ''}! Abriu um horário de ${opening.service_name} com ${opening.professional_name} na ${business.name}: ` +
    `${longStart(opening.start, business.timezone)}.\n\nVocê estava na nossa lista de espera. Quem confirmar primeiro fica com a vaga: ${waitlistUrl(offer.token)}`
}

/** Lista de espera: quem quer um horário que não tinha; quando alguém cancela ou remarca, a vaga é oferecida. */
export function Waitlist({ business, session }: { business: Workspace; session: Session }) {
  const { protectedCall } = useAuth()
  const cache = useQueryClient()
  const [adding, setAdding] = useState(false)
  const [status, setStatus] = useState('')
  const key = businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'waitlist')
  const list = useQuery({ queryKey: key, queryFn: ({ signal }) => protectedCall(() => getWaitlist(business.id, signal)), refetchInterval: 60_000 })
  const openings = (list.data?.openings ?? [])
  const open = openings.filter(item => item.status === 'open')
  const filled = openings.filter(item => item.status === 'filled')
  const entries = list.data?.entries ?? []
  return <section className="waitlist-page">
    <PageHeader eyebrow="Trabalho" title="Lista de espera"
      description="Anote quem quer um horário que estava cheio. Quando uma cliente cancela ou remarca, a vaga aparece aqui com o link para oferecer pelo WhatsApp — quem confirmar primeiro fica com ela."
      action={<button type="button" className="primary-button" onClick={() => setAdding(value => !value)}><Icon name="plus" />{adding ? 'Fechar' : 'Adicionar à espera'}</button>} />
    {adding && <AddEntry business={business} session={session} onDone={async () => {
      setAdding(false); setStatus('Cliente adicionada à lista de espera.'); await cache.invalidateQueries({ queryKey: key })
    }} />}
    {list.isPending ? <PendingState label="Carregando lista de espera…" />
      : list.isError ? <ErrorState onRetry={() => { void list.refetch() }}><p>{errorMessage(list.error)}</p></ErrorState>
        : <>
          {open.length > 0 && <section className="waitlist-group" aria-labelledby="wl-open">
            <h3 id="wl-open"><span className="waitlist-dot" aria-hidden="true" />Vagas abertas agora</h3>
            <ul className="opening-list">{open.map(opening => <li key={opening.id} className="opening-card">
              <header>
                <strong>{longStart(opening.start, business.timezone)}</strong>
                <span>{opening.service_name} · {opening.professional_name} · liberado {sinceText(opening.created_at)}</span>
              </header>
              <ul className="offer-rows">{opening.offers.map(offer => <li key={offer.token}>
                <div><strong>{offer.client_name}</strong><span>{formatPhone(offer.client_phone) || 'Sem telefone'}</span></div>
                <a className="primary-button whatsapp-button" href={whatsappUrl(offer.client_phone, offerMessage(offer, opening, business))} target="_blank" rel="noreferrer">
                  <Icon name="message" />Oferecer no WhatsApp</a>
              </li>)}</ul>
            </li>)}</ul>
          </section>}
          <section className="waitlist-group" aria-labelledby="wl-entries">
            <h3 id="wl-entries">Esperando ({entries.length})</h3>
            {!entries.length ? <EmptyState title="Ninguém na espera">
              <p>Quando uma cliente pedir um horário que não tem, adicione aqui. Você será avisada no sininho quando abrir uma vaga compatível.</p>
            </EmptyState> : <ul className="waitlist-rows">{entries.map(entry => <EntryRow key={entry.id} entry={entry} business={business} session={session}
              onDone={async message => { setStatus(message); await cache.invalidateQueries({ queryKey: key }) }} />)}</ul>}
          </section>
          {filled.length > 0 && <section className="waitlist-group" aria-labelledby="wl-filled">
            <h3 id="wl-filled">Vagas preenchidas pela lista</h3>
            <ul className="waitlist-rows">{filled.map(opening => <li key={opening.id} className="waitlist-row">
              <div><strong>{longStart(opening.start, business.timezone)}</strong>
                <span>{opening.service_name} · {opening.professional_name}{opening.filled_by ? ` · ficou com ${opening.filled_by}` : ''}</span></div>
              <span className="status-badge" data-status="confirmed">Preenchida</span>
            </li>)}</ul>
          </section>}
        </>}
    {status && <Toast message={status} onDismiss={() => setStatus('')} />}
  </section>
}

function EntryRow({ entry, business, session, onDone }: { entry: WaitlistEntry; business: Workspace; session: Session; onDone: (message: string) => Promise<void> }) {
  const { protectedCall } = useAuth()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  return <li className="waitlist-row">
    <div>
      <strong>{entry.client_name}</strong>
      <span>{entry.service_name}{entry.professional_name ? ` com ${entry.professional_name}` : ' · qualquer profissional'} · {entry.earliest_date === entry.latest_date
        ? dayLabel(entry.earliest_date) : `${dayLabel(entry.earliest_date)} a ${dayLabel(entry.latest_date)}`}</span>
      {entry.note && <em>{entry.note}</em>}
      {error !== undefined && <span className="field-error" role="alert">{failureText(error)}</span>}
    </div>
    <div className="waitlist-row-actions">
      {entry.client_phone && <a className="secondary-button" href={whatsappUrl(entry.client_phone, '')} target="_blank" rel="noreferrer" aria-label={`Conversar com ${entry.client_name} no WhatsApp`}><Icon name="message" /></a>}
      <button type="button" className="secondary-button" disabled={pending} onClick={() => {
        setPending(true); setError(undefined)
        void protectedCall(() => removeFromWaitlist(business.id, entry, session.csrf_token, new AbortController().signal))
          .then(() => onDone(`${entry.client_name} saiu da lista de espera.`)).catch(setError).finally(() => setPending(false))
      }}>Remover</button>
    </div>
  </li>
}

function AddEntry({ business, session, onDone }: { business: Workspace; session: Session; onDone: () => Promise<void> }) {
  const { protectedCall } = useAuth()
  const today = businessDate(new Date(), business.timezone)
  const [search, setSearch] = useState('')
  const [clientId, setClientId] = useState('')
  const [serviceId, setServiceId] = useState('')
  const [professionalId, setProfessionalId] = useState('')
  const [from, setFrom] = useState(today)
  const [to, setTo] = useState(addDays(today, 14))
  const [note, setNote] = useState('')
  const [invalid, setInvalid] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const scope = { sessionKey: session.id, businessId: business.id }
  const clients = useQuery({
    queryKey: businessQueryKey(scope, 'waitlist-clients', search.trim()),
    queryFn: ({ signal }) => protectedCall(() => listClients(business.id, search.trim(), undefined, signal)),
  })
  const services = useQuery({
    queryKey: businessQueryKey(scope, 'waitlist-services'),
    queryFn: ({ signal }) => protectedCall(() => listCatalog('services', business.id, undefined, signal)),
  })
  const team = useQuery({
    queryKey: businessQueryKey(scope, 'waitlist-team'),
    queryFn: ({ signal }) => protectedCall(() => listCatalog('professionals', business.id, undefined, signal)),
  })
  const activeServices = (services.data?.items ?? []).filter((item): item is Service => item.active)
  const able = (team.data?.items ?? []).filter((item: Professional) => item.active && (!serviceId || offers(item, serviceId)))
  const tooLong = from && to && (Date.parse(`${to}T00:00:00Z`) - Date.parse(`${from}T00:00:00Z`)) / 86_400_000 > 120
  const badRange = !from || !to || to < from || from < today || tooLong
  return <section className="waitlist-add">
    {error !== undefined && <ErrorState focus><p>{failureText(error)}</p></ErrorState>}
    <Form legend="Adicionar à lista de espera" aria-label="Adicionar à lista de espera" noValidate pending={pending} onSubmit={() => {
      setInvalid(true)
      if (!clientId || !serviceId || badRange) return
      setPending(true); setError(undefined)
      void protectedCall(() => addToWaitlist(business.id, {
        client_id: clientId, service_id: serviceId, professional_id: professionalId, earliest_date: from, latest_date: to, note: note.trim(),
      }, session.csrf_token, new AbortController().signal)).then(onDone).catch(setError).finally(() => setPending(false))
    }}>
      <div className="waitlist-add-grid">
        <InputField label="Buscar cliente" type="search" placeholder="Nome ou telefone" value={search} onChange={event => { setSearch(event.target.value); setClientId('') }} />
        <SelectField label="Cliente" value={clientId} onChange={event => setClientId(event.target.value)}
          error={invalid && !clientId ? 'Escolha a cliente.' : undefined}
          hint={clients.data && !clients.data.items.length ? 'Nenhuma cliente encontrada. Cadastre em Clientes.' : undefined}>
          <option value="">{clients.isPending ? 'Carregando…' : 'Selecione'}</option>
          {(clients.data?.items ?? []).map(client => <option key={client.id} value={client.id}>{client.name}{client.phone ? ` · ${formatPhone(client.phone)}` : ''}</option>)}
        </SelectField>
        <SelectField label="Serviço" value={serviceId} onChange={event => { setServiceId(event.target.value); setProfessionalId('') }}
          error={invalid && !serviceId ? 'Escolha o serviço.' : undefined}>
          <option value="">Selecione</option>
          {activeServices.map(service => <option key={service.id} value={service.id}>{service.name}</option>)}
        </SelectField>
        <SelectField label="Profissional" value={professionalId} onChange={event => setProfessionalId(event.target.value)}>
          <option value="">Qualquer profissional</option>
          {able.map(person => <option key={person.id} value={person.id}>{person.name}</option>)}
        </SelectField>
        <InputField label="A partir de" type="date" min={today} value={from} onChange={event => setFrom(event.target.value)}
          error={invalid && badRange ? 'Período inválido (de hoje em diante, até 120 dias).' : undefined} />
        <InputField label="Até" type="date" min={from || today} value={to} onChange={event => setTo(event.target.value)} />
      </div>
      <TextareaField label="Observação (opcional)" rows={2} maxLength={300} placeholder="Ex.: só à tarde" value={note} onChange={event => setNote(event.target.value)} />
      <SubmitButton pending={pending} pendingLabel="Adicionando…">Adicionar à espera</SubmitButton>
    </Form>
  </section>
}
