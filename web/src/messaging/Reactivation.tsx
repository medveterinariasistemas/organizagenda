import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ApiError } from '../api/client'
import { isDays } from '../api/crm'
import type { Business, Session } from '../api/identity'
import { getChannel, getReactivationRule, listTemplates, messagingReason, saveReactivationRule,
  type Channel, type MessageTemplate, type ReactivationRule } from '../api/messaging'
import { errorMessage, useAuth } from '../auth'
import { EmptyState, ErrorState, PendingState, Toast } from '../components/feedback'
import { Form, InputField, SelectField, SubmitButton } from '../components/form'
import { businessQueryKey } from '../query'
import { PageHeader } from '../components/PageHeader'

interface Context { business: Business; session: Session }
function ruleKey({ business, session }: Context) {
  return businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'messaging', 'reactivation')
}
function Failure({ error, retry }: { error: unknown; retry?: () => void }) {
  const api = error instanceof ApiError ? error : undefined
  const code = api?.problem?.code
  return <ErrorState focus {...(api?.requestId ? { requestId: api.requestId } : {})} {...(retry ? { onRetry: retry } : {})}>
    <p>{code === 'invalid_input' ? 'Confira os dias inteiros positivos e o modelo. Seus campos foram preservados.' :
      code === 'version_conflict' ? 'Alguém alterou esta regra enquanto você editava. Carregue a versão atual, revise e salve de novo.' :
        code === 'channel_unavailable' || code === 'template_unavailable' ? messagingReason(code) : errorMessage(error)}</p>
    {api?.problem?.field_errors && <ul aria-label="Campos com erro">{Object.entries(api.problem.field_errors).map(([field, text]) =>
      <li key={field}>{field}: {text}</li>)}</ul>}
  </ErrorState>
}

export function Reactivation(context: Context) {
  const { business, session } = context
  const { protectedCall } = useAuth()
  const scope = { sessionKey: session.id, businessId: business.id }
  const rule = useQuery({ queryKey: ruleKey(context), queryFn: ({ signal }) => protectedCall(() => getReactivationRule(business.id, signal)) })
  const channel = useQuery({ queryKey: businessQueryKey(scope, 'messaging', 'channel'), queryFn: ({ signal }) => protectedCall(() => getChannel(business.id, signal)) })
  const templates = useQuery({
    queryKey: businessQueryKey(scope, 'messaging', 'campaign-templates', channel.data?.id, channel.data?.version),
    enabled: !!channel.data && !channel.isError,
    queryFn: ({ signal }) => {
      const current = channel.data
      if (!current) throw new ApiError('protocol', 'Consulte o canal antes dos modelos.')
      return protectedCall(() => listTemplates(business.id, current.id, 'campaign', signal))
    },
  })
  return <section className="page-section reactivation-page" aria-label="Reativação automática">
    <PageHeader title="Reativação automática"
      description="Envie automaticamente uma mensagem para quem não volta há algum tempo. A mensagem só vai para clientes que autorizaram campanhas no WhatsApp." />
    <section className="how-it-works" aria-label="Resumo das regras">
      <h3>Como funciona</h3>
      <ul aria-label="Como funciona a reativação">
        <li>Conta os dias desde o último atendimento concluído. Quem nunca concluiu um atendimento não recebe.</li>
        <li>Cada cliente recebe no máximo uma mensagem de reativação por visita. Só uma nova visita concluída libera outra.</li>
        <li>Cada cliente recebe no máximo uma mensagem de marketing a cada 7 dias, somando reativação e campanhas.</li>
        <li>Antes de enviar, o sistema confere de novo autorização, número, canal e modelo. Se algo mudou, a mensagem não sai.</li>
        <li>Desativar a regra impede novos envios, mas não desfaz mensagens que já saíram.</li>
      </ul>
    </section>
    <Link to={`/businesses/${business.id}/whatsapp`}>Consultar canal e modelos no WhatsApp</Link>
    {channel.isPending && <PendingState label="Consultando canal…" />}
    {channel.isError && <Failure error={channel.error} retry={() => { void channel.refetch() }} />}
    {channel.isSuccess && !channel.data && <EmptyState title="Canal ainda não configurado"><p>Procure a administração para configurar o WhatsApp oficial antes de ativar a regra.</p></EmptyState>}
    {channel.data && !channel.data.active && <p className="notice">{messagingReason(channel.data.blocked_reason)}</p>}
    {channel.data && !channel.isError && templates.isPending && <PendingState label="Consultando modelos de marketing…" />}
    {templates.isError && <Failure error={templates.error} retry={() => { void templates.refetch() }} />}
    {templates.isSuccess && templates.data.length === 0 && <p>Nenhum modelo de marketing aprovado e revisado. Procure a administração.</p>}
    {rule.isPending && <PendingState label="Consultando regra de reativação…" />}
    {rule.isError && <Failure error={rule.error} retry={() => { void rule.refetch() }} />}
    {rule.data !== undefined && <>
      {rule.isError && <p className="notice">A última leitura falhou. A configuração abaixo é anterior à falha; seus campos foram mantidos e precisam de revisão.</p>}
      {rule.data ? <p>Regra atual: <strong>{rule.data.enabled ? 'ativada' : 'desativada'}</strong> · mensagem após {rule.data.inactive_days} dias sem voltar.</p> :
        <p>Nenhuma regra configurada ainda. Defina abaixo depois de quantos dias a mensagem deve sair.</p>}
      <RuleEditor {...context} current={rule.data} readFailed={rule.isError} channel={channel.isError ? null : channel.data ?? null}
        templates={templates.isError ? [] : templates.data ?? []} />
    </>}
  </section>
}

function RuleEditor({ business, session, current, readFailed, channel, templates }: Context & {
  current: ReactivationRule | null; readFailed: boolean; channel: Channel | null; templates: MessageTemplate[]
}) {
  const { protectedCall } = useAuth()
  const client = useQueryClient()
  const [baseline, setBaseline] = useState(current)
  const [enabled, setEnabled] = useState(current?.enabled ?? false)
  const [days, setDays] = useState(current ? String(current.inactive_days) : '')
  const [templateId, setTemplateId] = useState(current?.template_id ?? '')
  const [invalid, setInvalid] = useState(false)
  const [pending, setPending] = useState(false)
  const [needsReview, setNeedsReview] = useState(false)
  const [error, setError] = useState<unknown>()
  const [status, setStatus] = useState('')
  const busy = useRef(false), mounted = useRef(true), controller = useRef<AbortController | undefined>(undefined)
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; controller.current?.abort() } }, [])
  const selected = templates.find(t => t.id === templateId)
  const blocked = enabled && (!channel?.active || !selected?.eligible)
  const stale = needsReview || readFailed || (baseline?.version ?? 0) !== (current?.version ?? 0)
  async function run(review = false) {
    if (busy.current || (!review && (stale || blocked))) return
    busy.current = true
    const request = new AbortController(); controller.current = request
    setPending(true); setError(undefined); setStatus('')
    try {
      const result = await protectedCall(() => review ? getReactivationRule(business.id, request.signal) :
        saveReactivationRule(business.id, enabled, Number(days), templateId, baseline?.version ?? 0, session.csrf_token, request.signal))
      if (!mounted.current || request.signal.aborted) return
      client.setQueryData(ruleKey({ business, session }), result)
      setBaseline(result); setNeedsReview(false)
      setStatus(review ? 'Regra atualizada com a versão mais recente. Seus campos foram mantidos; revise e salve de novo.' :
        'Regra de reativação salva. Isso não confirma envio, aceite nem entrega.')
    } catch (failure) {
      if (!mounted.current || request.signal.aborted) return
      setError(failure)
      if (review || !(failure instanceof ApiError) || failure.kind !== 'http' ||
        failure.status === 409 || failure.status === 412 || (failure.status ?? 0) >= 500) setNeedsReview(true)
      if (failure instanceof ApiError && (failure.status === 403 || failure.status === 404)) await client.invalidateQueries({
        queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'businesses'),
      })
    } finally {
      busy.current = false
      if (mounted.current && !request.signal.aborted) setPending(false)
    }
  }
  return <>
    <Form legend="Editar reativação" aria-label="Editar reativação" noValidate pending={pending} onSubmit={() => {
      setInvalid(true)
      if (!isDays(days) || !templateId) return
      void run()
    }}>
      <SelectField label="Ativação da reativação" value={enabled ? 'enabled' : 'disabled'} onChange={e => { setEnabled(e.target.value === 'enabled'); setStatus('') }}>
        <option value="disabled">Desativada</option><option value="enabled">Ativada</option>
      </SelectField>
      <InputField label="Dias de inatividade" inputMode="numeric" value={days} onChange={e => { setDays(e.target.value); setStatus('') }}
        hint="Ex.: 45 para enviar quando a cliente completar 45 dias sem voltar."
        error={invalid && !isDays(days) ? 'Informe um número inteiro de dias, a partir de 1.' : undefined} />
      <SelectField label="Modelo de marketing da reativação" value={templateId} onChange={e => { setTemplateId(e.target.value); setStatus('') }}
        error={invalid && !templateId ? 'Selecione um modelo de marketing para a reativação.' : undefined}>
        <option value="">Selecione um modelo</option>
        {templateId && !selected && <option value={templateId}>Modelo salvo indisponível · {templateId}</option>}
        {templates.map(t => <option key={t.id} value={t.id}>{t.name} · {t.language}{t.eligible ? '' : ' (bloqueado)'}</option>)}
      </SelectField>
      {blocked && <p className="notice">Não é possível ativar: é necessário um canal ativo e um modelo de marketing aprovado e revisado.</p>}
      <p>Uma regra existente pode ser desativada mesmo com canal ou modelo bloqueado. Salvar outra configuração não reinicia ciclos já consumidos.</p>
      <SubmitButton pending={pending} disabled={stale || blocked}>Salvar reativação</SubmitButton>
    </Form>
    {error !== undefined && <Failure error={error} />}
    {stale && <div className="notice"><p>O estado salvo pode ter mudado. Consulte para revisão antes de confirmar; não haverá repetição automática.</p>
      <button type="button" disabled={pending} onClick={() => { void run(true) }}>Consultar regra para revisão</button></div>}
    {status && <Toast message={status} tone="info" />}
  </>
}
