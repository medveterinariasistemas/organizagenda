import { useEffect, useRef, useState } from 'react'
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import { listCatalog, saveCatalog, setCommission, isDuration, type CatalogInput, type CatalogItem, type CatalogKind, type Professional } from '../api/catalog'
import { ApiError } from '../api/client'
import type { Business, Session, Workspace } from '../api/identity'
import { errorMessage, useAuth } from '../auth'
import { EmptyState, ErrorState, PendingState, Toast } from '../components/feedback'
import { Form, InputField, SelectField, SubmitButton } from '../components/form'
import { businessQueryKey } from '../query'
import { PageHeader } from '../components/PageHeader'
import { formatMoney, moneyInput, parseMoney } from '../format'

export function Catalog({ kind, business, session }: { kind: CatalogKind; business: Business & Partial<Pick<Workspace, 'roles'>>; session: Session }) {
  const service = kind === 'services'
  const owner = business.roles?.includes('owner') ?? false
  const title = service ? 'Serviços' : 'Equipe'
  const singular = service ? 'serviço' : 'profissional'
  const { protectedCall } = useAuth()
  const client = useQueryClient()
  const queryKey = businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'catalog', kind)
  const catalog = useInfiniteQuery({
    queryKey,
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => protectedCall(() => listCatalog(kind, business.id, pageParam, signal)),
    getNextPageParam: (last, _pages, _param, params) =>
      last.next_cursor && !params.includes(last.next_cursor) ? last.next_cursor : undefined,
    retry: false,
  })
  // A equipe escolhe entre os serviços ativos do negócio.
  const services = useQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'catalog', 'services', 'for-team'),
    queryFn: ({ signal }) => protectedCall(() => listCatalog('services', business.id, undefined, signal)),
    enabled: !service,
    retry: false,
  })
  const [filter, setFilter] = useState('active')
  const [editing, setEditing] = useState<CatalogItem>()
  const [name, setName] = useState('')
  const [duration, setDuration] = useState('')
  const [price, setPrice] = useState('')
  const [deposit, setDeposit] = useState('')
  const [buffer, setBuffer] = useState('')
  const [offered, setOffered] = useState<string[]>([])
  const [commission, setCommissionText] = useState('')
  const [validation, setValidation] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const [stale, setStale] = useState(false)
  const [status, setStatus] = useState('')
  const [confirmation, setConfirmation] = useState<CatalogItem>()
  const request = useRef<AbortController | null>(null)
  const mounted = useRef(true)
  const busy = useRef(false)
  const dialog = useRef<HTMLDialogElement>(null)
  const failurePanel = useRef<HTMLDivElement>(null)
  const restoreFocus = useRef<HTMLElement | null>(null)
  useEffect(() => {
    if (error !== undefined) failurePanel.current?.querySelector<HTMLElement>('[role="alert"]')?.focus()
  }, [error])
  useEffect(() => {
    mounted.current = true
    return () => { mounted.current = false; request.current?.abort() }
  }, [])
  useEffect(() => {
    if (!confirmation) return
    restoreFocus.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
    dialog.current?.showModal()
    return () => {
      if (restoreFocus.current?.isConnected) restoreFocus.current.focus()
      else if (mounted.current) document.getElementById('catalog-name')?.focus()
    }
  }, [confirmation])
  const reset = () => {
    setEditing(undefined); setName(''); setDuration(''); setPrice(''); setDeposit(''); setBuffer(''); setOffered([]); setCommissionText('')
    setValidation(false); setStale(false)
  }
  const run = async (item: CatalogItem | undefined, input: CatalogInput, message: string, clearForm: boolean, commissionBps?: number) => {
    if (busy.current || stale) return
    busy.current = true
    const controller = new AbortController()
    request.current = controller
    setPending(true); setError(undefined); setStatus('')
    try {
      const saved = await protectedCall(() => saveCatalog(kind, business.id, item?.id, input, session.csrf_token, controller.signal))
      if (commissionBps !== undefined && !('duration_minutes' in saved) && (saved.commission_bps ?? 0) !== commissionBps) {
        await protectedCall(() => setCommission(business.id, saved, commissionBps, session.csrf_token, controller.signal))
      }
      if (!mounted.current || controller.signal.aborted) return
      if (clearForm) reset()
      setConfirmation(undefined); setStatus(message)
      await client.invalidateQueries({ queryKey })
    } catch (failure) {
      if (!mounted.current || controller.signal.aborted) return
      setConfirmation(undefined); setError(failure)
      if (failure instanceof ApiError && (failure.status === 409 || failure.status === 412)) setStale(true)
      if (failure instanceof ApiError && failure.status === 403) {
        await client.invalidateQueries({
          queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'businesses'),
        })
      }
    } finally {
      if (mounted.current && !controller.signal.aborted) setPending(false)
      busy.current = false
    }
  }
  const review = async () => {
    const result = await catalog.refetch()
    if (!mounted.current || !result.isSuccess) return
    if (editing) {
      const current = result.data.pages.flatMap(page => page.items).find(item => item.id === editing.id)
      if (!current) {
        setStatus('O cadastro não está nas páginas consultadas. Cancele a edição e localize-o novamente.')
        return
      }
      setEditing(current)
    }
    setStale(false); setError(undefined)
    setStatus('Cadastro atualizado para revisão. Confira os dados e confirme novamente.')
  }
  const items = catalog.data?.pages.flatMap(page => page.items) ?? []
  const visible = items.filter(item => filter === 'all' || (filter === 'active' ? item.active : !item.active))
  const invalidDuration = service && !isDuration(Number(duration))
  // Preço e sinal são opcionais; o sinal exige preço.
  const priceCents = price.trim() ? parseMoney(price) : null
  const invalidPrice = service && price.trim() !== '' && priceCents === null
  const depositValue = deposit.trim() ? Number(deposit) : null
  const invalidDeposit = service && depositValue !== null && (!Number.isInteger(depositValue) || depositValue < 1 || depositValue > 100 || priceCents === null)
  const bufferValue = buffer.trim() ? Number(buffer) : 0
  const invalidBuffer = service && (!Number.isInteger(bufferValue) || bufferValue < 0 || bufferValue > 120)
  const commissionValue = commission.trim() ? Number(commission.replace(',', '.')) : 0
  const invalidCommission = !service && owner && (!Number.isFinite(commissionValue) || commissionValue < 0 || commissionValue > 100)
  const pricing = (): Pick<CatalogInput, 'price_cents' | 'deposit_percent' | 'buffer_minutes'> => {
    if (!service) return {}
    const before = editing && 'duration_minutes' in editing ? editing : undefined
    const result: Pick<CatalogInput, 'price_cents' | 'deposit_percent' | 'buffer_minutes'> = {}
    if (!before ? priceCents !== null : (before.price_cents ?? null) !== priceCents) result.price_cents = priceCents
    if (!before ? depositValue !== null : (before.deposit_percent ?? null) !== depositValue) result.deposit_percent = depositValue
    if ((before?.buffer_minutes ?? 0) !== bufferValue) result.buffer_minutes = bufferValue
    return result
  }
  const teamFields = (): Pick<CatalogInput, 'service_ids'> => {
    if (service || !editing) return {}
    const before = [...((editing as Professional).service_ids ?? [])].sort()
    const after = [...offered].sort()
    return before.join() === after.join() ? {} : { service_ids: after }
  }
  const activeServices = (services.data?.items ?? []).filter(item => item.active)
  const serviceName = new Map((services.data?.items ?? []).map(item => [item.id, item.name]))
  return <section className="catalog page-section" aria-label={title}>
    <PageHeader title={title} description={service
      ? 'A duração do catálogo vale para novas seleções. Agendamentos existentes mantêm a duração reservada.'
      : 'Profissionais são cadastros deste negócio. Nenhuma conta de login será criada.'} />
    <div className="catalog-layout">
      <section className="catalog-form">
        <h3>{editing ? `Editar ${singular}` : `Cadastrar ${singular}`}</h3>
        <Form aria-label={editing ? `Editar ${singular}` : `Cadastrar ${singular}`} legend={`Dados do ${singular}`}
          pending={pending} noValidate onSubmit={() => {
            setValidation(true)
            if (!name.trim() || invalidDuration || invalidPrice || invalidDeposit || invalidBuffer || invalidCommission || stale) {
              document.getElementById(!name.trim() ? 'catalog-name' : invalidDuration ? 'catalog-duration' : invalidPrice ? 'catalog-price'
                : invalidDeposit ? 'catalog-deposit' : invalidBuffer ? 'catalog-buffer' : 'catalog-commission')?.focus()
              return
            }
            void run(editing, {
              name: name.trim(), ...(service ? { duration_minutes: Number(duration), ...pricing() } : teamFields()),
              ...(editing ? { expected_version: editing.version } : {}),
            }, editing ? 'Cadastro atualizado com sucesso.' : `${service ? 'Serviço cadastrado' : 'Profissional cadastrado'} com sucesso.`, true,
            !service && owner ? Math.round(commissionValue * 100) : undefined)
          }}>
          <InputField id="catalog-name" label={`Nome do ${singular}`} required maxLength={200} value={name}
            error={validation && !name.trim() ? 'Informe um nome.' : undefined}
            onChange={event => setName(event.target.value)} />
          {!service && !editing && <button type="button" className="secondary-button" onClick={() => {
            setName(session.account.name); document.getElementById('catalog-name')?.focus()
          }}>Usar meu nome</button>}
          {service && <InputField id="catalog-duration" label="Duração em minutos" type="number" min={1} max={2_147_483_647} step={1} required value={duration}
            hint="Informe minutos inteiros, maiores que zero."
            error={validation && invalidDuration ? 'Informe a duração em minutos (número inteiro, a partir de 1).' : undefined}
            onChange={event => setDuration(event.target.value)} />}
          {service && <div className="form-row">
            <InputField id="catalog-price" label="Preço (R$)" inputMode="decimal" placeholder="Ex.: 80,00" value={price}
              hint="Opcional." error={validation && invalidPrice ? 'Informe um valor como 80 ou 80,50.' : undefined}
              onChange={event => setPrice(event.target.value)} />
            <InputField id="catalog-deposit" label="Sinal (%)" inputMode="numeric" placeholder="Ex.: 30" value={deposit}
              hint="Opcional. Parte paga antes para segurar o horário." error={validation && invalidDeposit ? (priceCents === null ? 'Informe o preço para cobrar sinal.' : 'Use um número inteiro de 1 a 100.') : undefined}
              onChange={event => setDeposit(event.target.value)} />
          </div>}
          {service && <InputField id="catalog-buffer" label="Intervalo depois (min)" type="number" min={0} max={120} step={5} value={buffer}
            placeholder="0" hint="Tempo livre reservado após o atendimento, para limpeza ou preparo. Opcional."
            error={validation && invalidBuffer ? 'Use um número inteiro de 0 a 120.' : undefined}
            onChange={event => setBuffer(event.target.value)} />}
          {!service && editing && <fieldset className="checkbox-group">
            <legend>Serviços que faz</legend>
            <p className="field-hint">Deixe tudo desmarcado se ela faz todos os serviços.</p>
            {services.isPending ? <p className="field-hint">Consultando serviços…</p> : !activeServices.length ? <p className="field-hint">Nenhum serviço ativo cadastrado.</p>
              : activeServices.map(item => <label key={item.id} className="checkbox-option">
                <input type="checkbox" checked={offered.includes(item.id)} onChange={event => setOffered(current =>
                  event.target.checked ? [...current, item.id] : current.filter(id => id !== item.id))} />{item.name}
              </label>)}
          </fieldset>}
          {!service && owner && <InputField id="catalog-commission" label="Comissão (%)" inputMode="decimal" placeholder="Ex.: 40" value={commission}
            hint="Opcional. Porcentagem sobre os atendimentos realizados, vista só pela responsável em Resultados."
            error={validation && invalidCommission ? 'Use um número de 0 a 100.' : undefined}
            onChange={event => setCommissionText(event.target.value)} />}
          <div className="form-actions">
            <SubmitButton pending={pending} disabled={stale}>{editing ? 'Salvar alterações' : `Cadastrar ${singular}`}</SubmitButton>
            {editing && <button type="button" className="secondary-button" onClick={() => {
              reset(); setError(undefined); setStatus('Edição cancelada.')
            }}>Cancelar edição</button>}
          </div>
        </Form>
      </section>
      <section className="catalog-records" aria-label={`Lista de ${service ? 'serviços' : 'profissionais'}`}>
        <SelectField label="Exibir cadastros" value={filter} onChange={event => setFilter(event.target.value)}>
          <option value="active">Ativos</option><option value="inactive">Inativos</option><option value="all">Todos</option>
        </SelectField>
        {catalog.isPending && <PendingState label="Consultando cadastros…" />}
        {catalog.isError && <ErrorState onRetry={() => { void catalog.refetch() }}>{errorMessage(catalog.error)}</ErrorState>}
        {catalog.isSuccess && visible.length === 0 && <EmptyState title="Nenhum cadastro nesta seleção">
          <p>Cadastre um {singular}, altere o filtro ou consulte as próximas páginas, se disponíveis.</p>
        </EmptyState>}
        <ul className="catalog-list">{visible.map(item => <li key={item.id} aria-label={item.name}>
          <div><h3>{item.name}</h3><p className="catalog-meta">{item.active ? 'Ativo' : 'Inativo'}
            {'duration_minutes' in item && ` · ${item.duration_minutes} min`}
            {'duration_minutes' in item && typeof item.price_cents === 'number' && ` · ${formatMoney(item.price_cents)}`}
            {'duration_minutes' in item && typeof item.deposit_percent === 'number' && ` · sinal ${item.deposit_percent}%`}
            {'duration_minutes' in item && item.buffer_minutes ? ` · +${item.buffer_minutes} min de intervalo` : ''}
            {!('duration_minutes' in item) && (item.service_ids?.length
              ? ` · ${item.service_ids.map(id => serviceName.get(id)).filter(Boolean).join(', ') || `${item.service_ids.length} serviços`}`
              : ' · Todos os serviços')}
            {!('duration_minutes' in item) && owner && item.commission_bps ? ` · comissão ${(item.commission_bps / 100).toLocaleString('pt-BR')}%` : ''}</p></div>
          <div className="form-actions">
            <button type="button" disabled={pending || stale} aria-label={`Editar ${item.name}`} onClick={() => {
              setEditing(item); setName(item.name); setDuration('duration_minutes' in item ? String(item.duration_minutes) : '')
              setPrice('duration_minutes' in item && typeof item.price_cents === 'number' ? moneyInput(item.price_cents) : '')
              setDeposit('duration_minutes' in item && typeof item.deposit_percent === 'number' ? String(item.deposit_percent) : '')
              setBuffer('duration_minutes' in item && item.buffer_minutes ? String(item.buffer_minutes) : '')
              setOffered(!('duration_minutes' in item) ? [...(item.service_ids ?? [])] : [])
              setCommissionText(!('duration_minutes' in item) && item.commission_bps ? (item.commission_bps / 100).toLocaleString('pt-BR') : '')
              setValidation(false); setError(undefined); setStatus('')
              document.getElementById('catalog-name')?.focus()
            }}>Editar</button>
            <button type="button" className="secondary-button" disabled={pending || stale}
              aria-label={`${item.active ? 'Desativar' : 'Reativar'} ${item.name}`}
              onClick={() => { setError(undefined); setStatus(''); setConfirmation(item) }}>{item.active ? 'Desativar' : 'Reativar'}</button>
          </div>
        </li>)}</ul>
        {catalog.hasNextPage && <button type="button" disabled={catalog.isFetchingNextPage || pending}
          onClick={() => { void catalog.fetchNextPage() }}>{catalog.isFetchingNextPage ? 'Carregando mais…' : 'Carregar mais cadastros'}</button>}
      </section>
    </div>
    {status && <Toast message={status} tone={/revisão/.test(status) ? 'info' : 'success'} />}
    {error !== undefined && <div className="catalog-error" ref={failurePanel}><ErrorState {...(error instanceof ApiError && error.requestId ? { requestId: error.requestId } : {})}>
      <p>{error instanceof ApiError && (error.status === 400 || error.status === 422)
        ? 'Confira o nome e, para serviços, a duração inteira positiva. Seus dados foram mantidos.'
        : errorMessage(error)}</p>
      {stale && <><p>Recarregue o cadastro e revise os valores antes de confirmar. A operação não será repetida automaticamente.</p>
        <button type="button" disabled={catalog.isFetching} onClick={() => { void review() }}>Atualizar para revisão</button></>}
    </ErrorState></div>}
    {confirmation && <dialog ref={dialog} aria-labelledby="catalog-confirm-title" onCancel={event => {
      event.preventDefault(); if (!pending) setConfirmation(undefined)
    }}>
      <h2 id="catalog-confirm-title">{confirmation.active ? 'Desativar' : 'Reativar'} {confirmation.name}?</h2>
      <p>Negócio: <strong>{business.name}</strong></p>
      <p>{confirmation.active
        ? 'O cadastro não poderá ser usado em novos agendamentos. Agendamentos existentes e histórico serão preservados.'
        : 'O cadastro voltará a estar disponível para novos agendamentos.'}</p>
      <div className="form-actions">
        <button type="button" disabled={pending} onClick={() => { void run(confirmation, {
          active: !confirmation.active, expected_version: confirmation.version,
        }, confirmation.active ? 'Cadastro desativado. Histórico preservado.' : 'Cadastro reativado com sucesso.', editing?.id === confirmation.id) }}>
          {pending ? 'Salvando…' : 'Confirmar'}
        </button>
        <button type="button" disabled={pending} className="secondary-button" onClick={() => setConfirmation(undefined)}>Cancelar</button>
      </div>
    </dialog>}
  </section>
}
