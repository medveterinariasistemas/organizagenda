import { QueryClient } from '@tanstack/react-query'

export function createQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false, refetchOnWindowFocus: false, staleTime: 0 },
      mutations: { retry: false },
    },
  })
}

export interface DataContext {
  sessionKey: string
  businessId: string
}

// sessionKey is a non-secret cache namespace, never the session cookie or CSRF token.
export function businessQueryKey(context: DataContext, ...parts: readonly unknown[]) {
  return ['session', context.sessionKey, 'business', context.businessId, ...parts] as const
}

export async function clearContext(client: QueryClient) {
  await client.cancelQueries()
  client.clear()
}

export async function clearBusinessContext(client: QueryClient, sessionKey: string) {
  const filters = {
    predicate: (query: { queryKey: readonly unknown[] }) =>
      !(query.queryKey[0] === 'session' && query.queryKey[1] === sessionKey &&
        query.queryKey[2] === 'business' && query.queryKey[3] === '@selection'),
  }
  await client.cancelQueries(filters)
  client.removeQueries(filters)
  client.getMutationCache().clear()
}

/**
 * Descarta, ao sair de uma tela, as consultas dela que mais ninguém observa.
 * Espera a próxima volta do laço de eventos: no modo de desenvolvimento o React
 * desmonta e remonta tudo de propósito (StrictMode), e apagar a consulta nesse
 * meio-tempo deixava a tela presa em "Consultando…".
 */
export function discardUnobserved(client: QueryClient, queryKey: readonly unknown[]) {
  setTimeout(() => {
    const cache = client.getQueryCache()
    for (const query of cache.findAll({ queryKey })) {
      if (query.getObserversCount() > 0) continue
      void query.cancel()
      cache.remove(query)
    }
  }, 0)
}
