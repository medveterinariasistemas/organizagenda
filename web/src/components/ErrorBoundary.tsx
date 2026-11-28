import { Component, type ErrorInfo, type ReactNode } from 'react'
import { isChunkFailure, reportError } from '../monitoring'

interface State { failure?: 'chunk' | 'render' }

/** Último recurso: em vez de uma tela branca, explica e oferece recarregar. O erro é registrado. */
export class ErrorBoundary extends Component<{ children: ReactNode }, State> {
  state: State = {}

  static getDerivedStateFromError(error: unknown): State {
    return { failure: isChunkFailure(error) ? 'chunk' : 'render' }
  }

  componentDidCatch(error: unknown, info: ErrorInfo) {
    const chunk = isChunkFailure(error)
    if (error instanceof Error && info.componentStack && !error.stack?.includes(info.componentStack.slice(0, 40))) {
      error.stack = `${error.stack ?? ''}\nComponentes:${info.componentStack.split('\n').slice(0, 8).join('\n')}`
    }
    reportError(chunk ? 'chunk' : 'render', error)
  }

  render() {
    if (!this.state.failure) return this.props.children
    const chunk = this.state.failure === 'chunk'
    return <main className="crash-screen" id="conteudo">
      <div role="alert">
        <h1>{chunk ? 'Há uma versão nova do sistema' : 'Algo deu errado nesta tela'}</h1>
        <p>{chunk ? 'Recarregue a página para continuar de onde parou.'
          : 'O problema foi registrado para a equipe técnica. Recarregue a página para tentar de novo.'}</p>
        <button type="button" className="primary-button" onClick={() => window.location.reload()}>Recarregar a página</button>
      </div>
    </main>
  }
}
