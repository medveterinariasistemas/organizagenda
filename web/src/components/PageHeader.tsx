import type { ReactNode } from 'react'

export function PageHeader({ title, description, eyebrow, action }: {
  title: string; description: ReactNode; eyebrow?: string; action?: ReactNode
}) {
  return <div className="page-heading">
    <div>
      {eyebrow && <p className="eyebrow">{eyebrow}</p>}
      <h2>{title}</h2>
      <p className="page-description">{description}</p>
    </div>
    {action && <div className="page-heading-action">{action}</div>}
  </div>
}
