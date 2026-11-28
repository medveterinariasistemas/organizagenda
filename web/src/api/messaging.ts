import { ApiError, request, type ApiPath } from './client'
import { isID, isInstant, isRecord, isVersion, type Guard } from './contracts'
import { isDuration } from './catalog'
import type { Purpose } from './clients'

export interface Channel {
  id: string; business_id: string; waba_id: string; phone_number_id: string
  display_phone_number: string; verified_name: string; enabled: boolean; provider_status: string
  verification_status: string; active: boolean; blocked_reason: string; synced_at: string; version: number
  template_issues: Array<{ provider_id: string; purpose: Purpose; approval_status: string; reason: string }>
}
export interface MessageTemplate {
  id: string; business_id: string; channel_id: string; provider_id: string; name: string; language: string
  category: 'MARKETING' | 'UTILITY'; purpose: Purpose; approval_status: 'APPROVED'
  parameter_format: 'NAMED' | 'POSITIONAL'; variables: string[]; eligible: boolean; blocked_reason: string; version: number
}
export interface ReminderSettings {
  id: string; business_id: string; authorizer_id: string; enabled: boolean; lead_minutes: number
  template_id: string; evaluated_at: string; version: number
  /** Confirmação automática logo após marcar/remarcar (ausente em servidores antigos). */
  confirmation_enabled?: boolean; confirmation_template_id?: string
}
export interface ReactivationRule {
  id: string; business_id: string; authorizer_id: string; enabled: boolean
  inactive_days: number; template_id: string; version: number
}
const purpose = (v: unknown): v is Purpose => v === 'campaign' || v === 'reminder'
const providerID = (v: unknown): v is string => typeof v === 'string' && /^[1-9][0-9]{0,31}$/.test(v)
export const isChannel: Guard<Channel> = (v): v is Channel => isRecord(v) &&
  isID(v.id) && isID(v.business_id) && providerID(v.waba_id) && providerID(v.phone_number_id) &&
  ['display_phone_number', 'verified_name', 'provider_status', 'verification_status', 'blocked_reason'].every(k => typeof v[k] === 'string') &&
  typeof v.enabled === 'boolean' && typeof v.active === 'boolean' && isInstant(v.synced_at) && isVersion(v.version) &&
  (!v.active || (v.enabled && v.provider_status === 'CONNECTED' && v.verification_status === 'VERIFIED' && v.blocked_reason === '')) &&
  Array.isArray(v.template_issues) && v.template_issues.every((item: unknown) => isRecord(item) &&
    providerID(item.provider_id) && purpose(item.purpose) && typeof item.approval_status === 'string' && typeof item.reason === 'string')
export const isMessageTemplate: Guard<MessageTemplate> = (v): v is MessageTemplate => isRecord(v) &&
  ['id', 'business_id', 'channel_id'].every(k => isID(v[k])) && providerID(v.provider_id) &&
  typeof v.name === 'string' && typeof v.language === 'string' && purpose(v.purpose) &&
  v.category === (v.purpose === 'campaign' ? 'MARKETING' : 'UTILITY') && v.approval_status === 'APPROVED' &&
  (v.parameter_format === 'NAMED' || v.parameter_format === 'POSITIONAL') && Array.isArray(v.variables) &&
  new Set(v.variables).size === v.variables.length && v.variables.every((item: unknown) =>
    item === 'business_name' || (v.purpose === 'campaign' ? item === 'client_first_name' : item === 'appointment_date' || item === 'appointment_time')) &&
  typeof v.eligible === 'boolean' && typeof v.blocked_reason === 'string' && (!v.eligible || v.blocked_reason === '') && isVersion(v.version)
export const isReminderSettings: Guard<ReminderSettings> = (v): v is ReminderSettings => isRecord(v) &&
  ['id', 'business_id', 'authorizer_id', 'template_id'].every(k => isID(v[k])) && typeof v.enabled === 'boolean' &&
  isDuration(v.lead_minutes) && isInstant(v.evaluated_at) && isVersion(v.version) &&
  (v.confirmation_enabled === undefined || typeof v.confirmation_enabled === 'boolean') &&
  (v.confirmation_template_id === undefined || v.confirmation_template_id === '' || isID(v.confirmation_template_id))
export const isReactivationRule: Guard<ReactivationRule> = (v): v is ReactivationRule => isRecord(v) &&
  ['id', 'business_id', 'authorizer_id', 'template_id'].every(k => isID(v[k])) && typeof v.enabled === 'boolean' &&
  isDuration(v.inactive_days) && isVersion(v.version)
export function messagingPath(bid: string, resource: 'whatsapp-channel' | 'message-templates' | 'reminder-settings' | 'reactivation-rule'): ApiPath {
  if (!isID(bid)) throw new ApiError('protocol', 'Negócio inválido.')
  return `/businesses/${bid}/${resource}`
}
export async function getChannel(bid: string, signal: AbortSignal): Promise<Channel | null> {
  try {
    return (await request(messagingPath(bid, 'whatsapp-channel'), (v): v is Channel => isChannel(v) && v.business_id === bid, { signal })).data
  } catch (error) {
    if (error instanceof ApiError && error.status === 409 && error.problem?.code === 'whatsapp_not_configured') return null
    throw error
  }
}
export async function listTemplates(bid: string, channelId: string, selectedPurpose: Purpose, signal: AbortSignal) {
  const result = await request(messagingPath(bid, 'message-templates'),
    (v): v is { items: MessageTemplate[] } => isRecord(v) && Array.isArray(v.items) && v.items.every((item: unknown) =>
      isMessageTemplate(item) && item.business_id === bid && item.channel_id === channelId && item.purpose === selectedPurpose),
    { signal, query: new URLSearchParams({ purpose: selectedPurpose }) })
  return result.data.items
}
export async function getReminderSettings(bid: string, signal: AbortSignal): Promise<ReminderSettings | null> {
  try {
    return (await request(messagingPath(bid, 'reminder-settings'),
      (v): v is ReminderSettings => isReminderSettings(v) && v.business_id === bid, { signal })).data
  } catch (error) {
    if (error instanceof ApiError && error.status === 409 && error.problem?.code === 'reminders_not_configured') return null
    throw error
  }
}
export interface Confirmation { enabled: boolean; template: string }
export async function saveReminderSettings(bid: string, enabled: boolean, lead: number, template: string, version: number, csrf: string, signal: AbortSignal, confirmation: Confirmation = { enabled: false, template: '' }) {
  return (await request(messagingPath(bid, 'reminder-settings'),
    (v): v is ReminderSettings => isReminderSettings(v) && v.business_id === bid, {
      method: 'PUT', csrfToken: csrf, signal,
      body: { enabled, lead_minutes: lead, template_id: template, expected_version: version,
        confirmation_enabled: confirmation.enabled, confirmation_template_id: confirmation.template },
    })).data
}
export async function getReactivationRule(bid: string, signal: AbortSignal): Promise<ReactivationRule | null> {
  try {
    return (await request(messagingPath(bid, 'reactivation-rule'),
      (v): v is ReactivationRule => isReactivationRule(v) && v.business_id === bid, { signal })).data
  } catch (error) {
    if (error instanceof ApiError && error.status === 409 && error.problem?.code === 'reactivation_not_configured') return null
    throw error
  }
}
export async function saveReactivationRule(bid: string, enabled: boolean, days: number, template: string, version: number, csrf: string, signal: AbortSignal) {
  return (await request(messagingPath(bid, 'reactivation-rule'),
    (v): v is ReactivationRule => isReactivationRule(v) && v.business_id === bid, {
      method: 'PUT', csrfToken: csrf, signal,
      body: { enabled, inactive_days: days, template_id: template, expected_version: version },
    })).data
}

const reasons: Record<string, string> = {
  channel_disabled: 'Canal desativado pela administração.',
  channel_not_connected: 'O número não está conectado ao WhatsApp.',
  channel_not_verified: 'O número ainda não foi verificado.',
  template_not_approved: 'Modelo não aprovado pelo WhatsApp.',
  template_content_changed: 'O conteúdo do modelo mudou e precisa de nova revisão.',
  template_missing: 'Modelo não encontrado no provedor.',
  template_category_mismatch: 'A categoria do modelo não corresponde à finalidade.',
  template_variable_mismatch: 'As variáveis do modelo não correspondem à finalidade revisada.',
  unsupported_template: 'A estrutura do modelo não é compatível com esta finalidade.',
  template_not_selected: 'O modelo não foi selecionado pela administração.',
  reminders_not_configured: 'Lembretes ainda não configurados.',
  template_unavailable: 'O modelo não está disponível para essa finalidade. Revise a seleção.',
  channel_unavailable: 'O canal não está disponível para ativação. Procure a administração.',
  missing_destination: 'Cliente sem número de WhatsApp.',
  consent_required: 'Sem consentimento atual para campanhas neste número.',
  campaign_pending_reconciliation: 'Tentativa anterior com resultado ainda pendente de conciliação.',
  campaign_frequency: 'Limite compartilhado de uma campanha a cada 168 horas.',
  campaign_canceled: 'Campanha cancelada; envio pendente excluído.',
  appointment_changed: 'O agendamento mudou de revisão. Este é um registro histórico.',
  appointment_terminal: 'Agendamento cancelado, realizado ou marcado como falta.',
  appointment_started: 'Atendimento já iniciado; lembrete não enviado.',
  reminders_disabled: 'Lembretes desativados.',
  reminder_too_late: 'O horário planejado do lembrete já passou; envio tardio excluído.',
  confirmation_too_late: 'A confirmação não foi enviada porque o atendimento já estava muito perto.',
  confirmations_disabled: 'Confirmações automáticas desativadas.',
  confirmation_before_enabled: 'Agendamento feito antes de ligar as confirmações automáticas.',
  awaiting_reconciliation: 'Resultado desconhecido, aguardando conciliação.',
  transport_uncertain: 'A comunicação com o canal terminou sem resultado conclusivo.',
  provider_accepted: 'Aceite confirmado pelo canal; não comprova entrega.',
}
export function messagingReason(code: string) {
  return reasons[code] ?? `Motivo informado pelo servidor: ${code}. Procure a administração.`
}
