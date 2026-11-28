import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { useInfiniteQuery, useQueryClient } from '@tanstack/react-query'
import * as api from '../api/administration'
import { ApiError } from '../api/client'
import type { Page } from '../api/contracts'
import type { Session } from '../api/identity'
import { errorMessage, useAuth } from '../auth'
import { EmptyState, ErrorState, PendingState, Toast } from '../components/feedback'
import { Form, InputField, SelectField, SubmitButton } from '../components/form'
import { businessQueryKey } from '../query'

function useAdminPage<T>(session: Session, resource: string, load: (cursor: string | undefined, signal: AbortSignal) => Promise<Page<T>>) {
  const { protectedCall } = useAuth()
  return useInfiniteQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@admin' }, resource),
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => protectedCall(() => load(pageParam, signal)),
    getNextPageParam: (last, _pages, _param, params) =>
      last.next_cursor && !params.includes(last.next_cursor) ? last.next_cursor : undefined,
    retry: false,
  })
}

function Dialog({ title, children, onClose }: { title: string; children: ReactNode; onClose: () => void }) {
  const ref = useRef<HTMLDialogElement>(null)
  const titleID = 'admin-dialog-title'
  useEffect(() => {
    const previous = document.activeElement
    ref.current?.showModal()
    return () => { if (previous instanceof HTMLElement && previous.isConnected) previous.focus() }
  }, [])
  return <dialog ref={ref} aria-labelledby={titleID} onCancel={(event) => { event.preventDefault(); onClose() }}>
    <h2 id={titleID}>{title}</h2>{children}
  </dialog>
}

function AdminPanel({ session }: { session: Session }) {
  const { protectedCall, refresh, provider } = useAuth()
  const client = useQueryClient()
  const accounts = useAdminPage(session, 'accounts', api.listAccounts)
  const businesses = useAdminPage(session, 'businesses', api.listAdminBusinesses)
  const memberships = useAdminPage(session, 'memberships', api.listMemberships)
  const accountItems = accounts.data?.pages.flatMap(page => page.items) ?? []
  const businessItems = businesses.data?.pages.flatMap(page => page.items) ?? []
  const membershipItems = memberships.data?.pages.flatMap(page => page.items) ?? []
  const [name, setName] = useState('')
  const [login, setLogin] = useState('')
  const [administrator, setAdministrator] = useState(false)
  const [businessName, setBusinessName] = useState('')
  const [timezone, setTimezone] = useState('America/Sao_Paulo')
  const [accountID, setAccountID] = useState('')
  const [businessID, setBusinessID] = useState('')
  const [role, setRole] = useState<api.Membership['role']>('organizer')
  const [pending, setPending] = useState(false)
  const [success, setSuccess] = useState('')
  const [error, setError] = useState<unknown>()
  const [credential, setCredential] = useState<api.InitialCredential>()
  const [confirmation, setConfirmation] = useState<{ title: string; detail: string; action: (signal: AbortSignal) => Promise<void> }>()
  const request = useRef<AbortController | null>(null)
  const mounted = useRef(true)
  const busy = useRef(false)
  useEffect(() => {
    mounted.current = true
    return () => { mounted.current = false; request.current?.abort() }
  }, [])
  const invalidate = async () => {
    await client.invalidateQueries({ queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@admin' }) })
    await client.invalidateQueries({ queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@selection' }) })
  }
  // Sensitive responses are consumed here, never returned to a mutation/query cache.
  const run = async (action: (signal: AbortSignal) => Promise<void>, message: string) => {
    if (busy.current) return
    busy.current = true
    const controller = new AbortController()
    request.current = controller
    setPending(true); setError(undefined); setSuccess(''); setCredential(undefined)
    try {
      await protectedCall(() => action(controller.signal))
      if (!mounted.current || controller.signal.aborted) return
      setSuccess(message)
      await invalidate()
    } catch (failure) {
      if (!mounted.current || controller.signal.aborted) return
      setCredential(undefined); setError(failure)
      if (failure instanceof ApiError && (failure.status === 409 || failure.status === 403)) {
        await invalidate()
        if (failure.status === 403) await refresh()
      }
    } finally {
      busy.current = false
      if (mounted.current) setPending(false)
    }
  }
  const receiveCredential = (value: api.InitialCredential, signal: AbortSignal) => {
    if (mounted.current && !signal.aborted) setCredential(value)
  }
  const errorText = error instanceof ApiError && error.problem?.code === 'duplicate_login'
    ? 'Este login já está em uso. Escolha outro identificador.'
    : error instanceof ApiError && error.problem?.code === 'version_conflict'
      ? 'Os dados mudaram. As listas foram atualizadas; confira e confirme novamente.'
      : error instanceof ApiError && error.status === 403
        ? 'Acesso não autorizado. Suas permissões foram consultadas novamente.'
        : error instanceof ApiError && (error.status === 400 || error.status === 422)
          ? 'Confira os dados informados: nome obrigatório, login válido e único, fuso IANA e vínculos com contas e negócios ativos.'
          : errorMessage(error)
  const lists = [
    { title: 'contas', query: accounts }, { title: 'negócios', query: businesses }, { title: 'vínculos', query: memberships },
  ]
  return <section className="administration">
    <p className="eyebrow">Acesso administrativo</p><h1>Administração</h1>
    <p>A permissão administrativa não concede acesso operacional aos negócios.</p>
    <p>Vínculos operacionais são concedidos separadamente.</p>
    {error !== undefined && <ErrorState focus {...(error instanceof ApiError && error.requestId ? { requestId: error.requestId } : {})}><p>{errorText}</p></ErrorState>}
    {pending && <PendingState label="Confirmando operação administrativa…" />}
    {success && <Toast message={success} tone="info" />}
    <div className="admin-grid">
      <section aria-labelledby="accounts-title"><h2 id="accounts-title">Contas</h2>
        <Form legend="Nova conta" aria-label="Criar conta" pending={pending} onSubmit={() => {
          void run(async signal => {
            const value = await api.provisionAccount({ name: name.trim(), login: login.trim().toLowerCase(), administrator }, session.csrf_token, signal)
            receiveCredential(value, signal)
            if (mounted.current && !signal.aborted) { setName(''); setLogin(''); setAdministrator(false) }
          }, 'Conta criada com sucesso.')
        }}>
          <InputField label="Nome da conta" required maxLength={160} value={name} onChange={event => setName(event.target.value)} />
          {provider === 'supabase'
            ? <InputField label="E-mail da conta" type="email" required maxLength={254} value={login}
              hint="A pessoa recebe um convite neste e-mail para criar a senha e entrar."
              onChange={event => setLogin(event.target.value)} autoComplete="off" />
            : <InputField label="Login da conta" required minLength={3} maxLength={254} value={login}
              hint="Identificador único, normalizado para minúsculas e sem espaços externos."
              onChange={event => setLogin(event.target.value)} autoComplete="off" />}
          <label className="admin-checkbox"><input type="checkbox" checked={administrator} onChange={event => setAdministrator(event.target.checked)} />Administradora do sistema (sem acesso operacional implícito)</label>
          <SubmitButton pending={pending}>Criar conta</SubmitButton>
        </Form>
        <ul className="admin-list">{accountItems.map(account => <li key={account.id}>
          <strong>{account.name}</strong><span>{account.login} · {account.active ? 'Ativa' : 'Inativa'}{account.administrator ? ' · Administradora' : ''}</span>
          {account.active && <div className="admin-actions">
            <button type="button" disabled={pending} onClick={() => setConfirmation({
              title: `Redefinir senha de ${account.name}?`, detail: 'As sessões e a senha anteriores serão revogadas. A nova senha inicial será exibida uma única vez.',
              action: async signal => { receiveCredential(await api.resetAccount(account, session.csrf_token, signal), signal) },
            })}>Redefinir senha de {account.login}</button>
            <button type="button" disabled={pending} onClick={() => setConfirmation({
              title: `Desativar conta ${account.name}?`, detail: 'Não exclui a conta. O acesso e as sessões existentes serão revogados.',
              action: signal => api.deactivate('accounts', account, session.csrf_token, signal),
            })}>Desativar conta {account.login}</button>
          </div>}
        </li>)}</ul>
      </section>
      <section aria-labelledby="businesses-title"><h2 id="businesses-title">Negócios</h2>
        <Form legend="Novo negócio" aria-label="Criar negócio" pending={pending} onSubmit={() => {
          void run(async signal => {
            await api.createBusiness(businessName.trim(), timezone.trim(), session.csrf_token, signal)
            if (mounted.current && !signal.aborted) setBusinessName('')
          }, 'Negócio criado com sucesso.')
        }}>
          <InputField label="Nome do negócio" required maxLength={160} value={businessName} onChange={event => setBusinessName(event.target.value)} />
          <InputField label="Fuso horário IANA" required value={timezone} onChange={event => setTimezone(event.target.value)}
            hint="Por exemplo: America/Sao_Paulo ou Europe/Lisbon. Não use Local." />
          <SubmitButton pending={pending}>Criar negócio</SubmitButton>
        </Form>
        <ul className="admin-list">{businessItems.map(business => <li key={business.id}>
          <strong>{business.name}</strong><span>{business.timezone} · {business.active ? 'Ativo' : 'Inativo'}</span>
          {business.active && <button type="button" disabled={pending} onClick={() => setConfirmation({
            title: `Desativar negócio ${business.name}?`, detail: 'O negócio será preservado, mas seu acesso operacional será bloqueado.',
            action: signal => api.deactivate('businesses', business, session.csrf_token, signal),
          })}>Desativar negócio {business.name}</button>}
        </li>)}</ul>
      </section>
    </div>
    <section aria-labelledby="memberships-title"><h2 id="memberships-title">Vínculos operacionais</h2>
      <p>As opções incluem somente contas e negócios ativos nas páginas carregadas. Use “Carregar mais” abaixo para consultar outras páginas.</p>
      <Form legend="Novo vínculo" aria-label="Criar vínculo" pending={pending} onSubmit={() => {
        void run(async signal => {
          await api.assign({ account_id: accountID, business_id: businessID, role }, session.csrf_token, signal)
        }, 'Vínculo concedido com sucesso.')
      }}>
        <SelectField label="Conta do vínculo" required value={accountID} onChange={event => setAccountID(event.target.value)}>
          <option value="">Selecione uma conta ativa</option>
          {accountItems.filter(item => item.active).map(item => <option key={item.id} value={item.id}>{item.name} ({item.login})</option>)}
        </SelectField>
        <SelectField label="Negócio do vínculo" required value={businessID} onChange={event => setBusinessID(event.target.value)}>
          <option value="">Selecione um negócio ativo</option>
          {businessItems.filter(item => item.active).map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
        </SelectField>
        <SelectField label="Papel operacional" value={role} onChange={event => setRole(event.target.value as api.Membership['role'])}>
          <option value="owner">Responsável</option><option value="organizer">Organizadora</option>
        </SelectField>
        <SubmitButton pending={pending} disabled={!accountItems.some(item => item.id === accountID && item.active) || !businessItems.some(item => item.id === businessID && item.active)}>Conceder vínculo</SubmitButton>
      </Form>
      <ul className="admin-list">{membershipItems.map(item => {
        const account = accountItems.find(account => account.id === item.account_id)
        const business = businessItems.find(business => business.id === item.business_id)
        return <li key={item.id}>
          <strong>{account ? `${account.name} (${account.login})` : `Conta ${item.account_id}`}</strong>
          <span>{business?.name ?? `Negócio ${item.business_id}`} · {item.role === 'owner' ? 'Responsável' : 'Organizadora'} · {item.active ? 'Ativo' : 'Removido'}</span>
          {item.active && <button type="button" disabled={pending} onClick={() => setConfirmation({
            title: 'Remover vínculo operacional?', detail: `Conta: ${account?.name ?? item.account_id}. Negócio: ${business?.name ?? item.business_id}. Novas requisições desse vínculo serão bloqueadas.`,
            action: signal => api.removeMembership(item, session.csrf_token, signal),
          })}>Remover vínculo de {account?.login ?? item.account_id} em {business?.name ?? item.business_id}</button>}
        </li>
      })}</ul>
    </section>
    <section aria-label="Paginação administrativa">
      {lists.map(({ title, query }) => <div key={title}>
        {query.isPending && <PendingState label={`Consultando ${title}…`} />}
        {query.isError && <ErrorState onRetry={() => { void query.refetch() }}><p>Não foi possível consultar {title}. {errorMessage(query.error)}</p></ErrorState>}
        {query.data?.pages.every(page => !page.items.length) && <p>Nenhum registro de {title}.</p>}
        {query.hasNextPage && <button type="button" disabled={query.isFetching || pending}
          onClick={() => { void query.fetchNextPage() }}>{query.isFetchingNextPage ? `Carregando ${title}…` : `Carregar mais ${title}`}</button>}
      </div>)}
    </section>
    {confirmation && <Dialog title={confirmation.title} onClose={() => setConfirmation(undefined)}>
      <p>{confirmation.detail}</p>
      <div className="admin-actions"><button type="button" onClick={() => setConfirmation(undefined)}>Cancelar</button>
        <button type="button" onClick={() => {
          const action = confirmation.action
          setConfirmation(undefined)
          void run(action, 'Operação confirmada com sucesso.')
        }}>Confirmar</button></div>
    </Dialog>}
    {credential?.delivery === 'email' && <Dialog title={credential.email_sent ? 'Acesso enviado por e-mail' : 'E-mail não enviado'} onClose={() => setCredential(undefined)}>
      <p>Conta: <strong>{credential.account.login}</strong></p>
      {credential.email_sent
        ? <p>A pessoa recebeu um e-mail para criar a própria senha e entrar. O link vale por pouco tempo; se expirar, use “Redefinir senha” para enviar outro.</p>
        : <p>A conta está pronta, mas o e-mail de acesso não saiu. Confira a configuração do Supabase (chave secreta e envio de e-mails) e use “Redefinir senha” para tentar de novo. A pessoa também pode usar “Esqueci minha senha”.</p>}
      <button type="button" onClick={() => setCredential(undefined)}>Fechar</button>
    </Dialog>}
    {credential && credential.delivery !== 'email' && <Dialog title="Senha inicial — exibição única" onClose={() => setCredential(undefined)}>
      <p>Conta: <strong>{credential.account.login}</strong></p>
      <p>Entregue esta credencial por um canal seguro. A troca será obrigatória no primeiro acesso. Ao fechar, a senha não poderá ser consultada novamente.</p>
      <p className="initial-credential" aria-label="Senha inicial">{credential.initial_password}</p>
      <button type="button" onClick={() => setCredential(undefined)}>Fechar e descartar senha</button>
    </Dialog>}
  </section>
}

export function Administration({ session }: { session: Session }) {
  if (!session.account.administrator) return <EmptyState title="Acesso não autorizado">
    <p>Sua conta não possui permissão administrativa.</p><Link to="/">Voltar aos meus negócios</Link>
  </EmptyState>
  return <AdminPanel key={`${session.id}:${session.account.version}`} session={session} />
}
