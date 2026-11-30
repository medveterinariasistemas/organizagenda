import { formatPhone, whatsappUrl } from '../format'
import { Icon } from '../components/Icon'

/** Botão para a cliente chamar o negócio no WhatsApp, quando o negócio cadastrou o número. */
export function ContactBusiness({ phone, message }: { phone?: string | undefined; message: string }) {
  if (!phone) return null
  return <a className="button-link whatsapp-button public-contact" href={whatsappUrl(phone, message)} target="_blank" rel="noopener noreferrer">
    <Icon name="message" />Falar no WhatsApp · {formatPhone(phone)}</a>
}
