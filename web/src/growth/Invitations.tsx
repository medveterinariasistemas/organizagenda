import { useState } from 'react'
import { Link } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ApiError } from '../api/client'
import {
  createInvitation, endOrganizer, listInvitations, listOrganizers, respondInvitation,
  type Invitation, type InvitationAction, type InvitationDirection,
} from '../api/growth'
import { listBusinesses, type Session, type Workspace } from '../api/identity'
import { errorMessage, useAuth } from '../auth'
import { EmptyState, ErrorState, PendingState, Toast } from '../components/feedback'
import { Form, InputField, SelectField, SubmitButton, TextareaField } from '../components/form'
import { Icon } from '../components/Icon'
import { PageHeader } from '../components/PageHeader'
import { formatMoney, moneyInput, parseMoney, sinceText } from '../format'
import { businessQueryKey } from '../query'

/** "10" ou "10,5" (%) → pontos-base. */
export function parsePercent(text: string): number | null {
  const clean = text.trim().replace('%', '').replace(',', '.')
  if (!/^\d{1,3}(?:\.\d{1,2})?$/.test(clean)) return null
  const bps = Math.round(Number(clean) * 100)
  return bps <= 10000 ? bps : null
}
export function percentText(bps: number) {
  return `${(bps / 100).toLocaleString('pt-BR', { maximumFractionDigits: 2 })}%`
}
export function termsText(item: { monthly_fee_cents: number; commission_bps: number }) {
  const parts = []
  if (item.monthly_fee_cents > 0) parts.push(`${formatMoney(item.monthly_fee_cents)} por mês`)
  if (item.commission_bps > 0) parts.push(`${percentText(item.commission_bps)} do faturamento`)
  return parts.length ? parts.join(' + ') : 'Sem valor combinado'
}

const statusText: Record<Invitation['status'], string> = {
  pending: 'Aguardando resposta', accepted: 'Aceito', declined: 'Recusado', canceled: 'Cancelado', countered: 'Respondido com contraproposta',
}

function failureText(error: unknown) {
  if (typeof error === 'string') return error
  if (error instanceof ApiError) {
    switch (error.problem?.code) {
      case 'not_found': return 'Não encontramos esse login, ou ele não pode receber este convite. Confira com a pessoa.'
      case 'already_member': return 'Essa organizadora já organiza este negócio.'
      case 'invitation_state_conflict': return 'Já existe um convite pendente entre vocês, ou este convite já foi respondido.'
      case 'version_conflict': return 'O convite mudou enquanto você respondia. Atualize a página.'
      case 'invalid_input': return 'Confira os valores: mensalidade, comissão (até 100%) e a mensagem (até 500 caracteres).'
    }
  }
  return errorMessage(error)
}

/** Convites e contratação da organizadora: a dona convida ou a organizadora oferece; combinam e o acesso é liberado. */
export function Invitations({ session }: { session: Session }) {
  const { protectedCall } = useAuth()
  const cache = useQueryClient()
  const [status, setStatus] = useState('')
  const key = businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'invitations')
  const invitations = useQuery({ queryKey: key, queryFn: ({ signal }) => protectedCall(() => listInvitations(signal)), refetchInterval: 60_000 })
  const businesses = useQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'businesses'),
    queryFn: ({ signal }) => protectedCall(() => listBusinesses(signal)),
  })
  const owned = (businesses.data ?? []).filter(item => item.roles.includes('owner'))
  const refresh = async (message: string) => {
    setStatus(message)
    await cache.invalidateQueries({ queryKey: key })
    await cache.invalidateQueries({ queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'businesses') })
    await cache.invalidateQueries({ queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'notifications') })
    await cache.invalidateQueries({ predicate: query => query.queryKey.includes('organizers') })
  }
  const items = invitations.data ?? []
  const incoming = items.filter(item => item.status === 'pending' && item.incoming)
  const outgoing = items.filter(item => item.status === 'pending' && !item.incoming)
  const past = items.filter(item => item.status !== 'pending').slice(0, 20)
  return <section className="invitations-page">
    <PageHeader eyebrow="Organizadora" title="Convites e contratação"
      description={owned.length
        ? 'Convide uma organizadora para cuidar da sua agenda e do marketing, combine o valor e libere o acesso quando as duas concordarem.'
        : 'Ofereça seu serviço de organizadora a um negócio. Quando a responsável aceitar, a agenda dela aparece em “Meus negócios”.'} />
    {invitations.isPending ? <PendingState label="Carregando convites…" />
      : invitations.isError ? <ErrorState onRetry={() => { void invitations.refetch() }}><p>{errorMessage(invitations.error)}</p></ErrorState>
        : <>
          {incoming.length > 0 && <section className="invitation-group" aria-labelledby="inv-incoming">
            <h3 id="inv-incoming">Aguardando sua resposta</h3>
            <ul className="invitation-list">{incoming.map(item => <li key={item.id}>
              <InvitationCard item={item} session={session} owned={owned} onDone={refresh} />
            </li>)}</ul>
          </section>}
          <NewInvitation session={session} owned={owned} onDone={refresh} />
          {owned.length > 0 && <section className="invitation-group" aria-labelledby="inv-active">
            <h3 id="inv-active">Organizadoras dos seus negócios</h3>
            {owned.map(business => <ActiveOrganizers key={business.id} business={business} session={session} onDone={refresh} />)}
          </section>}
          {outgoing.length > 0 && <section className="invitation-group" aria-labelledby="inv-outgoing">
            <h3 id="inv-outgoing">Enviados, aguardando resposta</h3>
            <ul className="invitation-list">{outgoing.map(item => <li key={item.id}>
              <InvitationCard item={item} session={session} owned={owned} onDone={refresh} />
            </li>)}</ul>
          </section>}
          {past.length > 0 && <section className="invitation-group" aria-labelledby="inv-past">
            <h3 id="inv-past">Histórico</h3>
            <ul className="invitation-list invitation-list--past">{past.map(item => <li key={item.id}>
              <InvitationCard item={item} session={session} owned={owned} onDone={refresh} />
            </li>)}</ul>
          </section>}
          {!items.length && !owned.length && <EmptyState title="Nenhum convite ainda">
            <p>Use o formulário acima para oferecer seu serviço. Você também pode pedir para a responsável te convidar pelo seu login: <strong>{session.account.login}</strong>.</p>
          </EmptyState>}
        </>}
    {status && <Toast message={status} onDismiss={() => setStatus('')} />}
  </section>
}

function InvitationCard({ item, session, owned, onDone }: {
  item: Invitation; session: Session; owned: Workspace[]; onDone: (message: string) => Promise<void>
}) {
  const { protectedCall } = useAuth()
  const [mode, setMode] = useState<'view' | 'counter' | 'accept'>('view')
  const [fee, setFee] = useState(moneyInput(item.monthly_fee_cents))
  const [commission, setCommission] = useState(String(item.commission_bps / 100).replace('.', ','))
  const [message, setMessage] = useState('')
  const [businessId, setBusinessId] = useState(owned[0]?.id ?? '')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const iAmOwner = item.owner.id === session.account.id
  const other = iAmOwner ? item.organizer : item.owner
  const needsBusiness = item.direction === 'organizer_offer' && iAmOwner
  const act = (action: InvitationAction, message_: string) => {
    if (pending) return
    const feeCents = parseMoney(fee || '0'); const bps = parsePercent(commission || '0')
    if (action === 'counter' && (feeCents === null || bps === null)) { setError('Confira os valores: mensalidade em reais e comissão de 0 a 100%.'); return }
    setPending(true); setError(undefined)
    const terms = action === 'counter' ? { expected_version: item.version, monthly_fee_cents: feeCents ?? 0, commission_bps: bps ?? 0, message }
      : action === 'accept' && needsBusiness ? { expected_version: item.version, business_id: businessId }
        : { expected_version: item.version }
    void protectedCall(() => respondInvitation(item.id, action, terms, session.csrf_token, new AbortController().signal))
      .then(() => onDone(message_)).catch(setError).finally(() => setPending(false))
  }
  return <article className="invitation-card" data-status={item.status}>
    <header>
      <span className="invitation-avatar" aria-hidden="true"><Icon name={iAmOwner ? 'team' : 'home'} /></span>
      <div>
        <h4>{item.direction === 'owner_invite'
          ? iAmOwner ? `Convite para ${other.name}` : `${other.name} convidou você`
          : iAmOwner ? `${other.name} ofereceu o serviço de organizadora` : `Proposta para ${other.name}`}</h4>
        <p>{item.business_name ? `${item.business_name} · ` : ''}@{other.login} · {sinceText(item.created_at)}</p>
      </div>
      <span className="invitation-status">{statusText[item.status]}</span>
    </header>
    <p className="invitation-terms"><Icon name="money" />{termsText(item)}</p>
    {item.message && <blockquote className="invitation-message">{item.message}</blockquote>}
    {error !== undefined && <p className="field-error" role="alert">{failureText(error)}</p>}
    {item.status === 'pending' && item.incoming && mode === 'view' && <div className="invitation-actions">
      <button type="button" className="primary-button" disabled={pending}
        onClick={() => needsBusiness && owned.length !== 1 ? setMode('accept') : act('accept', 'Combinado! O acesso da organizadora foi liberado.')}>
        <Icon name="check" />Aceitar</button>
      <button type="button" className="secondary-button" disabled={pending} onClick={() => setMode('counter')}>Fazer contraproposta</button>
      <button type="button" className="secondary-button" disabled={pending} onClick={() => act('decline', 'Convite recusado.')}>Recusar</button>
    </div>}
    {needsBusiness && owned.length === 0 && item.status === 'pending' && item.incoming &&
      <p className="field-hint">Para aceitar, você precisa ser responsável por um negócio ativo.</p>}
    {mode === 'accept' && <div className="invitation-inline">
      <SelectField label="Para qual negócio?" value={businessId} onChange={event => setBusinessId(event.target.value)}>
        {owned.map(business => <option key={business.id} value={business.id}>{business.name}</option>)}
      </SelectField>
      <div className="invitation-actions">
        <button type="button" className="primary-button" disabled={pending || !businessId} onClick={() => act('accept', 'Combinado! O acesso da organizadora foi liberado.')}>Aceitar e liberar acesso</button>
        <button type="button" className="secondary-button" disabled={pending} onClick={() => setMode('view')}>Voltar</button>
      </div>
    </div>}
    {mode === 'counter' && <div className="invitation-inline">
      <div className="invitation-terms-fields">
        <InputField label="Mensalidade (R$)" inputMode="decimal" value={fee} onChange={event => setFee(event.target.value)} />
        <InputField label="Comissão sobre o faturamento (%)" inputMode="decimal" value={commission} onChange={event => setCommission(event.target.value)} />
      </div>
      <TextareaField label="Mensagem (opcional)" maxLength={500} rows={2} value={message} onChange={event => setMessage(event.target.value)} />
      <div className="invitation-actions">
        <button type="button" className="primary-button" disabled={pending} onClick={() => act('counter', 'Contraproposta enviada.')}>Enviar contraproposta</button>
        <button type="button" className="secondary-button" disabled={pending} onClick={() => setMode('view')}>Voltar</button>
      </div>
    </div>}
    {item.status === 'pending' && !item.incoming && <div className="invitation-actions">
      <button type="button" className="secondary-button" disabled={pending} onClick={() => act('cancel', 'Convite cancelado.')}>Cancelar convite</button>
    </div>}
  </article>
}

function NewInvitation({ session, owned, onDone }: { session: Session; owned: Workspace[]; onDone: (message: string) => Promise<void> }) {
  const { protectedCall } = useAuth()
  const [direction, setDirection] = useState<InvitationDirection>(owned.length ? 'owner_invite' : 'organizer_offer')
  const [businessId, setBusinessId] = useState(owned[0]?.id ?? '')
  const [login, setLogin] = useState('')
  const [fee, setFee] = useState('')
  const [commission, setCommission] = useState('')
  const [message, setMessage] = useState('')
  const [invalid, setInvalid] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const effective = owned.length ? direction : 'organizer_offer'
  const feeCents = parseMoney(fee || '0')
  const bps = parsePercent(commission || '0')
  return <section className="invitation-group invitation-new" aria-labelledby="inv-new">
    <h3 id="inv-new">{effective === 'owner_invite' ? 'Convidar uma organizadora' : 'Oferecer meu serviço'}</h3>
    {error !== undefined && <ErrorState focus><p>{failureText(error)}</p></ErrorState>}
    <Form legend="Novo convite" aria-label="Novo convite" noValidate pending={pending} onSubmit={() => {
      setInvalid(true)
      if (!login.trim() || feeCents === null || bps === null || (effective === 'owner_invite' && !businessId)) return
      setPending(true); setError(undefined)
      void protectedCall(() => createInvitation({
        direction: effective, business_id: effective === 'owner_invite' ? businessId : '', counterpart_login: login.trim().toLowerCase(),
        monthly_fee_cents: feeCents, commission_bps: bps, message: message.trim(),
      }, session.csrf_token, new AbortController().signal)).then(async () => {
        setLogin(''); setMessage(''); setInvalid(false)
        await onDone(effective === 'owner_invite' ? 'Convite enviado. Quando a organizadora aceitar, o acesso é liberado.' : 'Proposta enviada para a responsável.')
      }).catch(setError).finally(() => setPending(false))
    }}>
      {owned.length > 0 && <SelectField label="O que você quer fazer?" value={direction} onChange={event => setDirection(event.target.value === 'organizer_offer' ? 'organizer_offer' : 'owner_invite')}>
        <option value="owner_invite">Convidar uma organizadora para meu negócio</option>
        <option value="organizer_offer">Oferecer meu serviço de organizadora a outro negócio</option>
      </SelectField>}
      {effective === 'owner_invite' && owned.length > 1 && <SelectField label="Negócio" value={businessId} onChange={event => setBusinessId(event.target.value)}>
        {owned.map(business => <option key={business.id} value={business.id}>{business.name}</option>)}
      </SelectField>}
      <InputField label={effective === 'owner_invite' ? 'Login da organizadora' : 'Login da responsável pelo negócio'} autoComplete="off" value={login}
        onChange={event => setLogin(event.target.value)} hint="A pessoa precisa ter uma conta. Peça o login dela."
        error={invalid && !login.trim() ? 'Informe o login.' : undefined} />
      <div className="invitation-terms-fields">
        <InputField label="Mensalidade (R$)" inputMode="decimal" placeholder="0,00" value={fee} onChange={event => setFee(event.target.value)}
          error={invalid && feeCents === null ? 'Valor inválido.' : undefined} />
        <InputField label="Comissão sobre o faturamento (%)" inputMode="decimal" placeholder="0" value={commission} onChange={event => setCommission(event.target.value)}
          error={invalid && bps === null ? 'Use de 0 a 100.' : undefined} />
      </div>
      <TextareaField label="Mensagem (opcional)" maxLength={500} rows={3} value={message} onChange={event => setMessage(event.target.value)}
        placeholder={effective === 'owner_invite' ? 'Ex.: Preciso de ajuda para confirmar os horários e chamar clientes sumidas.' : 'Ex.: Organizo agendas há 3 anos, cuido das confirmações e da prospecção.'} />
      <SubmitButton pending={pending} pendingLabel="Enviando…">{effective === 'owner_invite' ? 'Enviar convite' : 'Enviar proposta'}</SubmitButton>
    </Form>
    <p className="field-hint">Seu login para receber convites: <strong>{session.account.login}</strong></p>
  </section>
}

function ActiveOrganizers({ business, session, onDone }: { business: Workspace; session: Session; onDone: (message: string) => Promise<void> }) {
  const { protectedCall } = useAuth()
  const cache = useQueryClient()
  const [confirming, setConfirming] = useState<string>()
  const [error, setError] = useState<unknown>()
  const key = businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'organizers')
  const organizers = useQuery({ queryKey: key, queryFn: ({ signal }) => protectedCall(() => listOrganizers(business.id, signal)) })
  return <div className="organizer-block">
    <h4>{business.name}</h4>
    {organizers.isPending ? <PendingState label="Carregando…" />
      : organizers.isError ? <p className="field-error">{errorMessage(organizers.error)}</p>
        : !organizers.data.length ? <p className="field-hint">Nenhuma organizadora contratada.</p>
          : <ul className="organizer-rows">{organizers.data.map(person => <li key={person.id}>
            <div><strong>{person.name}</strong><span>@{person.login} · {termsText(person)}</span></div>
            {confirming === person.id ? <div className="invitation-actions">
              <button type="button" className="danger-button" onClick={() => {
                setError(undefined)
                void protectedCall(() => endOrganizer(business.id, person.id, session.csrf_token, new AbortController().signal))
                  .then(async () => { setConfirming(undefined); await cache.invalidateQueries({ queryKey: key }); await onDone(`${person.name} não organiza mais ${business.name}.`) })
                  .catch(setError)
              }}>Confirmar encerramento</button>
              <button type="button" className="secondary-button" onClick={() => setConfirming(undefined)}>Voltar</button>
            </div> : <button type="button" className="secondary-button" onClick={() => setConfirming(person.id)}>Encerrar contrato</button>}
          </li>)}</ul>}
    {error !== undefined && <p className="field-error" role="alert">{failureText(error)}</p>}
    <Link className="field-hint" to={`/businesses/${business.id}/results`}>Ver resultados e relatório da organizadora</Link>
  </div>
}
