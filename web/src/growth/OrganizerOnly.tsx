import { Link } from 'react-router'
import type { Workspace } from '../api/identity'
import { Icon } from '../components/Icon'
import { PageHeader } from '../components/PageHeader'

/** Áreas de CRM e marketing do negócio: operadas só pela organizadora de agendas. */
export const organizerAreas = ['campaigns', 'whatsapp', 'crm', 'reactivation', 'messages'] as const

/** O que a responsável vê nessas áreas: elas são o trabalho da organizadora. */
export function OrganizerOnly({ business, area }: { business: Workspace; area: string }) {
  return <section className="page-section organizer-only" aria-label="Área da organizadora de agendas">
    <PageHeader title={area} description="Esta área é operada pela organizadora de agendas do negócio." />
    <div className="organizer-only-card">
      <span className="organizer-only-icon" aria-hidden="true"><Icon name="lock" /></span>
      <h3>CRM, campanhas e WhatsApp ficam com a organizadora</h3>
      <p>No Ganiza, quem cuida do relacionamento com as clientes — CRM e indicadores, campanhas, reativação de quem sumiu,
        lembretes e confirmações pelo WhatsApp — é a organizadora de agendas contratada pelo negócio. Assim você foca no
        atendimento e ela trabalha para encher a sua agenda.</p>
      <ul>
        <li>Já tem uma organizadora? Ela opera estas áreas e você acompanha o que ela trouxe em <Link to={`/businesses/${business.id}/results`}>Resultados</Link>.</li>
        <li>Ainda não tem? Convide uma organizadora, combinem o valor e liberem o acesso quando as duas concordarem.</li>
      </ul>
      <div className="form-actions">
        <Link className="button-link" to="/convites"><Icon name="mail" />Convidar uma organizadora</Link>
        <Link className="secondary-button" to={`/businesses/${business.id}/results`}>Ver resultados</Link>
      </div>
    </div>
  </section>
}
