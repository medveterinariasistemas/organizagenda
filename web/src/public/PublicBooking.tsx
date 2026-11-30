import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useParams } from 'react-router'
import { useQueries, useQuery } from '@tanstack/react-query'
import { businessDate, businessInstant } from '../api/agenda'
import { ApiError } from '../api/client'
import { createPublicBooking, getPublicAvailability, getPublicBusiness, publicSlots, validSlug, type PublicBooking as Booking, type PublicBusiness } from '../api/booking'
import { EmptyState, ErrorState, PendingState } from '../components/feedback'
import { Form, InputField, SubmitButton } from '../components/form'
import { Icon } from '../components/Icon'
import { Logo } from '../brand/Logo'
import { formatMoney, publicPhone } from '../format'
import { ContactBusiness } from './ContactBusiness'

function addDays(date: string, days: number) {
  const value = new Date(`${date}T12:00:00Z`)
  value.setUTCDate(value.getUTCDate() + days)
  return value.toISOString().slice(0, 10)
}
const weekday = new Intl.DateTimeFormat('pt-BR', { weekday: 'short', timeZone: 'UTC' })
const dayMonth = new Intl.DateTimeFormat('pt-BR', { day: '2-digit', month: 'short', timeZone: 'UTC' })
const longDay = new Intl.DateTimeFormat('pt-BR', { weekday: 'long', day: 'numeric', month: 'long', timeZone: 'UTC' })

/** Opção "Sem preferência": qualquer profissional com o horário livre. */
const ANY = 'any'
const weekdayOf = (day: string) => new Date(`${day}T12:00:00Z`).getUTCDay()

function failureText(error: unknown) {
  if (!(error instanceof ApiError)) return 'Não foi possível concluir. Verifique sua conexão e tente de novo.'
  switch (error.problem?.code) {
    case 'unavailable_time': case 'appointment_conflict': return 'Este horário acabou de ser ocupado. Escolha outro horário.'
    case 'pending_limit': return 'Você já tem pedidos aguardando confirmação. Aguarde o retorno do estabelecimento.'
    case 'rate_limited': return 'Muitos pedidos em pouco tempo. Tente novamente mais tarde.'
    case 'invalid_phone': return 'Confira o telefone com DDD.'
    case 'invalid_input': return 'Confira os dados informados.'
    case 'not_found': return 'Este link de agendamento não está mais disponível.'
    default: return 'Não foi possível enviar o pedido agora. Tente novamente em instantes.'
  }
}

export function PublicBooking() {
  const { slug = '' } = useParams()
  const valid = validSlug(slug)
  const page = useQuery({ queryKey: ['public-booking', slug], enabled: valid, retry: false, queryFn: ({ signal }) => getPublicBusiness(slug, signal) })
  useEffect(() => { document.title = page.data ? `Agendar · ${page.data.name}` : 'Agendar horário' }, [page.data])
  return <div className="public-shell">
    <header className="public-header">
      {page.data ? <><span className="public-avatar" aria-hidden="true">{page.data.name.trim().charAt(0).toLocaleUpperCase('pt-BR')}</span>
        <div><h1>{page.data.name}</h1><p>Agende seu horário online</p></div></> : <h1>Agendar horário</h1>}
    </header>
    <main className="public-main" id="conteudo">
      {!valid ? <EmptyState title="Link inválido"><p>Confira o endereço recebido do estabelecimento.</p></EmptyState>
        : page.isPending ? <PendingState label="Carregando…" />
          : page.isError ? (page.error instanceof ApiError && page.error.status === 404
            ? <EmptyState title="Agendamento indisponível"><p>Este link não está ativo. Fale diretamente com o estabelecimento.</p></EmptyState>
            : <ErrorState onRetry={() => { void page.refetch() }}><p>{failureText(page.error)}</p></ErrorState>)
            : <BookingFlow slug={slug} business={page.data} />}
    </main>
    <footer className="public-footer"><Logo tone="dark" mark={18} labelled={false} /><span>Agendamento online</span></footer>
  </div>
}

function BookingFlow({ slug, business }: { slug: string; business: PublicBusiness }) {
  const today = businessDate(new Date(), business.timezone)
  const days = useMemo(() => Array.from({ length: Math.min(business.horizon_days, 21) }, (_, index) => addDays(today, index)), [today, business.horizon_days])
  const [serviceId, setServiceId] = useState('')
  const [professionalId, setProfessionalId] = useState(business.professionals.length === 1 ? business.professionals[0]!.id : '')
  const [date, setDate] = useState(today)
  const [start, setStart] = useState('')
  // Profissional que vai atender o horário escolhido (resolvida quando a cliente não tem preferência).
  const [assigned, setAssigned] = useState('')
  const [name, setName] = useState('')
  const [phone, setPhone] = useState('')
  const [validation, setValidation] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const [done, setDone] = useState<Booking>()
  const details = useRef<HTMLDivElement>(null)
  const service = business.services.find(item => item.id === serviceId)
  // Só quem faz o serviço escolhido (lista vazia = faz todos).
  const offering = business.professionals.filter(item => !item.service_ids?.length || item.service_ids.includes(serviceId))
  const candidates = professionalId === ANY ? offering : offering.filter(item => item.id === professionalId)
  // Dias sem expediente na semana padrão ficam indisponíveis (para "sem preferência", vale qualquer profissional).
  const workdays = useMemo(() => new Set(candidates.flatMap(item => item.weekdays)), [candidates])
  const open = (day: string) => workdays.has(weekdayOf(day))
  const firstOpen = days.find(open) ?? today
  const shownDate = open(date) ? date : firstOpen
  const working = candidates.filter(item => item.weekdays.includes(weekdayOf(shownDate)))
  const availability = useQueries({
    queries: working.map(item => ({
      queryKey: ['public-booking', slug, 'availability', serviceId, item.id, shownDate], retry: false,
      enabled: Boolean(serviceId && professionalId),
      queryFn: ({ signal }: { signal: AbortSignal }) => getPublicAvailability(slug, serviceId, item.id, shownDate, signal),
    })),
  })
  const availabilityPending = availability.some(query => query.isPending)
  const availabilityError = availability.find(query => query.isError)?.error
  // Horário → primeira profissional (em ordem alfabética) livre nele.
  const slotOwners = useMemo(() => {
    const owners = new Map<string, string>()
    availability.forEach((query, index) => {
      const owner = working[index]
      if (!query.data || !owner) return
      for (const slot of publicSlots(query.data.intervals)) if (!owners.has(slot)) owners.set(slot, owner.id)
    })
    return owners
  }, [availability, working])
  const slots = [...slotOwners.keys()].sort()
  const assignedName = business.professionals.find(item => item.id === assigned)?.name
  const pick = (id: string) => { setProfessionalId(id); setStart(''); setAssigned('') }
  const refetchAvailability = () => { for (const query of availability) void query.refetch() }
  if (done) return <section className="public-card public-done" aria-label="Pedido enviado">
    <span className="public-done-icon" aria-hidden="true"><Icon name="check" /></span>
    <h2>Pedido enviado!</h2>
    <p>{done.business_name} vai confirmar seu horário. Guarde estes dados:</p>
    <dl className="public-summary">
      <div><dt>Serviço</dt><dd>{done.service_name}</dd></div>
      <div><dt>Com</dt><dd>{done.professional_name}</dd></div>
      <div><dt>Quando</dt><dd>{longDay.format(new Date(`${businessDate(new Date(done.start), done.timezone)}T12:00:00Z`))}, às {businessInstant(done.start, done.timezone).slice(11, 16)}</dd></div>
      {done.price_cents !== null && <div><dt>Valor</dt><dd>{formatMoney(done.price_cents)}</dd></div>}
    </dl>
    {done.deposit_cents !== null && <p className="notice notice--request">Este serviço pede um sinal de {formatMoney(done.deposit_cents)} para garantir o horário. O estabelecimento vai combinar o pagamento com você.</p>}
    {done.manage_token && <div className="public-manage">
      {Date.parse(done.start) - (done.cutoff_hours ?? 0) * 3_600_000 > Date.now()
        ? <p>Precisa mudar? Pelo seu link pessoal você acompanha o pedido e pode remarcar ou cancelar
          {done.cutoff_hours ? ` até ${done.cutoff_hours}h antes` : ''}. Salve-o nos favoritos.</p>
        : <p>Pelo seu link pessoal você acompanha o pedido. Como o horário é em menos de {done.cutoff_hours}h,
          para remarcar ou cancelar fale direto com {done.business_name}.</p>}
      <Link className="button-link" to={`/reserva/${done.manage_token}`}>Ver meu agendamento</Link>
      <ContactBusiness phone={done.contact_phone} message={`Olá! Acabei de pedir ${done.service_name} pelo link de agendamento.`} />
    </div>}
    <button type="button" className="secondary-button" onClick={() => { setDone(undefined); setStart(''); setAssigned(''); setServiceId('') }}>Fazer outro pedido</button>
  </section>
  return <div className="public-flow">
    <section className="public-card" aria-labelledby="passo-servico">
      <h2 id="passo-servico"><span className="public-step">1</span>Escolha o serviço</h2>
      {!business.services.length ? <p>Nenhum serviço disponível para agendamento online.</p> :
        <div className="public-options" role="radiogroup" aria-label="Serviços">
          {business.services.map(item => <button key={item.id} type="button" role="radio" aria-checked={serviceId === item.id}
            className="public-option" onClick={() => {
              setServiceId(item.id); setStart(''); setAssigned('')
              const next = business.professionals.filter(other => !other.service_ids?.length || other.service_ids.includes(item.id))
              if (professionalId !== ANY && !next.some(other => other.id === professionalId)) setProfessionalId(next.length === 1 ? next[0]!.id : '')
              else if (professionalId === ANY && next.length === 1) setProfessionalId(next[0]!.id)
            }}>
            <strong>{item.name}</strong>
            <span>{item.duration_minutes} min{item.price_cents !== null ? ` · ${formatMoney(item.price_cents)}` : ''}</span>
          </button>)}
        </div>}
    </section>
    {serviceId && <section className="public-card" aria-labelledby="passo-profissional">
      <h2 id="passo-profissional"><span className="public-step">2</span>Com quem?</h2>
      <div className="public-options public-options--compact" role="radiogroup" aria-label="Profissionais">
        {offering.length > 1 && <button type="button" role="radio" aria-checked={professionalId === ANY}
          className="public-option public-option--any" onClick={() => pick(ANY)}>
          <span className="public-avatar public-avatar--small" aria-hidden="true"><Icon name="users" /></span>
          <span className="public-option-text"><strong>Sem preferência</strong><span>Quem estiver livre no horário</span></span>
        </button>}
        {offering.map(item => <button key={item.id} type="button" role="radio" aria-checked={professionalId === item.id}
          className="public-option" onClick={() => pick(item.id)}>
          <span className="public-avatar public-avatar--small" aria-hidden="true">{item.name.trim().charAt(0).toLocaleUpperCase('pt-BR')}</span><strong>{item.name}</strong>
        </button>)}
      </div>
    </section>}
    {serviceId && professionalId && <section className="public-card" aria-labelledby="passo-horario">
      <h2 id="passo-horario"><span className="public-step">3</span>Dia e horário</h2>
      <div className="public-days" role="radiogroup" aria-label="Dias">
        {days.map(day => <button key={day} type="button" role="radio" aria-checked={shownDate === day} className="public-day"
          disabled={!open(day)} aria-label={`${longDay.format(new Date(`${day}T12:00:00Z`))}${open(day) ? '' : ', sem atendimento'}`}
          onClick={() => { setDate(day); setStart(''); setAssigned('') }}>
          <span>{day === today ? 'Hoje' : weekday.format(new Date(`${day}T12:00:00Z`)).replace('.', '')}</span>
          <strong>{dayMonth.format(new Date(`${day}T12:00:00Z`)).replace('.', '').replace(' de ', ' ')}</strong>
        </button>)}
      </div>
      {availabilityPending ? <PendingState label="Buscando horários…" /> : availabilityError
        ? <ErrorState onRetry={refetchAvailability}><p>{failureText(availabilityError)}</p></ErrorState>
        : slots.length ? <div className="public-slots" role="radiogroup" aria-label="Horários livres">
          {slots.map(slot => {
            const local = businessInstant(slot, business.timezone)
            return <button key={slot} type="button" role="radio" aria-checked={start === local} className="public-slot"
              onClick={() => { setStart(local); setAssigned(slotOwners.get(slot) ?? ''); setTimeout(() => details.current?.scrollIntoView?.({ behavior: 'smooth', block: 'start' }), 0) }}>{local.slice(11, 16)}</button>
          })}
        </div> : <p className="public-empty">Sem horários livres neste dia. Escolha outro dia.</p>}
    </section>}
    {start && assigned && service && <section className="public-card" aria-labelledby="passo-dados" ref={details}>
      <h2 id="passo-dados"><span className="public-step">4</span>Seus dados</h2>
      <p className="public-selected">{service.name}{assignedName ? ` com ${assignedName}` : ''} · {longDay.format(new Date(`${shownDate}T12:00:00Z`))}, às {start.slice(11, 16)}</p>
      {error !== undefined && <ErrorState focus><p>{failureText(error)}</p></ErrorState>}
      <Form legend="Seus dados" aria-label="Enviar pedido de agendamento" pending={pending} pendingLabel="Enviando pedido…" onSubmit={() => {
        setValidation(true)
        if (!name.trim() || publicPhone(phone).replace(/\D/g, '').length < 12) return
        setPending(true); setError(undefined)
        const controller = new AbortController()
        void createPublicBooking(slug, { service_id: serviceId, professional_id: assigned, start, name: name.trim(), phone: publicPhone(phone) }, controller.signal)
          .then(setDone).catch(failure => {
            setError(failure)
            if (failure instanceof ApiError && ['unavailable_time', 'appointment_conflict'].includes(failure.problem?.code ?? '')) { setStart(''); setAssigned(''); refetchAvailability() }
          }).finally(() => setPending(false))
      }}>
        <InputField label="Seu nome" autoComplete="name" maxLength={160} value={name} onChange={event => setName(event.target.value)}
          error={validation && !name.trim() ? 'Informe seu nome.' : undefined} />
        <InputField label="WhatsApp com DDD" type="tel" autoComplete="tel" inputMode="tel" placeholder="(27) 99999-9999" value={phone}
          onChange={event => setPhone(event.target.value)}
          error={validation && publicPhone(phone).replace(/\D/g, '').length < 12 ? 'Informe o telefone com DDD.' : undefined} />
        {service.deposit_cents !== null && <p className="field-hint">Este serviço pede sinal de {formatMoney(service.deposit_cents)}. O estabelecimento combina o pagamento depois de confirmar.</p>}
        <SubmitButton pending={pending} pendingLabel="Enviando pedido…">Pedir agendamento</SubmitButton>
        <p className="field-hint">Seu pedido fica aguardando a confirmação do estabelecimento. Seus dados são usados só para este agendamento.</p>
      </Form>
    </section>}
  </div>
}
