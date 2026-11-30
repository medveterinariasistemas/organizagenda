import { createContext, useContext, type ReactNode } from 'react'
import { createPortal } from 'react-dom'

/** Lugar no cabeçalho do topo onde o título da página aparece (ícone + título / negócio). */
export const PageTitleSlot = createContext<HTMLElement | null>(null)

/**
 * Cabeçalho padrão das páginas: o título (h2) vai para o topo da tela, junto do ícone da seção;
 * descrição e ações ficam no começo da área de conteúdo. Sem o topo (ex.: testes isolados), o título
 * fica aqui mesmo.
 */
export function PageHeader({ title, description, eyebrow, action }: {
  title: string; description: ReactNode; eyebrow?: string; action?: ReactNode
}) {
  const slot = useContext(PageTitleSlot)
  const heading = <h2 className="page-title">{title}</h2>
  return <div className="page-heading">
    <div>
      {!slot && eyebrow && <p className="eyebrow">{eyebrow}</p>}
      {slot ? createPortal(heading, slot) : heading}
      <p className="page-description">{description}</p>
    </div>
    {action && <div className="page-heading-action">{action}</div>}
  </div>
}
