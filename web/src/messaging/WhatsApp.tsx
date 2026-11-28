import { useEffect, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ApiError } from '../api/client'
import { isDuration } from '../api/catalog'
import { formatInstant } from '../api/availability'
import type { Workspace, Session } from '../api/identity'
import { getChannel, getReminderSettings, listTemplates, messagingReason, saveReminderSettings,
  type Channel, type MessageTemplate, type ReminderSettings } from '../api/messaging'
import { errorMessage, useAuth } from '../auth'
import { EmptyState, ErrorState, PendingState, Toast } from '../components/feedback'
import { Form, InputField, SelectField, SubmitButton } from '../components/form'
import { businessQueryKey } from '../query'
import { PageHeader } from '../components/PageHeader'

interface Context { business: Workspace; session: Session }
function key({ business, session }: Context, resource: string) {
  return businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'messaging', resource)
}
function Failure({ error, retry }: { error: unknown; retry?: () => void }) {
  const api = error instanceof ApiError ? error : undefined
  return <ErrorState focus {...(api?.requestId ? { requestId: api.requestId } : {})} {...(retry ? { onRetry: retry } : {})}>
    <p>{api?.problem?.code === 'invalid_input' ? 'Confira a antecedência e o modelo. Os valores informados foram preservados.' :
      api?.problem?.code === 'template_unavailable' || api?.problem?.code === 'channel_unavailable' ? messagingReason(api.problem.code) : errorMessage(error)}</p>
    {api?.problem?.field_errors && <ul aria-label="Campos com erro">{Object.entries(api.problem.field_errors).map(([field, text]) =>
      <li key={field}>{field}: {text}</li>)}</ul>}
  </ErrorState>
}

function leadText(minutes: number) {
  if (minutes % 1440 === 0) return `${minutes / 1440} ${minutes === 1440 ? 'dia' : 'dias'}`
  if (minutes % 60 === 0) return `${minutes / 60} ${minutes === 60 ? 'hora' : 'horas'}`
  return `${minutes} minutos`
}

export function WhatsApp(context: Context) {
  const { business } = context
  const { protectedCall } = useAuth()
  const channel = useQuery({ queryKey: key(context, 'channel'), queryFn: ({ signal }) => protectedCall(() => getChannel(business.id, signal)) })
  const settings = useQuery({ queryKey: key(context, 'reminders'), queryFn: ({ signal }) => protectedCall(() => getReminderSettings(business.id, signal)) })
  const templates = useQuery({
    queryKey: key(context, `templates:${channel.data?.id ?? ''}:${channel.data?.version ?? ''}`), enabled: !!channel.data && !channel.isError,
    queryFn: async ({ signal }) => {
      const currentChannel = channel.data
      if (!currentChannel) throw new ApiError('protocol', 'Consulte o canal antes dos modelos.')
      const [campaign, reminder] = await protectedCall(() => Promise.all([
        listTemplates(business.id, currentChannel.id, 'campaign', signal), listTemplates(business.id, currentChannel.id, 'reminder', signal),
      ]))
      return [...campaign, ...reminder]
    },
  })
  return <section className="page-section channel-page" aria-label="WhatsApp e lembretes">
    <PageHeader title="WhatsApp e lembretes"
      description={<>Número oficial de WhatsApp do {business.name} e lembretes automáticos de horário. A conexão com o WhatsApp é feita pela administração.</>} />
    <section aria-label="Situação do canal">
      <h3>Situação do canal</h3>
      {channel.isPending ? <PendingState label="Consultando canal…" /> : channel.isError ? <Failure error={channel.error} retry={() => { void channel.refetch() }} /> :
        channel.data ? <>
          <dl className="indicator-counts">
            <div><dt>Identidade verificada</dt><dd>{channel.data.verified_name}</dd></div>
            <div><dt>Número do canal</dt><dd>{channel.data.display_phone_number}</dd></div>
            <div><dt>Situação</dt><dd>{channel.data.active ? 'Pronto para enviar' : 'Envios pausados'}</dd></div>
            <div><dt>Liberado pela administração</dt><dd>{channel.data.enabled ? 'Sim' : 'Não'}</dd></div>
            <div><dt>Status no WhatsApp</dt><dd>{channel.data.provider_status} · {channel.data.verification_status}</dd></div>
          </dl>
          {!channel.data.active && <p className="notice">{messagingReason(channel.data.blocked_reason)}</p>}
          <p>Última verificação: {formatInstant(channel.data.synced_at, business.timezone)}. O número e os modelos são conferidos de novo antes de cada envio.</p>
          <button type="button" disabled={channel.isFetching || templates.isFetching} onClick={() => { void channel.refetch(); void templates.refetch() }}>Atualizar situação</button>
          {channel.data.template_issues.length > 0 && <ul aria-label="Modelos com bloqueio">{channel.data.template_issues.map((issue, index) =>
            <li key={`${issue.provider_id}:${index}`}>{issue.purpose === 'campaign' ? 'Campanha' : 'Lembrete'} · modelo {issue.provider_id} · {issue.approval_status}: {messagingReason(issue.reason)}</li>)}</ul>}
        </> : <EmptyState title="Canal ainda não configurado"><p>Procure a administração para configurar o WhatsApp oficial deste negócio. Não é possível ativar envios agora.</p></EmptyState>}
    </section>
    {!!channel.data && !channel.isError && <section aria-label="Modelos por finalidade">
      <h3>Modelos de mensagem</h3>
      {templates.isPending ? <PendingState label="Consultando modelos revisados…" /> : templates.isError ? <Failure error={templates.error} retry={() => { void templates.refetch() }} /> :
        (['campaign', 'reminder'] as const).map(purpose => <section key={purpose}>
          <h4>{purpose === 'campaign' ? 'Para campanhas e reativação' : 'Para lembretes de horário'}</h4>
          <ul className="record-list">{templates.data.filter(template => template.purpose === purpose).map(template => <li key={template.id}>
            <strong>{template.name}</strong><span>Idioma: {template.language} · Aprovado pelo WhatsApp</span>
            <span>{template.eligible ? 'Disponível para uso' : messagingReason(template.blocked_reason)}</span>
          </li>)}</ul>
          {!templates.data.some(template => template.purpose === purpose) && <p>Nenhum modelo aprovado e revisado para esta finalidade. Procure a administração.</p>}
        </section>)}
      <p>As mensagens usam apenas dados revisados, como nome e horário. Nenhum dado de saúde é incluído.</p>
    </section>}
    <section aria-label="Configuração de lembretes">
      <h3>Lembretes de agendamento</h3>
      <p>Escolha quanto tempo antes do horário a cliente recebe o lembrete. Agendamentos feitos depois desse prazo não recebem lembrete atrasado.</p>
      {settings.isPending ? <PendingState label="Consultando lembretes…" /> : settings.isError ? <Failure error={settings.error} retry={() => { void settings.refetch() }} /> :
        <>
          {settings.data ? <p>Configuração atual: <strong>{settings.data.enabled ? 'ativada' : 'desativada'}</strong> · {leadText(settings.data.lead_minutes)} antes do horário.</p> :
            <p>Lembretes ainda não configurados.</p>}
          {business.roles.includes('owner') ? <ReminderEditor {...context} current={settings.data} channel={channel.isError ? null : channel.data ?? null}
            templates={templates.isError ? [] : templates.data ?? []} review={async () => {
              const result = await settings.refetch()
              if (!result.isSuccess) throw result.error
              return result.data
            }} /> : <p className="notice">Somente a responsável pode configurar lembretes. Como organizadora, você pode consultar a configuração.</p>}
        </>}
    </section>
  </section>
}

function ReminderEditor({ business, session, current, channel, templates, review }: Context & {
  current: ReminderSettings | null; channel: Channel | null; templates: MessageTemplate[]; review: () => Promise<ReminderSettings | null>
}) {
  const { protectedCall } = useAuth()
  const client = useQueryClient()
  const [baseline, setBaseline] = useState(current)
  const [enabled, setEnabled] = useState(current?.enabled ?? false)
  const [lead, setLead] = useState(current ? String(current.lead_minutes) : '')
  const [templateId, setTemplateId] = useState(current?.template_id ?? '')
  const [confirming, setConfirming] = useState(current?.confirmation_enabled ?? false)
  const [confirmationId, setConfirmationId] = useState(current?.confirmation_template_id || current?.template_id || '')
  const [invalid, setInvalid] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const [needsReview, setNeedsReview] = useState(false)
  const [status, setStatus] = useState('')
  const busy = useRef(false)
  const controller = useRef<AbortController | null>(null)
  const mounted = useRef(true)
  useEffect(() => {
    mounted.current = true
    return () => { mounted.current = false; controller.current?.abort() }
  }, [])
  const options = templates.filter(item => item.purpose === 'reminder')
  const selected = options.find(item => item.id === templateId)
  const confirmationTemplate = options.find(item => item.id === confirmationId)
  const blocked = (enabled && (!channel?.active || !selected?.eligible)) ||
    (confirming && (!channel?.active || !confirmationTemplate?.eligible))
  const stale = needsReview || (baseline?.version ?? 0) !== (current?.version ?? 0)
  const validLead = isDuration(Number(lead))
  const run = async (reloading = false) => {
    if (busy.current || (!reloading && (stale || blocked))) return
    busy.current = true
    const request = new AbortController(); controller.current = request
    setPending(true); setError(undefined); setStatus('')
    try {
      const saved = reloading ? await review() : await protectedCall(() => saveReminderSettings(business.id, enabled, Number(lead),
        templateId, baseline?.version ?? 0, session.csrf_token, request.signal,
        { enabled: confirming, template: confirming ? confirmationId : '' }))
      if (!mounted.current || request.signal.aborted) return
      setBaseline(saved); setNeedsReview(false)
      if (reloading) setStatus('Configuração atualizada com a versão mais recente. Seus campos foram mantidos; revise e salve de novo.')
      else {
        client.setQueryData(key({ business, session }, 'reminders'), saved)
        setStatus('Configuração de lembretes salva. Isso não confirma envio nem entrega.')
      }
    } catch (failure) {
      if (!mounted.current || request.signal.aborted) return
      setError(failure)
      if (failure instanceof ApiError) {
        if (failure.kind !== 'http' || failure.status === 409 || failure.status === 412) setNeedsReview(true)
        if (failure.status === 403 || failure.status === 404) await client.invalidateQueries({
          queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'businesses'),
        })
      }
    } finally {
      busy.current = false
      if (mounted.current && !request.signal.aborted) setPending(false)
    }
  }
  return <>
    <Form legend="Editar lembretes" aria-label="Editar lembretes" noValidate pending={pending} onSubmit={() => {
      setInvalid(true)
      if (!validLead || !templateId || (confirming && !confirmationId)) return
      void run()
    }}>
      <SelectField label="Ativação dos lembretes" value={enabled ? 'enabled' : 'disabled'} onChange={event => setEnabled(event.target.value === 'enabled')}>
        <option value="disabled">Desativados</option><option value="enabled">Ativados</option>
      </SelectField>
      <InputField label="Antecedência em minutos" type="number" min={1} max={2147483647} step={1} value={lead} onChange={event => setLead(event.target.value)}
        hint="Ex.: 1440 = 1 dia; 120 = 2 horas." error={invalid && !validLead ? 'Informe um número inteiro de minutos, a partir de 1.' : undefined} />
      <SelectField label="Modelo de lembrete" value={templateId} onChange={event => setTemplateId(event.target.value)}
        error={invalid && !templateId ? 'Selecione um modelo de lembrete.' : undefined}>
        <option value="">Selecione um modelo</option>
        {templateId && !selected && <option value={templateId}>Modelo salvo indisponível · {templateId}</option>}
        {options.map(item => <option key={item.id} value={item.id}>{item.name} · {item.language}{item.eligible ? '' : ' (canal bloqueado)'}</option>)}
      </SelectField>
      <fieldset className="confirmation-settings">
        <legend>Confirmação automática</legend>
        <p className="field-hint">Assim que um horário é marcado ou remarcado, a cliente recebe a mensagem no WhatsApp com os botões de confirmar ou remarcar — sem ninguém precisar clicar. Desligue se preferir confirmar manualmente.</p>
        <label className="toggle-row">
          <input type="checkbox" checked={confirming} onChange={event => { setConfirming(event.target.checked); if (event.target.checked && !confirmationId) setConfirmationId(templateId) }} />
          <span>{confirming ? 'Enviar confirmação automática' : 'Não enviar confirmação automática'}</span>
        </label>
        {confirming && <SelectField label="Modelo da confirmação" value={confirmationId} onChange={event => setConfirmationId(event.target.value)}
          hint="Pode ser o mesmo modelo do lembrete."
          error={invalid && !confirmationId ? 'Selecione o modelo da confirmação.' : undefined}>
          <option value="">Selecione um modelo</option>
          {confirmationId && !confirmationTemplate && <option value={confirmationId}>Modelo salvo indisponível · {confirmationId}</option>}
          {options.map(item => <option key={item.id} value={item.id}>{item.name} · {item.language}{item.eligible ? '' : ' (canal bloqueado)'}</option>)}
        </SelectField>}
      </fieldset>
      {blocked && <p className="notice">Não é possível ativar: é necessário um canal ativo e um modelo de lembrete aprovado e revisado.</p>}
      <p>É possível desativar uma configuração existente mesmo com o canal ou modelo bloqueado.</p>
      <SubmitButton pending={pending} disabled={stale || blocked}>Salvar lembretes</SubmitButton>
    </Form>
    {error !== undefined && <Failure error={error} />}
    {stale && <div className="notice"><p>A configuração pode ter sido alterada por outra pessoa. Carregue a versão atual antes de salvar.</p>
      <button type="button" disabled={pending} onClick={() => { void run(true) }}>Atualizar para revisão</button></div>}
    {status && <Toast message={status} tone="info" />}
  </>
}
