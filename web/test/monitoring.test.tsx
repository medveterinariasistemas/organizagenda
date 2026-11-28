import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { ErrorBoundary } from '../src/components/ErrorBoundary'
import { configureMonitoring, reportError, routeOf } from '../src/monitoring'

afterEach(() => { configureMonitoring({ enabled: false }); vi.restoreAllMocks() })

describe('browser error reporting', () => {
  it('sends scrubbed, deduplicated reports with the screen route and skips cancellations', () => {
    const bodies: string[] = []
    configureMonitoring({ enabled: true, transport: body => bodies.push(body) })
    window.history.pushState({}, '', '/businesses/0196a3f0-1111-7000-8000-000000000001/agenda?cliente=maria')
    const failure = new TypeError('Cannot read "Maria Souza" maria@example.com +55 27 99800-1234')
    reportError('error', failure)
    reportError('error', failure)
    reportError('unhandledrejection', new DOMException('aborted', 'AbortError'))
    expect(bodies).toHaveLength(1)
    const sent = JSON.parse(bodies[0]!) as Record<string, string>
    expect(sent).toMatchObject({ kind: 'error', name: 'TypeError', route: '/businesses/:id/agenda', release: 'dev' })
    expect(bodies[0]).not.toMatch(/Maria|maria@|99800|0196a3f0|cliente=/)
    expect(routeOf('/reserva/abcdefghijklmnopqrstuvwx')).toBe('/reserva/:link')
    window.history.pushState({}, '', '/')
  })

  it('stays silent outside production and caps a burst', () => {
    const bodies: string[] = []
    configureMonitoring({ enabled: false, transport: body => bodies.push(body) })
    reportError('error', new Error('x'))
    expect(bodies).toHaveLength(0)
    configureMonitoring({ enabled: true, transport: body => bodies.push(body) })
    for (let index = 0; index < 30; index++) reportError('error', new Error(`falha ${index}`))
    expect(bodies).toHaveLength(10)
  })

  it('replaces a crashed screen with a reload option and reports it; a missing chunk asks to reload the new version', () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const bodies: string[] = []
    configureMonitoring({ enabled: true, transport: body => bodies.push(body) })
    function Broken({ error }: { error: Error }): never { throw error }
    const view = render(<ErrorBoundary><Broken error={new Error('quebrou')} /></ErrorBoundary>)
    expect(screen.getByRole('heading', { name: 'Algo deu errado nesta tela' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Recarregar a página' })).toBeVisible()
    expect(JSON.parse(bodies[0]!)).toMatchObject({ kind: 'render', name: 'Error', message: 'quebrou' })
    view.unmount()
    render(<ErrorBoundary><Broken error={new TypeError('Failed to fetch dynamically imported module: /assets/App-x.js')} /></ErrorBoundary>)
    expect(screen.getByRole('heading', { name: 'Há uma versão nova do sistema' })).toBeVisible()
    expect(JSON.parse(bodies[1]!)).toMatchObject({ kind: 'chunk' })
  })
})
