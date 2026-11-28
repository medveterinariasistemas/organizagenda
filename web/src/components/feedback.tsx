import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Icon } from './Icon'

export function PendingState({ label = 'Aguarde, operação em andamento…' }: { label?: string }) {
  return <p className="pending-state" role="status"><span className="spinner" aria-hidden="true" />{label}</p>
}

export function EmptyState({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="state-panel empty-state">
      <span className="state-icon"><Icon name="calendar" /></span>
      <h2>{title}</h2>
      <div className="state-description">{children}</div>
    </section>
  )
}

interface ErrorStateProps {
  title?: string
  children: ReactNode
  requestId?: string
  onRetry?: () => void
  focus?: boolean
}

export function ErrorState({
  title = 'Não foi possível concluir a operação',
  children, requestId, onRetry, focus = false,
}: ErrorStateProps) {
  const ref = useRef<HTMLDivElement>(null)
  const announced = useRef<string | null>(null)
  // Foca o aviso quando ele aparece ou quando a mensagem muda — nunca a cada nova
  // renderização do formulário, senão o foco sai do campo enquanto a pessoa digita.
  useEffect(() => {
    const text = ref.current?.textContent ?? ''
    if (focus && text !== announced.current) ref.current?.focus()
    announced.current = text
  })

  return (
    <div className="state-panel error-state" role="alert" tabIndex={-1} ref={ref}>
      <span className="state-icon"><Icon name="shield" /></span>
      <h2>{title}</h2>
      <div className="state-description">{children}</div>
      {requestId && <p className="request-id">Código de atendimento: <code>{requestId}</code></p>}
      {onRetry && <button type="button" onClick={onRetry}>Tentar novamente</button>}
    </div>
  )
}

/**
 * Aviso flutuante. Mantém role="status" no mesmo lugar do DOM (leitores de tela
 * anunciam normalmente), mas aparece fixo no canto da tela. Avisos de sucesso
 * somem sozinhos; orientações ficam até serem fechadas ou substituídas.
 */
export function Toast({ message, tone = 'success', onDismiss, duration = 8000 }: {
  message: string; tone?: 'success' | 'info'; onDismiss?: () => void; duration?: number
}) {
  const [open, setOpen] = useState(true)
  useEffect(() => {
    setOpen(true)
    if (tone !== 'success') return
    const timer = window.setTimeout(() => { setOpen(false); onDismiss?.() }, duration)
    return () => window.clearTimeout(timer)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [message, tone, duration])
  if (!open) return null
  return <p role="status" className={`toast toast--${tone}`}>
    <span className="toast-icon" aria-hidden="true"><Icon name={tone === 'success' ? 'check' : 'spark'} /></span>
    <span className="toast-text">{message}</span>
    <button type="button" className="toast-close" aria-label="Fechar aviso" onClick={() => { setOpen(false); onDismiss?.() }}><Icon name="close" /></button>
  </p>
}
