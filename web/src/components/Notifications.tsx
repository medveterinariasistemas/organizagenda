import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { getNotifications, type Notification } from '../api/overview'
import type { Session } from '../api/identity'
import { useAuth } from '../auth'
import { businessQueryKey } from '../query'
import { nextLabel, sinceText } from '../format'
import { Icon } from './Icon'

const kindText: Record<Notification['kind'], string> = {
  request: 'Novo pedido pelo link', rescheduled: 'Cliente remarcou', canceled: 'Cliente cancelou', opening: 'Vaga para a lista de espera',
}
const seenKey = (session: Session) => `organizagenda:notifications-seen:${session.account.id}`
const identity = (item: Notification) => `${item.kind}:${item.appointment_id}:${item.at}`

function readSeen(session: Session): Set<string> {
  try {
    const raw = window.localStorage.getItem(seenKey(session))
    const parsed: unknown = raw ? JSON.parse(raw) : []
    return new Set(Array.isArray(parsed) ? parsed.filter((value): value is string => typeof value === 'string') : [])
  } catch { return new Set() }
}
function writeSeen(session: Session, seen: Set<string>) {
  try { window.localStorage.setItem(seenKey(session), JSON.stringify([...seen].slice(-100))) } catch { /* armazenamento indisponível */ }
}

/** Sininho: pedidos pelo link e mudanças feitas pelas clientes, em todos os negócios.
 * Consulta a cada minuto enquanto o sistema está aberto e, se permitido, avisa pelo navegador. */
export function NotificationBell({ session }: { session: Session }) {
  const { protectedCall } = useAuth()
  const navigate = useNavigate()
  const [open, setOpen] = useState(false)
  const [seen, setSeen] = useState(() => readSeen(session))
  const [permission, setPermission] = useState(() => typeof Notification === 'undefined' ? 'unsupported' : Notification.permission)
  const announced = useRef<Set<string> | null>(null)
  const panel = useRef<HTMLDivElement>(null)
  const notices = useQuery({
    queryKey: businessQueryKey({ sessionKey: session.id, businessId: '@selection' }, 'notifications'),
    queryFn: ({ signal }) => protectedCall(() => getNotifications(signal)),
    refetchInterval: 60_000,
    refetchIntervalInBackground: true,
    retry: false,
  })
  const items = notices.data?.items ?? []
  const unseen = items.filter(item => !seen.has(identity(item)))
  // Aviso do navegador só para o que chegou depois de abrir o sistema.
  useEffect(() => {
    if (!notices.data) return
    const ids = notices.data.items.map(identity)
    if (announced.current === null) { announced.current = new Set(ids); return }
    const fresh = notices.data.items.filter(item => !announced.current!.has(identity(item)))
    for (const id of ids) announced.current.add(id)
    if (!fresh.length || typeof Notification === 'undefined' || Notification.permission !== 'granted') return
    const first = fresh[0]!
    try {
      new Notification(fresh.length === 1 ? kindText[first.kind] : `${fresh.length} novos avisos`, {
        body: fresh.length === 1 ? `${first.kind === 'opening' ? 'Lista de espera' : first.client_name} · ${first.service_name} · ${nextLabel(first.start, first.timezone)} (${first.business_name})` : 'Abra o sistema para ver.',
        tag: 'organizagenda-avisos',
      })
    } catch { /* alguns navegadores só permitem avisos por service worker */ }
  }, [notices.data])
  useEffect(() => {
    if (!open) return
    const close = (event: MouseEvent | KeyboardEvent) => {
      if (event instanceof KeyboardEvent ? event.key === 'Escape' : !panel.current?.contains(event.target as Node)) setOpen(false)
    }
    document.addEventListener('mousedown', close)
    document.addEventListener('keydown', close)
    return () => { document.removeEventListener('mousedown', close); document.removeEventListener('keydown', close) }
  }, [open])
  const markAll = () => {
    const next = new Set([...seen, ...items.map(identity)])
    setSeen(next); writeSeen(session, next)
  }
  const go = (item: Notification) => {
    const next = new Set([...seen, identity(item)])
    setSeen(next); writeSeen(session, next); setOpen(false)
    if (item.kind === 'opening') void navigate(`/businesses/${item.business_id}/waitlist`)
    else void navigate(`/businesses/${item.business_id}/agenda`, { state: { appointment: { id: item.appointment_id, start: item.start } } })
  }
  const count = unseen.length
  return <div className="notification-bell" ref={panel}>
    <button type="button" className="notification-trigger" aria-expanded={open} aria-haspopup="dialog"
      aria-label={count ? `Avisos: ${count} ${count === 1 ? 'novo' : 'novos'}` : 'Avisos'} onClick={() => setOpen(value => !value)}>
      <Icon name="bell" />{count > 0 && <span className="notification-count" aria-hidden="true">{count > 9 ? '9+' : count}</span>}
    </button>
    {open && <div className="notification-panel" role="dialog" aria-label="Avisos">
      <header>
        <strong>Avisos</strong>
        {notices.data && notices.data.pending > 0 && <span className="notification-pending">{notices.data.pending} aguardando confirmação</span>}
      </header>
      {notices.isError ? <p className="notification-empty">Não foi possível consultar os avisos agora.</p>
        : !items.length ? <p className="notification-empty">Nada novo. Pedidos pelo link, mudanças das clientes e vagas para a lista de espera aparecem aqui.</p>
          : <ul>{items.map(item => <li key={identity(item)} data-unseen={!seen.has(identity(item)) || undefined}>
            <button type="button" onClick={() => go(item)}>
              <span className="notification-kind" data-kind={item.kind}>{kindText[item.kind]}</span>
              <span className="notification-text">{item.kind === 'opening'
                ? <><strong>{item.waiting ?? 0} {item.waiting === 1 ? 'pessoa esperando' : 'pessoas esperando'}</strong> · {item.service_name} com {item.professional_name}</>
                : <><strong>{item.client_name}</strong> · {item.service_name} com {item.professional_name}</>}</span>
              <span className="notification-meta">{nextLabel(item.start, item.timezone)} · {item.business_name} · {sinceText(item.at)}</span>
            </button>
          </li>)}</ul>}
      <footer>
        {items.length > 0 && <button type="button" className="secondary-button" onClick={markAll}>Marcar tudo como visto</button>}
        {permission === 'default' && <button type="button" className="secondary-button" onClick={() => {
          void Notification.requestPermission().then(setPermission)
        }}>Avisar no navegador</button>}
      </footer>
    </div>}
  </div>
}
