/**
 * Registro de erros do navegador em produção. Cada erro não tratado vira uma
 * linha de log estruturado no servidor ("browser error"), que o New Relic
 * agrupa por tipo, tela e versão. O texto é higienizado aqui e de novo no
 * servidor: nada de e-mails, telefones, identificadores ou valores digitados.
 */
export type ErrorKind = 'error' | 'unhandledrejection' | 'render' | 'chunk'

const MAX_REPORTS = 10
const sent = new Set<string>()
let enabled = import.meta.env.PROD
let transport: (body: string) => void = body => {
  void fetch('/api/v1/client-errors', {
    method: 'POST', body, keepalive: true, credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
  }).catch(() => { /* o relatório nunca gera outro relatório */ })
}

export const release = (import.meta.env.VITE_APP_VERSION as string | undefined) || 'dev'

/** Só para testes: liga o envio fora do build de produção e troca o transporte. */
export function configureMonitoring(options: { enabled: boolean; transport?: (body: string) => void }) {
  enabled = options.enabled
  if (options.transport) transport = options.transport
  sent.clear()
}

const CHUNK_FAILURE = /Failed to fetch dynamically imported module|Importing a module script failed|error loading dynamically imported module|Unable to preload CSS/i

/** Falha ao baixar um pedaço do app, típica logo depois de publicar uma versão nova. */
export function isChunkFailure(error: unknown) {
  return error instanceof Error && CHUNK_FAILURE.test(error.message)
}

export function scrub(text: string, limit: number) {
  return text
    .replace(/[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/g, '[email]')
    .replace(/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}/g, '[id]')
    .replace(/[?#][^\s)'"]*/g, '')
    .replace(/"[^"\n]{0,200}"|'[^'\n]{0,200}'/g, '[valor]')
    .replace(/\+?\d[\d ().-]{6,}\d/g, '[numero]')
    .slice(0, limit)
}

/** Caminho da tela sem identificadores nem links de cliente. */
export function routeOf(pathname: string) {
  return pathname
    .replace(/^\/(agendar|reserva)\/[^/]+/, '/$1/:link')
    .replace(/\/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}/g, '/:id')
}

function describe(reason: unknown): { name: string; message: string; stack: string } {
  if (reason instanceof Error) return { name: reason.name || 'Error', message: reason.message, stack: reason.stack ?? '' }
  if (typeof reason === 'string') return { name: 'Error', message: reason, stack: '' }
  if (typeof reason === 'object' && reason !== null && typeof (reason as { name?: unknown }).name === 'string') {
    const value = reason as { name: string; message?: unknown; stack?: unknown }
    return { name: value.name, message: typeof value.message === 'string' ? value.message : '', stack: typeof value.stack === 'string' ? value.stack : '' }
  }
  return { name: 'NonError', message: typeof reason, stack: '' }
}

export function reportError(kind: ErrorKind, reason: unknown) {
  if (!enabled || sent.size >= MAX_REPORTS) return
  const { name, message, stack } = describe(reason)
  // Cancelamentos (troca de tela, nova busca) não são falhas.
  if (name === 'AbortError') return
  const frames = stack.split('\n').slice(0, 25).map(line => line.trim().replace(/https?:\/\/[^\s/]+(\/[^\s:()]*\/)?/g, '')).join('\n')
  const fingerprint = `${kind}|${name}|${message.slice(0, 120)}|${frames.split('\n')[1] ?? ''}`
  if (sent.has(fingerprint)) return
  sent.add(fingerprint)
  try {
    transport(JSON.stringify({
      kind, name: name.slice(0, 60), message: scrub(message, 300), stack: scrub(frames, 4000),
      route: routeOf(window.location.pathname), release, agent: navigator.userAgent.slice(0, 160),
    }))
  } catch { /* nunca quebrar a tela por causa do relatório */ }
}

/** Erros fora do React (eventos, timers) e promessas rejeitadas sem tratamento. */
export function installMonitoring() {
  window.addEventListener('error', event => {
    reportError(isChunkFailure(event.error) ? 'chunk' : 'error', event.error ?? event.message)
  })
  window.addEventListener('unhandledrejection', event => {
    reportError(isChunkFailure(event.reason) ? 'chunk' : 'unhandledrejection', event.reason)
  })
}
