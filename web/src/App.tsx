import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Navigate, Link, Route, Routes, useLocation, useNavigate, useParams } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { EmptyState, ErrorState, PendingState } from './components/feedback'
import { Form, InputField, SelectField, SubmitButton } from './components/form'
import { AuthProvider, errorMessage, publicPaths, useAuth } from './auth'
import { ApiError } from './api/client'
import { Catalog } from './catalog/Catalog'
import { ClientPage, Clients } from './clients/Clients'
import { CRM } from './crm/CRM'
import type { CatalogKind } from './api/catalog'
import { listBusinesses, type Workspace as WorkspaceAccess, type Session } from './api/identity'
import { businessQueryKey, clearBusinessContext } from './query'
import { Administration } from './administration/Administration'
import { Availability } from './availability/Availability'
import { Agenda } from './agenda/Agenda'
import { WhatsApp } from './messaging/WhatsApp'
import { Campaigns } from './messaging/Campaigns'
import { Reactivation } from './messaging/Reactivation'
import { Messages } from './messaging/Messages'
import { BookingLink } from './booking/BookingLink'
import { OrganizerOnly } from './growth/OrganizerOnly'
import { getOverview, type BusinessOverview } from './api/overview'
import { nextLabel } from './format'
import { Icon, type IconName } from './components/Icon'
import { BrandPitch, Logo } from './brand/Logo'
import { Leads } from './prospecting/Leads'
import { MyResults, OrganizerReportPage, OrganizerResults } from './results/Results'
import { NotificationBell } from './components/Notifications'
import { PageTitleSlot } from './components/PageHeader'
import { Signup } from './growth/Signup'
import { Invitations } from './growth/Invitations'
import { Waitlist } from './growth/Waitlist'
import { Finance } from './growth/Finance'
import { listInvitations } from './api/growth'

function Failure({ error, retry }: { error: unknown; retry?: () => void }) {
  return <ErrorState focus {...(error instanceof ApiError && error.requestId ? { requestId: error.requestId } : {})}
    {...(retry ? { onRetry: retry } : {})}><p>{errorMessage(error)}</p></ErrorState>
}

function Login({ name, setName }: { name: string; setName: (name: string) => void }) {
  const { state, login, emailLogin, provider } = useAuth()
  const [password, setPassword] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const [forgot, setForgot] = useState(false)
  const email = provider === 'supabase'
  if (forgot) return <ForgotPassword initial={name} onBack={() => setForgot(false)} />
  return <div className="auth-layout">
    <aside className="auth-story">
      <BrandPitch tone="light" />
    </aside>
    <section className="identity-panel" aria-labelledby="login-title">
    <div className="auth-pitch-compact"><BrandPitch tone="dark" /></div>
    <h1 id="login-title">Entre na sua conta</h1>
    <p>{email ? 'Use seu e-mail e senha.' : 'Use seu login e senha.'}</p>
    {state.status === 'signed-out' && state.message && <p role="status" className="notice">{state.message}</p>}
    {error !== undefined && <ErrorState focus {...(error instanceof ApiError && error.requestId ? { requestId: error.requestId } : {})}>
      <p>{errorMessage(error, true)}</p>
    </ErrorState>}
    {provider === null ? <PendingState label="Preparando o acesso…" /> : <Form legend="Acesso restrito" aria-label="Entrar na conta" pending={pending} pendingLabel="Confirmando acesso…"
      onSubmit={() => {
        setPending(true); setError(undefined)
        void (email ? emailLogin(name, password) : login(name, password)).catch(setError).finally(() => { setPassword(''); setPending(false) })
      }}>
      {email
        ? <InputField label="E-mail" name="email" type="email" autoComplete="email" required value={name} onChange={(event) => setName(event.target.value)} />
        : <InputField label="Login" name="login" autoComplete="username" required value={name} onChange={(event) => setName(event.target.value)} />}
      <InputField label="Senha" name="password" type="password" autoComplete="current-password" required value={password}
        onChange={(event) => setPassword(event.target.value)} />
      <SubmitButton pending={pending} pendingLabel="Entrando…">Entrar</SubmitButton>
      {email && <button type="button" className="link-button" onClick={() => setForgot(true)}>Esqueci minha senha</button>}
    </Form>}
    <p className="auth-switch">Ainda não tem conta? <Link to="/cadastro">Criar conta grátis</Link></p>
  </section></div>
}

/** "Esqueci minha senha": o Supabase manda o link que leva a /redefinir-senha. */
function ForgotPassword({ initial, onBack }: { initial: string; onBack: () => void }) {
  const { requestPasswordReset } = useAuth()
  const [email, setEmail] = useState(initial)
  const [pending, setPending] = useState(false)
  const [sent, setSent] = useState(false)
  const [error, setError] = useState<unknown>()
  return <AuthFrame><section className="identity-panel" aria-labelledby="forgot-title">
    <h1 id="forgot-title">Esqueci minha senha</h1>
    {sent ? <>
      <p role="status" className="notice notice--success">Se houver uma conta com <strong>{email}</strong>, enviamos um link para criar uma nova senha. Confira também o spam.</p>
      <button type="button" className="secondary-button" onClick={onBack}>Voltar para o login</button>
    </> : <>
      <p>Informe o e-mail da sua conta. Você receberá um link para criar uma nova senha.</p>
      {error !== undefined && <ErrorState focus><p>{errorMessage(error)}</p></ErrorState>}
      <Form legend="Recuperar acesso" aria-label="Recuperar acesso" pending={pending} onSubmit={() => {
        setPending(true); setError(undefined)
        void requestPasswordReset(email).then(() => setSent(true)).catch(setError).finally(() => setPending(false))
      }}>
        <InputField label="E-mail" type="email" autoComplete="email" required value={email} onChange={event => setEmail(event.target.value)} />
        <SubmitButton pending={pending} pendingLabel="Enviando…">Enviar link</SubmitButton>
        <button type="button" className="link-button" onClick={onBack}>Voltar para o login</button>
      </Form>
    </>}
  </section></AuthFrame>
}

/** Moldura das telas de acesso: apresentação à esquerda (desktop) e o formulário. */
function AuthFrame({ children }: { children: ReactNode }) {
  return <div className="auth-layout"><aside className="auth-story"><BrandPitch tone="light" /></aside>{children}</div>
}

/** Destino dos links de convite e de nova senha: a pessoa escolhe a senha e já entra. */
function SetPassword() {
  const { hasRecoverySession, setNewPassword, provider } = useAuth()
  const navigate = useNavigate()
  const [ready, setReady] = useState<boolean | null>(null)
  const [password, setPassword] = useState('')
  const [confirmation, setConfirmation] = useState('')
  const [invalid, setInvalid] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  useEffect(() => {
    if (provider === null) return
    void hasRecoverySession().then(setReady)
  }, [provider, hasRecoverySession])
  if (ready === null) return <PendingState label="Conferindo o link…" />
  if (!ready) return <AuthFrame><section className="identity-panel">
    <h1>Link inválido ou expirado</h1>
    <p>Os links de acesso valem por pouco tempo e só podem ser usados uma vez. Peça um novo na tela de login, em “Esqueci minha senha”.</p>
    <Link className="primary-button" to="/">Ir para o login</Link>
  </section></AuthFrame>
  return <AuthFrame><section className="identity-panel" aria-labelledby="set-password-title">
    <h1 id="set-password-title">Crie sua senha</h1>
    <p>Escolha uma senha para entrar no Ganiza. Use ao menos 12 caracteres.</p>
    {error !== undefined && <ErrorState focus><p>{errorMessage(error)}</p></ErrorState>}
    <Form legend="Nova senha" aria-label="Criar senha" pending={pending} noValidate onSubmit={() => {
      if (Array.from(password).length < 12) { setInvalid('Use ao menos 12 caracteres.'); return }
      if (password !== confirmation) { setInvalid('As senhas não conferem.'); return }
      setInvalid(''); setPending(true); setError(undefined)
      void setNewPassword(password).then(() => { void navigate('/', { replace: true }) }).catch(setError).finally(() => setPending(false))
    }}>
      <InputField label="Nova senha" type="password" autoComplete="new-password" required value={password} onChange={event => setPassword(event.target.value)}
        error={invalid && invalid.startsWith('Use') ? invalid : undefined} />
      <InputField label="Confirme a nova senha" type="password" autoComplete="new-password" required value={confirmation}
        onChange={event => setConfirmation(event.target.value)} error={invalid && !invalid.startsWith('Use') ? invalid : undefined} />
      <SubmitButton pending={pending} pendingLabel="Salvando…">Salvar e entrar</SubmitButton>
    </Form>
  </section></AuthFrame>
}

function PasswordChange() {
  const { password } = useAuth()
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [confirmation, setConfirmation] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const [validation, setValidation] = useState('')
  return <section className="identity-panel password-panel">
    <p className="eyebrow">Senha inicial</p>
    <h1>Troque sua senha inicial</h1>
    <p>Antes de acessar negócios ou administração, defina uma senha pessoal. Depois, entre novamente.</p>
    {error !== undefined && <Failure error={error} />}
    <Form legend="Nova senha" aria-label="Trocar senha inicial" pending={pending}
      onSubmit={() => {
        if (next !== confirmation || next === current || Array.from(next).length < 12 ||
          new TextEncoder().encode(next).length > 1024) {
          setValidation('Use ao menos 12 caracteres, até 1024 bytes, diferentes da senha atual, e confirme a mesma senha.')
          return
        }
        setValidation(''); setError(undefined); setPending(true)
        void password(current, next).catch(setError).finally(() => {
          setCurrent(''); setNext(''); setConfirmation(''); setPending(false)
        })
      }}>
      <InputField label="Senha atual" type="password" autoComplete="current-password" required value={current}
        onChange={(event) => setCurrent(event.target.value)} />
      <InputField label="Nova senha" type="password" autoComplete="new-password" required value={next}
        hint="No mínimo 12 caracteres e no máximo 1024 bytes. Não repita a senha atual."
        onChange={(event) => setNext(event.target.value)} />
      <InputField label="Confirme a nova senha" type="password" autoComplete="new-password" required value={confirmation}
        {...(validation ? { error: validation } : {})} onChange={(event) => setConfirmation(event.target.value)} />
      <SubmitButton pending={pending}>Alterar senha</SubmitButton>
    </Form>
  </section>
}

function foldName(value: string) {
  return value.trim().toLocaleLowerCase('pt-BR').normalize('NFD').replace(/[\u0300-\u036f]/g, '')
}

function timezoneLabel(timezone: string) {
  const city = timezone.split('/').pop()?.replaceAll('_', ' ') ?? timezone
  try {
    const offset = new Intl.DateTimeFormat('pt-BR', { timeZone: timezone, timeZoneName: 'shortOffset' })
      .formatToParts(new Date()).find(part => part.type === 'timeZoneName')?.value
    return offset ? `${city} · ${offset}` : city
  } catch {
    return timezone
  }
}

function initials(name: string) {
  const words = name.trim().split(/\s+/).filter(word => /^[\p{L}\p{N}]/u.test(word) && word.length > 2)
  const letters = (words.length ? words : [name]).slice(0, 2).map(word => Array.from(word)[0] ?? '')
  return letters.join('').toLocaleUpperCase('pt-BR')
}

function bondLabel(roles: WorkspaceAccess['roles']) {
  const labels = []
  if (roles.includes('organizer')) labels.push('Organiza a agenda')
  if (roles.includes('owner')) labels.push('Administra a equipe')
  return labels.join(' · ')
}

const greetingFormatter = new Intl.DateTimeFormat('pt-BR', { weekday: 'long', day: 'numeric', month: 'long' })

/** Resumo do dia de todos os negócios: o painel de quem organiza várias agendas. */
function OverviewPanel({ session }: { session: Session }) {
  const { protectedCall } = useAuth()
  const overview = useQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'overview'),
    queryFn: ({ signal }) => protectedCall(() => getOverview(signal)),
    retry: false,
  })
  if (!overview.isSuccess || !overview.data.items.length) return null
  const items = overview.data.items
  const total = (pick: (item: BusinessOverview) => number) => items.reduce((sum, item) => sum + pick(item), 0)
  const firstName = session.account.name.trim().split(/\s+/)[0] ?? ''
  return <section className="overview" aria-label="Visão geral de hoje">
    <header className="overview-head">
      <div>
        <p className="eyebrow">{greetingFormatter.format(new Date()).replace(/^./, letter => letter.toLocaleUpperCase('pt-BR'))}</p>
        <h2>Olá, {firstName}</h2>
      </div>
    </header>
    <dl className="indicator-counts overview-totals" aria-label="Totais de hoje">
      <div data-status="scheduled"><dt>Atendimentos hoje</dt><dd>{total(item => item.today.scheduled + item.today.confirmed + item.today.completed + item.today.no_show)}</dd></div>
      <div data-status="confirmed"><dt>Confirmados hoje</dt><dd>{total(item => item.today.confirmed)}</dd></div>
      <div data-money="deposits"><dt>Aguardando confirmação</dt><dd>{total(item => item.unconfirmed)}</dd></div>
      <div data-status="no_show"><dt>Pedidos pelo link</dt><dd>{total(item => item.pending_requests)}</dd></div>
    </dl>
    <ul className="overview-cards">{items.map(item => {
      const count = item.today.scheduled + item.today.confirmed + item.today.completed + item.today.no_show
      return <li key={item.id} className="overview-card">
        <div className="overview-card-head">
          <span className="sidebar-context-avatar" aria-hidden="true">{initials(item.name)}</span>
          <div><h3 id={`overview-${item.id}`}>{item.name}</h3><p>{bondLabel(item.roles)}</p></div>
        </div>
        <dl className="overview-stats">
          <div><dt>Hoje</dt><dd>{count}</dd></div>
          <div><dt>A confirmar</dt><dd>{item.unconfirmed}</dd></div>
          <div><dt>Sem voltar há 60+ dias</dt><dd>{item.inactive_clients}</dd></div>
        </dl>
        {item.pending_requests > 0 && <p className="overview-alert"><span className="agenda-flag">Link</span>{item.pending_requests} {item.pending_requests === 1 ? 'pedido aguardando' : 'pedidos aguardando'} sua confirmação</p>}
        <p className="overview-next">{item.next
          ? <>Próximo: <strong>{nextLabel(item.next.start, item.timezone)}</strong> · {item.next.client_name} · {item.next.service_name}</>
          : 'Nenhum atendimento futuro agendado.'}</p>
        <Link className="overview-open" to={`/businesses/${item.id}/agenda`} aria-describedby={`overview-${item.id}`}>Abrir agenda<Icon name="chevronRight" /></Link>
      </li>
    })}</ul>
  </section>
}

function BusinessSelection({ businesses, session }: { businesses: WorkspaceAccess[]; session: Session }) {
  const [nameQuery, setNameQuery] = useState('')
  const [bond, setBond] = useState<'all' | 'agenda' | 'administration'>('all')
  if (!businesses.length && session.account.administrator) return <Navigate to="/admin" replace />
  const needle = foldName(nameQuery)
  const named = businesses.filter(business => foldName(business.name).includes(needle))
  const visible = named.filter(business => bond === 'all' || (bond === 'agenda' ? business.roles.includes('organizer') : business.roles.includes('owner')))
  return <section className="business-selection" aria-labelledby="business-selection-title">
    {businesses.length > 0 && <OverviewPanel session={session} />}
    <header className="business-selection-heading">
      <h1 id="business-selection-title">Escolha um negócio</h1>
    </header>
    {businesses.length > 0 && <div className="view-toolbar business-selection-toolbar">
      <div className="view-toolbar-controls">
        <InputField label="Nome" type="search" placeholder="Buscar pelo nome" value={nameQuery} autoComplete="off" onChange={event => setNameQuery(event.target.value)} />
        <SelectField label="Vínculo" value={bond} onChange={event => {
          const value = event.target.value
          if (value === 'all' || value === 'agenda' || value === 'administration') setBond(value)
        }}>
          <option value="all">Todos</option>
          <option value="agenda">Agenda</option>
          <option value="administration">Administração</option>
        </SelectField>
      </div>
    </div>}
    {!businesses.length ? <EmptyState title="Você ainda não organiza nenhum negócio">
      <p>Ofereça seu serviço de organizadora a uma responsável, ou aceite um convite. Quando combinarem, a agenda aparece aqui.</p>
      <p><Link className="primary-button" to="/convites"><Icon name="mail" />Ver convites e oferecer meu serviço</Link></p>
    </EmptyState> : !named.length ? <p className="business-selection-empty" role="status">Nenhum negócio com esse nome.</p>
      : !visible.length ? <p className="business-selection-empty" role="status">Nenhum negócio com esse vínculo.</p>
        : <div className="business-directory">
          <div className="business-directory-head" aria-hidden="true"><span>Negócio</span><span>Fuso</span><span>Vínculo</span><span className="business-row-open business-directory-spacer">Abrir</span></div>
          <ul className="business-rows">{visible.map(business => {
            const label = bondLabel(business.roles)
            const accessibleName = [business.name, `Fuso: ${business.timezone}`, label, 'Abrir'].filter(Boolean).join(' ')
            return <li key={business.id}>
              <Link to={`/businesses/${business.id}/agenda`} aria-label={accessibleName}>
                <span className="business-row-name">{business.name}</span>
                <span className="business-row-zone"><span className="business-row-kicker">Fuso</span><span className="business-row-colon">: </span><span>{timezoneLabel(business.timezone)}</span></span>
                {label ? <span className="business-row-role">{label}</span> : <span className="business-row-role" />}
                <span className="business-row-open">Abrir</span>
              </Link>
            </li>
          })}</ul>
        </div>}
  </section>
}

function Workspace({ businesses, session, catalogKind, availability = false, clients = false, crm = false, whatsapp = false, campaigns = false, reactivation = false, messages = false, booking = false, prospecting = false, results = false, report = false, waitlist = false, finance = false }: { businesses: WorkspaceAccess[]; session: Session; catalogKind?: CatalogKind; availability?: boolean; clients?: boolean; crm?: boolean; whatsapp?: boolean; campaigns?: boolean; reactivation?: boolean; messages?: boolean; booking?: boolean; prospecting?: boolean; results?: boolean; report?: boolean; waitlist?: boolean; finance?: boolean }) {
  const { businessId, clientId } = useParams()
  const client = useQueryClient()
  const [ready, setReady] = useState<string>()
  const business = businesses.find((item) => item.id === businessId)
  useEffect(() => {
    let active = true
    // Hide the old workspace before cancelling and removing every sensitive query.
    void clearBusinessContext(client, session.id).then(() => { if (active) setReady(businessId) })
    return () => { active = false }
  }, [businessId, client, session.id])
  // Sem o menu do negócio, o menu da conta continua lá (Meus negócios, Convites, Sair).
  if (!business) return <><AccountSidebar session={session} /><div className="workspace-content"><EmptyState title="Negócio não disponível"><p>O negócio não foi encontrado entre seus vínculos ativos.</p><Link to="/">Voltar aos meus negócios</Link></EmptyState></div></>
  if (ready !== businessId) return <><AccountSidebar session={session} /><div className="workspace-content"><PendingState label="Preparando contexto do negócio…" /></div></>
  const manages = business.roles.includes('owner')
  // CRM, campanhas, reativação, comunicações e WhatsApp são trabalho da organizadora de agendas.
  const organizes = business.roles.includes('organizer')
  const onAgenda = !catalogKind && !availability && !clients && !crm && !whatsapp && !campaigns && !reactivation && !messages && !booking && !prospecting && !results && !report && !waitlist && !finance
  const work = [
    { path: 'agenda', label: 'Agenda', icon: 'calendar' as const, active: onAgenda },
    { path: 'clients', label: 'Clientes', icon: 'users' as const, active: clients },
    { path: 'waitlist', label: 'Lista de espera', icon: 'hourglass' as const, active: waitlist },
    { path: 'prospecting', label: 'Prospecção', icon: 'funnel' as const, active: prospecting },
    { path: 'results', label: 'Resultados', icon: 'trend' as const, active: results || report },
  ]
  const businessItems = [
    { path: 'finance', label: 'Financeiro', icon: 'money' as const, active: finance },
    { path: 'team', label: 'Equipe', icon: 'team' as const, active: catalogKind === 'professionals' },
    { path: 'services', label: 'Serviços', icon: 'scissors' as const, active: catalogKind === 'services' },
    { path: 'availability', label: 'Disponibilidade', icon: 'clock' as const, active: availability },
    { path: 'booking', label: 'Link de agendamento', icon: 'link' as const, active: booking },
  ]
  const crmItems = [
    { path: 'crm', label: 'CRM e indicadores', icon: 'chart' as const, active: crm },
    { path: 'campaigns', label: 'Campanhas', icon: 'campaign' as const, active: campaigns },
    { path: 'reactivation', label: 'Reativação', icon: 'refresh' as const, active: reactivation },
    { path: 'whatsapp', label: 'WhatsApp', icon: 'message' as const, active: whatsapp },
    { path: 'messages', label: 'Comunicações', icon: 'history' as const, active: messages },
  ]
  // A organizadora também cuida da equipe, dos serviços e dos horários; o restante do "Negócio" é da responsável.
  const shared = new Set(['team', 'services', 'availability'])
  const crmArea = crm || campaigns || reactivation || whatsapp || messages
  const groups = [
    { label: 'Trabalho', items: work },
    { label: 'Negócio', items: manages ? businessItems : businessItems.filter(item => shared.has(item.path)) },
    // A responsável sem organizadora vê um único item, que explica e leva a contratar uma.
    { label: 'CRM e marketing', items: organizes ? crmItems
      : [{ path: 'crm', label: 'Com a organizadora', icon: 'lock' as const, active: crmArea }] },
  ]
  const link = (item: { path: string; label: string; icon: IconName; active: boolean }) => <Link key={item.path} to={`/businesses/${business.id}/${item.path}`} aria-current={item.active ? 'page' : undefined}>
    <Icon name={item.icon} /><span>{item.label}</span>{item.active && <span className="navigation-current" aria-hidden="true" />}
  </Link>
  return <section className="workspace-shell" data-session-context={session.id} data-business-context={business.id}>
    <aside className="workspace-sidebar">
      <Link className="sidebar-brand" to="/" aria-label="Ganiza — início"><Logo tone="dark" mark={28} labelled={false} /></Link>
      {/* O cartão do negócio é também o seletor: leva à lista de negócios. */}
      <Link className="sidebar-context" to="/" aria-label="Trocar negócio">
        <span className="sidebar-context-avatar" aria-hidden="true">{initials(business.name)}</span>
        <span className="sidebar-context-text"><h1>{business.name}</h1><span>{bondLabel(business.roles)}</span></span>
        <Icon name="selector" />
      </Link>
      <nav aria-label="Navegação do negócio">
        {groups.map(group => <div className="navigation-group" key={group.label}>
          <p className="navigation-label">{group.label}</p>
          {group.items.map(link)}
        </div>)}
      </nav>
      <AccountPanel session={session} />
    </aside>
    <div className="workspace-content">
    {crmArea && !organizes ? <OrganizerOnly business={business} area={crmItems.find(item => item.active)?.label ?? 'CRM e marketing'} /> : finance && manages ? <Finance key={`${session.id}:${business.id}:finance`} business={business} session={session} /> : finance ? <EmptyState title="Somente a responsável"><p>O financeiro do negócio é visto só pela responsável.</p></EmptyState> : waitlist ? <Waitlist key={`${session.id}:${business.id}:waitlist`} business={business} session={session} /> : report ? <OrganizerReportPage key={`${session.id}:${business.id}:report`} business={business} session={session} /> : prospecting ? <Leads key={`${session.id}:${business.id}:prospecting`} business={business} session={session} /> : results ? <OrganizerResults key={`${session.id}:${business.id}:results`} business={business} session={session} /> : booking ? <BookingLink key={`${session.id}:${business.id}:booking`} business={business} session={session} /> : messages ? <Messages key={`${session.id}:${business.id}:messages`} business={business} session={session} /> : reactivation ? <Reactivation key={`${session.id}:${business.id}:reactivation`} business={business} session={session} /> : campaigns ? <Campaigns key={`${session.id}:${business.id}:campaigns`} business={business} session={session} /> : whatsapp ? <WhatsApp key={`${session.id}:${business.id}:whatsapp`} business={business} session={session} /> : crm ? <CRM key={`${session.id}:${business.id}:crm`} business={business} session={session} /> : clients ? (clientId ? <ClientPage key={`${session.id}:${business.id}:client:${clientId}`} business={business} session={session} clientId={clientId} /> : <Clients key={`${session.id}:${business.id}:clients`} business={business} session={session} />) : availability ? <Availability key={`${session.id}:${business.id}:availability`} business={business} session={session} /> : catalogKind ? <Catalog key={`${session.id}:${business.id}:${catalogKind}`} kind={catalogKind} business={business} session={session} /> : <Agenda key={`${session.id}:${business.id}:agenda`} business={business} session={session} />}
    </div>
  </section>
}

function Authenticated({ session }: { session: Session }) {
  const { protectedCall } = useAuth()
  const client = useQueryClient()
  const location = useLocation()
  const [settledPath, setSettledPath] = useState(location.pathname)
  const previous = useRef(location.pathname)
  const businesses = useQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'businesses'),
    queryFn: ({ signal }) => protectedCall(() => listBusinesses(signal)),
    retry: false,
    refetchOnWindowFocus: 'always',
  })
  useEffect(() => {
    if (previous.current === location.pathname) return
    previous.current = location.pathname
    let active = true
    void clearBusinessContext(client, session.id).then(() => { if (active) setSettledPath(location.pathname) })
    return () => { active = false }
  }, [client, location.pathname, session.id])
  if (settledPath !== location.pathname) return <PendingState label="Mudando contexto…" />
  if (businesses.isPending) return <PendingState label="Consultando negócios autorizados…" />
  if (businesses.isError) return <Failure error={businesses.error} retry={() => { void businesses.refetch() }} />
  return <Routes>
    <Route path="/" element={<BusinessSelection businesses={businesses.data} session={session} />} />
    <Route path="/businesses/:businessId/agenda" element={<Workspace businesses={businesses.data} session={session} />} />
    <Route path="/businesses/:businessId/team" element={<Workspace businesses={businesses.data} session={session} catalogKind="professionals" />} />
    <Route path="/businesses/:businessId/services" element={<Workspace businesses={businesses.data} session={session} catalogKind="services" />} />
    <Route path="/businesses/:businessId/availability" element={<Workspace businesses={businesses.data} session={session} availability />} />
    <Route path="/businesses/:businessId/clients" element={<Workspace businesses={businesses.data} session={session} clients />} />
    <Route path="/businesses/:businessId/clients/:clientId" element={<Workspace businesses={businesses.data} session={session} clients />} />
    <Route path="/businesses/:businessId/crm" element={<Workspace businesses={businesses.data} session={session} crm />} />
    <Route path="/businesses/:businessId/whatsapp" element={<Workspace businesses={businesses.data} session={session} whatsapp />} />
    <Route path="/businesses/:businessId/campaigns" element={<Workspace businesses={businesses.data} session={session} campaigns />} />
    <Route path="/businesses/:businessId/reactivation" element={<Workspace businesses={businesses.data} session={session} reactivation />} />
    <Route path="/businesses/:businessId/messages" element={<Workspace businesses={businesses.data} session={session} messages />} />
    <Route path="/businesses/:businessId/booking" element={<Workspace businesses={businesses.data} session={session} booking />} />
    <Route path="/businesses/:businessId/prospecting" element={<Workspace businesses={businesses.data} session={session} prospecting />} />
    <Route path="/businesses/:businessId/results" element={<Workspace businesses={businesses.data} session={session} results />} />
    <Route path="/businesses/:businessId/results/relatorio" element={<Workspace businesses={businesses.data} session={session} report />} />
    <Route path="/businesses/:businessId/waitlist" element={<Workspace businesses={businesses.data} session={session} waitlist />} />
    <Route path="/businesses/:businessId/finance" element={<Workspace businesses={businesses.data} session={session} finance />} />
    <Route path="/convites" element={<Invitations session={session} />} />
    <Route path="/cadastro" element={<Navigate to="/" replace />} />
    <Route path="/entrar" element={<Navigate to="/" replace />} />
    <Route path="/redefinir-senha" element={<Navigate to="/" replace />} />
    <Route path="/resultados" element={<MyResults session={session} />} />
    <Route path="/admin" element={<Administration session={session} />} />
    <Route path="*" element={<><h1>Página não encontrada</h1><Link to="/">Voltar ao início</Link></>} />
  </Routes>
}

const SECTIONS: Record<string, string> = {
  agenda: 'Agenda', clients: 'Clientes', team: 'Equipe', services: 'Serviços', availability: 'Disponibilidade',
  campaigns: 'Campanhas', whatsapp: 'WhatsApp', crm: 'CRM e indicadores', reactivation: 'Reativação', messages: 'Comunicações',
  booking: 'Link de agendamento', prospecting: 'Prospecção', results: 'Resultados', waitlist: 'Lista de espera', finance: 'Financeiro',
}


const ACCOUNT_SECTIONS: Record<string, { label: string; icon: IconName }> = {
  '': { label: 'Meus negócios', icon: 'grid' }, convites: { label: 'Convites', icon: 'mail' },
  resultados: { label: 'Meus resultados', icon: 'trend' }, admin: { label: 'Administração', icon: 'shield' },
}
const SECTION_ICONS: Record<string, IconName> = {
  agenda: 'calendar', clients: 'users', team: 'team', services: 'scissors', availability: 'clock', campaigns: 'campaign',
  whatsapp: 'message', crm: 'chart', reactivation: 'refresh', messages: 'history', booking: 'link', prospecting: 'funnel',
  results: 'trend', report: 'trend', waitlist: 'hourglass', finance: 'money',
}

/** Ícone e nome da seção atual, para o cabeçalho do topo. */
function sectionOf(pathname: string): { label: string; icon: IconName } {
  const parts = pathname.split('/')
  if (parts[1] === 'businesses') {
    const key = parts[3] ?? 'agenda'
    return { label: SECTIONS[key] ?? (key === 'report' ? 'Resultados' : 'Agenda'), icon: SECTION_ICONS[key] ?? 'calendar' }
  }
  return ACCOUNT_SECTIONS[parts[1] ?? ''] ?? { label: 'Ganiza', icon: 'home' }
}

/** Rodapé do menu lateral: atalhos da conta, quem está conectada e Sair. */
function AccountPanel({ session }: { session: Session }) {
  const { logout } = useAuth()
  const { pathname } = useLocation()
  const current = (path: string) => pathname === path ? 'page' as const : undefined
  return <div className="account-panel">
    <nav aria-label="Navegação da conta">
      <Link to="/" aria-current={current('/')}><Icon name="grid" /><span>Meus negócios</span></Link>
      <ResultsLink session={session} current={current('/resultados')} />
      {!session.account.administrator && <InvitationsLink session={session} current={current('/convites')} />}
      {session.account.administrator && <Link to="/admin" aria-current={current('/admin')}><Icon name="shield" /><span>Administração</span></Link>}
    </nav>
    <div className="account-row">
      <span className="account-avatar" aria-hidden="true">{initials(session.account.name)}</span>
      <span className="account-name">{session.account.name}</span>
      <button type="button" className="logout-button" onClick={() => { void logout() }}><Icon name="logout" /><span>Sair</span></button>
    </div>
  </div>
}

/** Menu lateral das telas da conta (fora de um negócio): marca e atalhos da conta. */
function AccountSidebar({ session }: { session: Session }) {
  return <aside className="workspace-sidebar">
    <Link className="sidebar-brand" to="/" aria-label="Ganiza — início"><Logo tone="dark" mark={28} labelled={false} /></Link>
    <AccountPanel session={session} />
  </aside>
}

/** Nome do negócio aberto, para o cabeçalho (só lê a lista de negócios já carregada). */
function HeaderBusiness({ session, businessId }: { session: Session; businessId: string }) {
  const { protectedCall } = useAuth()
  const businesses = useQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'businesses'),
    queryFn: ({ signal }) => protectedCall(() => listBusinesses(signal)),
    enabled: false,
  })
  const name = businesses.data?.find(item => item.id === businessId)?.name
  return name ? <span className="app-header-context"><span aria-hidden="true">/</span> {name}</span> : null
}

/** "Meus resultados" só para quem organiza a agenda de algum negócio. Só observa a
 * consulta de negócios já feita pela área autenticada: não busca nem provoca nova busca. */
function ResultsLink({ session, current }: { session: Session; current?: 'page' | undefined }) {
  const { protectedCall } = useAuth()
  const businesses = useQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'businesses'),
    queryFn: ({ signal }) => protectedCall(() => listBusinesses(signal)),
    enabled: false,
  })
  if (!businesses.data?.some(item => item.roles.includes('organizer'))) return null
  return <Link to="/resultados" aria-current={current}><Icon name="trend" /><span>Meus resultados</span></Link>
}

/** Convites de organizadora: aparece para todas as contas, com o número de convites esperando resposta. */
function InvitationsLink({ session, current }: { session: Session; current?: 'page' | undefined }) {
  const { protectedCall } = useAuth()
  const invitations = useQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'invitations'),
    queryFn: ({ signal }) => protectedCall(() => listInvitations(signal)),
    refetchInterval: 120_000,
    retry: false,
  })
  const waiting = invitations.data?.filter(item => item.status === 'pending' && item.incoming).length ?? 0
  return <Link to="/convites" aria-current={current} aria-label={waiting ? `Convites: ${waiting} aguardando resposta` : undefined}>
    <Icon name="mail" /><span>Convites</span>{waiting > 0 && <span className="nav-count" aria-hidden="true">{waiting}</span>}
  </Link>
}

/** Avisos só para quem trabalha em algum negócio (observa a consulta de negócios, sem provocá-la). */
function Bell({ session }: { session: Session }) {
  const { protectedCall } = useAuth()
  const businesses = useQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'businesses'),
    queryFn: ({ signal }) => protectedCall(() => listBusinesses(signal)),
    enabled: false,
  })
  if (!businesses.data?.length) return null
  return <NotificationBell session={session} />
}

function Application() {
  const { state, logout, refresh } = useAuth()
  const location = useLocation()
  const navigate = useNavigate()
  const [loginName, setLoginName] = useState('')
  const mainRef = useRef<HTMLElement>(null)
  useEffect(() => { mainRef.current?.focus() }, [location.pathname, state.status])
  useEffect(() => {
    if (state.status === 'authenticated') setLoginName('')
  }, [state.status])
  useEffect(() => {
    if (state.status === 'signed-out' && location.pathname !== '/' && !publicPaths.has(location.pathname)) navigate('/', { replace: true })
  }, [state.status, location.pathname, navigate])
  const [titleSlot, setTitleSlot] = useState<HTMLElement | null>(null)
  const session = state.status === 'authenticated' ? state.session : null
  const signedOut = state.status === 'signed-out'
  // Toda tela logada tem a mesma moldura: menu lateral, cabeçalho padrão e o conteúdo numa folha branca.
  const shell = Boolean(session && !session.account.password_change_required)
  const inWorkspace = shell && location.pathname.startsWith('/businesses/')
  const section = sectionOf(location.pathname)
  const businessId = inWorkspace ? location.pathname.split('/')[2] : undefined
  return <div className={shell ? `application application--workspace${inWorkspace ? '' : ' application--account'}` : signedOut ? 'application application--signed-out' : 'application'}>
    <a className="skip-link" href="#conteudo">Pular para o conteúdo</a>
    <header className="app-header">
      {shell && session ? <div className="app-header-title">
        <Icon name={section.icon} />
        <span className="app-header-heading" ref={setTitleSlot} />
        <p className="app-header-section">{section.label}</p>
        {businessId && <HeaderBusiness session={session} businessId={businessId} />}
      </div> : <Link className="brand" to="/" aria-label="Ganiza — início">
        <Logo tone="dark" mark={26} labelled={false} />
      </Link>}
      {shell && session ? <div className="header-actions"><Bell session={session} /></div>
        : session ? <div className="account-menu"><span className="account-avatar" aria-hidden="true">{initials(session.account.name)}</span><span className="account-name">{session.account.name}</span>
          <button type="button" className="logout-button" onClick={() => { void logout() }}><Icon name="logout" />Sair</button>
        </div> : (location.pathname === '/cadastro' ? <Link className="environment-label" to="/">Já tenho conta · Entrar</Link>
          : <Link className="environment-label" to="/cadastro"><Icon name="spark" />Criar conta</Link>)}
    </header>
    {shell && session && !inWorkspace && <AccountSidebar session={session} />}
    <main id="conteudo" ref={mainRef} tabIndex={-1} className="app-main">
      {state.status === 'checking' || state.status === 'ending' ? <PendingState label={state.status === 'ending' ? 'Encerrando sessão…' : 'Consultando sessão…'} />
        : state.status === 'failed' ? <><h1>Não foi possível consultar sua sessão</h1><Failure error={state.error} retry={() => { void refresh() }} /></>
          : state.status === 'signed-out' ? (location.pathname === '/cadastro' ? <Signup />
            : location.pathname === '/redefinir-senha' ? <SetPassword /> : <Login name={loginName} setName={setLoginName} />)
            : state.session.account.password_change_required ? <PasswordChange />
              : <PageTitleSlot.Provider value={titleSlot}><Authenticated key={state.session.id} session={state.session} /></PageTitleSlot.Provider>}
    </main>
    <footer className="app-footer"><span>Ganiza · Organizador de agendas</span><span>Agenda, clientes e equipe</span></footer>
  </div>
}

/** Área autenticada (carregada à parte das páginas públicas, ver Root). */
export function App() {
  return <AuthProvider><Application /></AuthProvider>
}
