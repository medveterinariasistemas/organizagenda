import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { getBookingLink, setBookingLink } from '../api/booking'
import { ApiError } from '../api/client'
import type { Session, Workspace } from '../api/identity'
import { errorMessage, useAuth } from '../auth'
import { ErrorState, PendingState, Toast } from '../components/feedback'
import { InputField, SelectField } from '../components/form'
import { Icon } from '../components/Icon'
import { PageHeader } from '../components/PageHeader'
import { businessQueryKey } from '../query'
import { formatPhone, isPhoneInput, publicPhone } from '../format'

export function BookingLink({ business, session }: { business: Workspace; session: Session }) {
  const { protectedCall } = useAuth()
  const cache = useQueryClient()
  const key = businessQueryKey({ sessionKey: session.id, businessId: business.id }, 'booking-link')
  const link = useQuery({ queryKey: key, queryFn: ({ signal }) => protectedCall(() => getBookingLink(business.id, signal)) })
  const owner = business.roles.includes('owner')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const [status, setStatus] = useState('')
  const [confirmRegenerate, setConfirmRegenerate] = useState(false)
  const url = link.data?.slug ? `${window.location.origin}/agendar/${link.data.slug}` : ''
  const [contact, setContact] = useState<string>()
  const [contactChecked, setContactChecked] = useState(false)
  const contactValue = contact ?? formatPhone(link.data?.contact_phone)
  const invalidContact = Boolean(contactValue.trim()) && !isPhoneInput(contactValue)
  const save = (enabled: boolean, regenerate: boolean, message: string, cutoffHours?: number, contactPhone?: string) => {
    if (pending) return
    setPending(true); setError(undefined); setStatus('')
    const controller = new AbortController()
    void protectedCall(() => setBookingLink(business.id, enabled, regenerate, session.csrf_token, controller.signal, cutoffHours, contactPhone))
      .then(result => { cache.setQueryData(key, result); setStatus(message); setConfirmRegenerate(false) })
      .catch(setError).finally(() => setPending(false))
  }
  return <section className="page-section booking-page" aria-label="Link de agendamento">
    <PageHeader title="Link de agendamento"
      description="Um endereço para as clientes pedirem horário sozinhas, pelo celular. O pedido entra na agenda como “Agendado” e você confirma ou cancela." />
    {link.isPending ? <PendingState label="Consultando link…" /> : link.isError
      ? <ErrorState onRetry={() => { void link.refetch() }}><p>{errorMessage(link.error)}</p></ErrorState> : <>
        <div className="booking-card">
          <div className="booking-status">
            <span className="status-badge" data-link={link.data.enabled ? 'on' : 'off'}>{link.data.enabled ? 'Ativo' : 'Desligado'}</span>
            <h3>{link.data.enabled ? 'Clientes já podem pedir horários' : 'O link está desligado'}</h3>
          </div>
          {link.data.enabled && url && <div className="booking-url">
            <input readOnly value={url} aria-label="Endereço do link de agendamento" onFocus={event => event.currentTarget.select()} />
            <button type="button" onClick={() => {
              void navigator.clipboard?.writeText(url).then(() => setStatus('Link copiado.'), () => setStatus('Selecione o endereço e copie manualmente.'))
            }}><Icon name="copy" />Copiar</button>
            <a className="booking-open" href={url} target="_blank" rel="noreferrer">Abrir</a>
          </div>}
          {owner ? <div className="form-actions">
            <button type="button" className={link.data.enabled ? 'secondary-button' : 'primary-button'} disabled={pending}
              onClick={() => save(!link.data.enabled, false, link.data.enabled ? 'Link desligado. O endereço deixa de funcionar.' : 'Link ativado.')}>
              {link.data.enabled ? 'Desligar link' : 'Ativar link'}</button>
            {link.data.slug && (confirmRegenerate
              ? <><span className="booking-confirm">O endereço atual vai parar de funcionar.</span>
                <button type="button" className="secondary-button" disabled={pending} onClick={() => save(link.data.enabled, true, 'Novo endereço gerado.')}>Confirmar novo endereço</button>
                <button type="button" className="secondary-button" disabled={pending} onClick={() => setConfirmRegenerate(false)}>Cancelar</button></>
              : <button type="button" className="secondary-button" disabled={pending} onClick={() => setConfirmRegenerate(true)}>Gerar novo endereço</button>)}
          </div> : <p className="notice">Somente a responsável pode ativar ou desligar o link.</p>}
        </div>
        <div className="booking-card">
          <h3>Remarcar e cancelar pela cliente</h3>
          <p className="field-hint">Cada agendamento tem um link pessoal (enviado na confirmação pelo WhatsApp ou mostrado depois do pedido).
            Por ele a cliente vê o horário e pode remarcar ou cancelar sozinha até o prazo abaixo. Remarcações voltam para você confirmar.</p>
          <SelectField label="Prazo para a cliente mudar" value={String(link.data.cutoff_hours ?? 24)} disabled={!owner || pending}
            onChange={event => save(link.data.enabled, false, 'Prazo atualizado.', Number(event.target.value))}>
            {[0, 2, 6, 12, 24, 48, 72].map(hours => <option key={hours} value={hours}>{hours === 0 ? 'Até a hora do atendimento' : `Até ${hours} horas antes`}</option>)}
            {![0, 2, 6, 12, 24, 48, 72].includes(link.data.cutoff_hours ?? 24) && <option value={link.data.cutoff_hours}>Até {link.data.cutoff_hours} horas antes</option>}
          </SelectField>
          {!owner && <p className="field-hint">Somente a responsável muda o prazo.</p>}
        </div>
        <form className="booking-card" aria-label="WhatsApp do negócio" onSubmit={event => {
          event.preventDefault(); setContactChecked(true)
          if (invalidContact) return
          save(link.data.enabled, false, contactValue.trim() ? 'WhatsApp salvo.' : 'WhatsApp removido.', undefined, publicPhone(contactValue))
          setContact(undefined); setContactChecked(false)
        }}>
          <h3>WhatsApp do negócio</h3>
          <p className="field-hint">Aparece para a cliente no link de agendamento e no link pessoal, para ela falar com você — por exemplo, depois do prazo para remarcar.</p>
          <InputField label="WhatsApp para as clientes" type="tel" inputMode="tel" placeholder="(27) 99999-9999" value={contactValue}
            disabled={!owner || pending} onChange={event => setContact(event.target.value)} hint="Com DDD. Deixe vazio para não mostrar."
            error={contactChecked && invalidContact ? 'Confira o telefone com DDD.' : undefined} />
          {owner && <div className="form-actions"><button type="submit" className="secondary-button"
            disabled={pending || contact === undefined}>Salvar WhatsApp</button></div>}
        </form>
        <section className="how-it-works" aria-label="Regras do link">
          <h3>Como funciona</h3>
          <ul>
            <li>A cliente escolhe serviço, profissional, dia e horário entre os horários livres da agenda.</li>
            <li>Só aparecem profissionais ativas com horário de atendimento definido, com pelo menos 2 horas de antecedência e até 90 dias.</li>
            <li>O pedido ocupa o horário como “Agendado” e aparece na agenda com a marca <span className="agenda-flag">Link</span>. Confirme ou cancele no próprio agendamento.</li>
            <li>A cliente é encontrada pelo telefone ou cadastrada. Isso não autoriza envio de mensagens de marketing.</li>
            <li>Para evitar abuso, cada telefone pode ter até 2 pedidos aguardando e cada conexão faz poucos pedidos por hora.</li>
          </ul>
        </section>
      </>}
    {error !== undefined && <ErrorState focus {...(error instanceof ApiError && error.requestId ? { requestId: error.requestId } : {})}><p>{errorMessage(error)}</p></ErrorState>}
    {status && <Toast message={status} tone={/copiado|gerado|ativado|Prazo|WhatsApp/.test(status) ? 'success' : 'info'} />}
  </section>
}
