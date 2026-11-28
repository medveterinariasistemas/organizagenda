import { lazy, Suspense } from 'react'
import { Route, Routes, useLocation } from 'react-router'
import { PendingState } from './components/feedback'
import { ErrorBoundary } from './components/ErrorBoundary'

// Cada área vira um pacote separado: a cliente que abre o link de agendamento
// não baixa o painel da equipe, e vice-versa.
const App = lazy(() => import('./App').then(module => ({ default: module.App })))
const PublicBooking = lazy(() => import('./public/PublicBooking').then(module => ({ default: module.PublicBooking })))
const WaitlistClaim = lazy(() => import('./public/WaitlistClaim').then(module => ({ default: module.WaitlistClaim })))
const ClientReservation = lazy(() => import('./public/ClientReservation').then(module => ({ default: module.ClientReservation })))

export function Root() {
  return <ErrorBoundary><Routing /></ErrorBoundary>
}

function Routing() {
  const { pathname } = useLocation()
  const fallback = <PendingState label="Carregando…" />
  // As páginas da cliente final não consultam sessão.
  if (pathname.startsWith('/agendar/')) return <Suspense fallback={fallback}><Routes><Route path="/agendar/:slug" element={<PublicBooking />} /></Routes></Suspense>
  if (pathname.startsWith('/reserva/')) return <Suspense fallback={fallback}><Routes><Route path="/reserva/:token" element={<ClientReservation />} /></Routes></Suspense>
  if (pathname.startsWith('/vaga/')) return <Suspense fallback={fallback}><Routes><Route path="/vaga/:token" element={<WaitlistClaim />} /></Routes></Suspense>
  return <Suspense fallback={fallback}><App /></Suspense>
}
