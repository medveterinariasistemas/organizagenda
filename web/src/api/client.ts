import { isProblem, type Guard, type Problem } from './contracts'

export type ApiPath = `/${string}`
type JsonValue = null | boolean | number | string | JsonValue[] | { [key: string]: JsonValue }

interface BaseOptions {
  signal?: AbortSignal
  query?: URLSearchParams
}

export type RequestOptions = BaseOptions & (
  | { method?: 'GET'; body?: never; csrfToken?: never; idempotencyKey?: never }
  | { method: 'POST'; authentication: 'login'; csrfToken?: never; body: { login: string; password: string }; idempotencyKey?: never }
  /** Cadastro, pedido do link público, mudança pelo link pessoal ou vaga da lista de espera: sem sessão nem CSRF (a API confere a origem). */
  | { method: 'POST'; authentication: 'public'; csrfToken?: never; body: JsonValue; idempotencyKey?: never }
  | {
    method: 'POST' | 'PUT' | 'PATCH' | 'DELETE'
    csrfToken: string
    body?: JsonValue
    idempotencyKey?: string
  }
)

export interface ApiResponse<T> {
  data: T
  requestId: string
  status: number
}

export class ApiError extends Error {
  constructor(
    public readonly kind: 'http' | 'network' | 'protocol',
    message: string,
    public readonly status?: number,
    public readonly requestId?: string,
    public readonly problem?: Problem,
    options?: ErrorOptions,
  ) {
    super(message, options)
    this.name = 'ApiError'
  }
}

function protocolError(response: Response, requestId: string | null, cause?: unknown) {
  return new ApiError(
    'protocol',
    'Não foi possível confirmar o resultado: a resposta do servidor é inválida.',
    response.status,
    requestId ?? undefined,
    undefined,
    { cause },
  )
}

async function send(path: ApiPath, options: RequestOptions): Promise<Response> {
  if (!path.startsWith('/') || path.startsWith('//') || /[\\?#]/.test(path)) {
    throw new ApiError('protocol', 'O caminho da requisição é inválido.')
  }
  const url = new URL(`/api/v1${path}`, window.location.origin)
  if (!url.pathname.startsWith('/api/v1/')) {
    throw new ApiError('protocol', 'O caminho da requisição está fora da API.')
  }
  if (options.query) url.search = options.query.toString()
  const headers = new Headers({ Accept: 'application/json, application/problem+json' })
  if (options.method && options.method !== 'GET') {
    if ('authentication' in options && options.authentication === 'login') {
      if (path !== '/sessions') throw new ApiError('protocol', 'Operação de acesso inválida.')
    } else if ('authentication' in options && options.authentication === 'public') {
      if (path !== '/signup' && path !== '/auth/supabase' && !/^\/public\/(booking\/[a-z0-9]{10,32}\/requests|appointments\/[a-z0-9]{24}\/(cancel|reschedule)|waitlist\/[a-z0-9]{24}\/claim)$/.test(path)) throw new ApiError('protocol', 'Operação pública inválida.')
    } else {
      const csrfToken = options.csrfToken
      if (typeof csrfToken !== 'string' || !csrfToken.trim()) {
        throw new ApiError('protocol', 'A proteção da sessão está indisponível. Entre novamente.')
      }
      headers.set('X-CSRF-Token', csrfToken)
    }
    if (options.idempotencyKey) headers.set('Idempotency-Key', options.idempotencyKey)
  }
  const init: RequestInit = {
    method: options.method ?? 'GET',
    headers,
    credentials: 'same-origin',
    mode: 'same-origin',
    redirect: 'error',
    cache: 'no-store',
  }
  if (options.signal) init.signal = options.signal
  if (options.body !== undefined) {
    headers.set('Content-Type', 'application/json')
    init.body = JSON.stringify(options.body)
  }
  try {
    return await fetch(url, init)
  } catch (cause) {
    if (options.signal?.aborted) throw cause
    throw new ApiError(
      'network',
      'Não foi possível confirmar o resultado. Verifique sua conexão antes de tentar novamente.',
      undefined, undefined, undefined, { cause },
    )
  }
}

async function readJson(response: Response, requestId: string | null): Promise<unknown> {
  try {
    const data: unknown = await response.json()
    return data
  } catch (cause) {
    if (cause instanceof DOMException && cause.name === 'AbortError') throw cause
    throw protocolError(response, requestId, cause)
  }
}

async function checkResponse(response: Response): Promise<string> {
  const requestId = response.headers.get('X-Request-ID')
  if (!response.ok) {
    const mediaType = response.headers.get('Content-Type')?.split(';')[0]?.trim().toLowerCase()
    if (mediaType !== 'application/problem+json') throw protocolError(response, requestId)
    const data = await readJson(response, requestId)
    if (!isProblem(data) || data.status !== response.status ||
      !requestId || data.request_id !== requestId) {
      throw protocolError(response, requestId)
    }
    throw new ApiError(
      'http', 'A operação não foi concluída. Tente novamente ou procure o suporte.',
      response.status, requestId, data,
    )
  }
  if (!requestId?.trim()) throw protocolError(response, requestId)
  return requestId
}

export async function request<T>(
  path: ApiPath,
  isData: Guard<T>,
  options: RequestOptions = {},
): Promise<ApiResponse<T>> {
  const response = await send(path, options)
  const requestId = await checkResponse(response)
  const mediaType = response.headers.get('Content-Type')?.split(';')[0]?.trim().toLowerCase()
  if (mediaType !== 'application/json') throw protocolError(response, requestId)
  const data = await readJson(response, requestId)
  if (!isData(data)) throw protocolError(response, requestId)
  return { data, requestId, status: response.status }
}

export async function requestNoContent(
  path: ApiPath,
  options: RequestOptions,
): Promise<ApiResponse<undefined>> {
  const response = await send(path, options)
  const requestId = await checkResponse(response)
  if (response.status !== 204) throw protocolError(response, requestId)
  return { data: undefined, requestId, status: response.status }
}
