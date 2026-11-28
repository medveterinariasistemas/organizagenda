import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { businessDate } from '../api/agenda'
import { ApiError } from '../api/client'
import type { Session, Workspace } from '../api/identity'
import {
  convertLead, createLead, leadStages, listLeads, sourceLabels, stageLabels, updateLead,
  type Lead, type LeadChanges, type LeadSource, type LeadStage,
} from '../api/prospecting'
import { errorMessage, useAuth } from '../auth'
import { EmptyState, ErrorState, PendingState, Toast } from '../components/feedback'
import { Form, InputField, SelectField, SubmitButton, TextareaField } from '../components/form'
import { Icon } from '../components/Icon'
import { PageHeader } from '../components/PageHeader'
import { formatPhone, initials } from '../format'
import { publicPhone } from '../public/PublicBooking'
import { businessQueryKey } from '../query'

const stageHints: Record<LeadStage, string> = {
  contact: 'Primeiro contato feito ou a fazer',
  interested: 'Pediu preço, horário ou mostrou interesse',
  booked: 'Virou cliente e foi para a agenda',
  lost: 'Não seguiu adiante',
}

const dayFormatter = new Intl.DateTimeFormat('pt-BR', { day: '2-digit', month: 'short', timeZone: 'UTC' })
function dueText(day: string, today: string) {
  if (day === today) return 'Hoje'
  const label = dayFormatter.format(new Date(`${day}T12:00:00Z`)).replace('.', '')
  return day < today ? `Atrasado · ${label}` : label
}

function failureText(error: unknown) {
  if (error instanceof ApiError) {
    const code = error.problem?.code
    if (code === 'invalid_phone') return 'Telefone inválido. Use DDD e número, por exemplo (27) 99800-0000.'
    if (code === 'lead_state_conflict') return 'Este lead já virou cliente e não muda mais de etapa.'
    if (code === 'version_conflict') return 'Outra pessoa alterou este lead. Feche e abra de novo para ver a versão atual.'
  }
  return errorMessage(error)
}

export function Leads({ business, session }: { business: Workspace; session: Session }) {
  const { protectedCall } = useAuth()
  const cache = useQueryClient()
  const navigate = useNavigate()
  const [search, setSearch] = useState('')
  const [editing, setEditing] = useState<Lead | 'new'>()
  const [status, setStatus] = useState('')
  const key = businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'leads')
  const board = useQuery({
    queryKey: [...key, search.trim()],
    queryFn: ({ signal }) => protectedCall(() => listLeads(business.id, search, signal)),
  })
  const today = businessDate(new Date(), business.timezone)
  const open = board.data?.columns.filter(column => column.stage === 'contact' || column.stage === 'interested').flatMap(column => column.items) ?? []
  const overdue = open.filter(lead => lead.next_step_on && lead.next_step_on < today).length
  const dueToday = open.filter(lead => lead.next_step_on === today).length
  const total = (stage: LeadStage) => board.data?.columns.find(column => column.stage === stage)?.total ?? 0
  // Conversão = leads que viraram cliente sobre todos os leads cadastrados.
  const all = leadStages.reduce((sum, stage) => sum + total(stage), 0)
  const refresh = () => cache.invalidateQueries({ queryKey: key })

  return <section className="page-section leads-page" aria-label="Prospecção">
    <PageHeader title="Prospecção"
      description="Acompanhe quem ainda não é cliente: de onde veio, em que etapa está e qual o próximo passo. Quando agendar, converta em cliente."
      action={<button type="button" className="primary-button" disabled={editing !== undefined} onClick={() => setEditing('new')}><Icon name="plus" />Novo lead</button>} />
    <div className="view-toolbar leads-toolbar">
      <div className="view-toolbar-controls">
        <InputField label="Buscar" type="search" placeholder="Nome ou telefone" value={search} autoComplete="off" onChange={event => setSearch(event.target.value)} />
      </div>
      {board.isSuccess && <dl className="leads-summary" aria-label="Resumo do funil">
        <div data-tone={overdue ? 'danger' : undefined}><dt>Próximos passos atrasados</dt><dd>{overdue}</dd></div>
        <div data-tone={dueToday ? 'warning' : undefined}><dt>Para hoje</dt><dd>{dueToday}</dd></div>
        <div><dt>Taxa de conversão</dt><dd>{all ? `${Math.round(total('booked') / all * 100)}%` : '—'}</dd></div>
      </dl>}
    </div>
    {board.isPending ? <PendingState label="Carregando funil…" /> : board.isError
      ? <ErrorState onRetry={() => { void board.refetch() }}><p>{errorMessage(board.error)}</p></ErrorState>
      : !search.trim() && board.data.columns.every(column => column.total === 0)
        ? <EmptyState title="Nenhum lead ainda"><p>Cadastre quem chamou no Instagram, no WhatsApp ou veio por indicação para não perder ninguém de vista.</p></EmptyState>
        : <div className="lead-board">{board.data.columns.map(column =>
          <section key={column.stage} className="lead-column" data-stage={column.stage} aria-labelledby={`lead-column-${column.stage}`}>
            <header>
              <h3 id={`lead-column-${column.stage}`}>{stageLabels[column.stage]}<span className="lead-count">{column.total}</span></h3>
              <p>{stageHints[column.stage]}</p>
            </header>
            {column.items.length === 0 ? <p className="lead-empty">Nenhum lead nesta etapa.</p>
              : <ul>{column.items.map(lead => {
                const due = lead.next_step_on && (lead.stage === 'contact' || lead.stage === 'interested') ? lead.next_step_on : null
                return <li key={lead.id}>
                  <button type="button" className="lead-card" disabled={editing !== undefined} onClick={() => setEditing(lead)}
                    aria-label={`${lead.name}, ${stageLabels[lead.stage]}${lead.next_step ? `, próximo passo: ${lead.next_step}` : ''}`}>
                    <span className="lead-card-head">
                      <span className="lead-avatar" aria-hidden="true">{initials(lead.name)}</span>
                      <span className="lead-name">{lead.name}</span>
                      <span className="lead-source" data-source={lead.source}>{sourceLabels[lead.source]}</span>
                    </span>
                    {lead.phone && <span className="lead-phone">{formatPhone(lead.phone)}</span>}
                    {lead.stage === 'lost' && lead.lost_reason && <span className="lead-step">Motivo: {lead.lost_reason}</span>}
                    {lead.stage !== 'lost' && lead.next_step && <span className="lead-step">{lead.next_step}</span>}
                    <span className="lead-card-foot">
                      {due ? <span className="lead-due" data-due={due < today ? 'late' : due === today ? 'today' : 'later'}><Icon name="clock" />{dueText(due, today)}</span> : <span />}
                      <span className="lead-owner">por {lead.created_by_name.split(/\s+/)[0]}</span>
                    </span>
                  </button>
                </li>
              })}</ul>}
            {column.total > column.items.length && <p className="lead-more">Mostrando {column.items.length} de {column.total}. Use a busca para encontrar os demais.</p>}
          </section>)}</div>}
    {editing && <div className="editor-drawer">
      <div className="editor-backdrop" aria-hidden="true" />
      <LeadEditor key={editing === 'new' ? 'new' : editing.id} business={business} session={session} lead={editing === 'new' ? undefined : editing}
        onClose={() => setEditing(undefined)}
        onSaved={(message) => { setStatus(message); setEditing(undefined); void refresh() }}
        onConverted={(client) => { void refresh(); navigate(`/businesses/${business.id}/agenda`, { state: { client } }) }} />
    </div>}
    {status && <Toast message={status} />}
  </section>
}

function LeadEditor({ business, session, lead, onClose, onSaved, onConverted }: {
  business: Workspace; session: Session; lead?: Lead | undefined
  onClose: () => void; onSaved: (message: string) => void; onConverted: (client: { id: string; name: string }) => void
}) {
  const { protectedCall } = useAuth()
  const [name, setName] = useState(lead?.name ?? '')
  const [phone, setPhone] = useState(lead?.phone ? formatPhone(lead.phone) : '')
  const [source, setSource] = useState<LeadSource>(lead?.source ?? 'instagram')
  const [stage, setStage] = useState<'contact' | 'interested'>(lead?.stage === 'interested' ? 'interested' : 'contact')
  const [nextStep, setNextStep] = useState(lead?.next_step ?? '')
  const [nextStepOn, setNextStepOn] = useState(lead?.next_step_on ?? '')
  const [notes, setNotes] = useState(lead?.notes ?? '')
  const [lostReason, setLostReason] = useState(lead?.lost_reason ?? '')
  const [losing, setLosing] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const [validation, setValidation] = useState(false)
  const heading = useRef<HTMLHeadingElement>(null)
  const busy = useRef(false)
  useEffect(() => { heading.current?.focus() }, [])
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => { if (event.key === 'Escape' && !busy.current) onClose() }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])
  const converted = lead?.stage === 'booked'
  const normalizedPhone = publicPhone(phone)
  const phoneInvalid = Boolean(phone.trim()) && !/^\+[1-9]\d{9,14}$/.test(normalizedPhone.replace(/[\s().-]/g, ''))

  async function run<T>(operation: (signal: AbortSignal) => Promise<T>, done: (result: T) => void) {
    if (busy.current) return
    busy.current = true; setPending(true); setError(undefined)
    const controller = new AbortController()
    try { done(await protectedCall(() => operation(controller.signal))) } catch (failure) { setError(failure) } finally { busy.current = false; setPending(false) }
  }
  const fields = { name: name.trim(), phone: phone.trim() ? normalizedPhone : '', source, next_step: nextStep.trim(), next_step_on: nextStepOn, notes: notes.trim() }
  const changes = (extra: LeadChanges = {}): LeadChanges => ({ ...fields, ...extra })
  const move = (target: Exclude<LeadStage, 'booked'>, message: string, extra: LeadChanges = {}) => lead &&
    void run(signal => updateLead(business.id, lead, changes({ stage: target, ...extra }), session.csrf_token, signal), () => onSaved(message))

  return <section className="appointment-editor lead-editor" aria-labelledby="lead-editor-title">
    <header className="editor-head">
      <div>
        <h3 id="lead-editor-title" ref={heading} tabIndex={-1}>{lead ? lead.name : 'Novo lead'}</h3>
        <p className="editor-sub">{lead ? <>{stageLabels[lead.stage]} · cadastrado por {lead.created_by_name}</> : 'Alguém que ainda não é cliente'}</p>
      </div>
      <button type="button" className="editor-close" aria-label="Fechar" disabled={pending} onClick={onClose}><Icon name="close" /></button>
    </header>
    {error !== undefined && <ErrorState {...(error instanceof ApiError && error.requestId ? { requestId: error.requestId } : {})}><p>{failureText(error)}</p></ErrorState>}
    {converted && <p className="notice">Este lead já virou cliente. Os dados abaixo ficam como histórico da prospecção.</p>}
    <Form legend="Dados do lead" aria-label={lead ? 'Editar lead' : 'Cadastrar lead'} pending={pending} pendingLabel="Salvando…"
      onSubmit={() => {
        setValidation(true)
        if (!fields.name || phoneInvalid) return
        if (lead) void run(signal => updateLead(business.id, lead, changes(converted ? {} : lead.stage === 'lost' ? {} : { stage }), session.csrf_token, signal), () => onSaved('Lead atualizado.'))
        else void run(signal => createLead(business.id, { ...fields, stage }, session.csrf_token, signal), () => onSaved('Lead cadastrado.'))
      }}>
      <InputField label="Nome" maxLength={160} value={name} onChange={event => setName(event.target.value)}
        error={validation && !fields.name ? 'Informe o nome.' : undefined} />
      <div className="form-row">
        <InputField label="Telefone (opcional)" type="tel" inputMode="tel" placeholder="(27) 99800-0000" value={phone} onChange={event => setPhone(event.target.value)}
          error={validation && phoneInvalid ? 'Use DDD e número. Para outros países, comece com +.' : undefined} />
        <SelectField label="Origem" value={source} onChange={event => setSource(event.target.value as LeadSource)}>
          {Object.entries(sourceLabels).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
        </SelectField>
      </div>
      {!converted && lead?.stage !== 'lost' && <SelectField label="Etapa" value={stage} onChange={event => setStage(event.target.value === 'interested' ? 'interested' : 'contact')}>
        <option value="contact">{stageLabels.contact}</option>
        <option value="interested">{stageLabels.interested}</option>
      </SelectField>}
      <div className="form-row">
        <InputField label="Próximo passo" maxLength={200} placeholder="Ex.: mandar tabela de preços" value={nextStep} onChange={event => setNextStep(event.target.value)} />
        <InputField label="Quando" type="date" value={nextStepOn} onChange={event => setNextStepOn(event.target.value)} />
      </div>
      <TextareaField label="Observações" rows={3} maxLength={2000} value={notes} onChange={event => setNotes(event.target.value)} />
      <SubmitButton pending={pending}>{lead ? 'Salvar alterações' : 'Cadastrar lead'}</SubmitButton>
    </Form>
    {lead && !converted && <section className="lead-actions" aria-label="Mudar etapa">
      <h4>Mudar etapa</h4>
      {lead.stage === 'lost' ? <>
        {lead.lost_reason && <p className="lead-lost-reason">Motivo registrado: {lead.lost_reason}</p>}
        <button type="button" className="secondary-button" disabled={pending} onClick={() => move('contact', 'Lead reaberto.')}>Reabrir lead</button>
      </> : <>
        <button type="button" className="primary-button" disabled={pending}
          onClick={() => void run(signal => convertLead(business.id, lead, session.csrf_token, signal), result => onConverted({ id: result.client.id, name: result.client.name }))}>
          <Icon name="calendar" />Converter em cliente e agendar</button>
        <p className="field-hint">Cria a cliente (ou usa a que já tem o mesmo telefone) e abre a agenda com ela selecionada.</p>
        {lead.stage === 'contact' && <button type="button" className="secondary-button" disabled={pending} onClick={() => move('interested', 'Lead movido para Interessado.')}>Mover para Interessado</button>}
        {losing ? <div className="lead-lose">
          <InputField label="Motivo (opcional)" maxLength={200} placeholder="Ex.: achou caro, mudou de cidade" value={lostReason} onChange={event => setLostReason(event.target.value)} />
          <div className="form-actions">
            <button type="button" className="secondary-button" disabled={pending} onClick={() => move('lost', 'Lead marcado como perdido.', { lost_reason: lostReason.trim() })}>Confirmar perda</button>
            <button type="button" className="secondary-button" disabled={pending} onClick={() => setLosing(false)}>Voltar</button>
          </div>
        </div> : <button type="button" className="secondary-button" disabled={pending} onClick={() => setLosing(true)}>Marcar como perdido</button>}
      </>}
    </section>}
  </section>
}
