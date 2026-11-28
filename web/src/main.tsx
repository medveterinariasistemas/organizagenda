import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter } from 'react-router'
import { QueryClientProvider } from '@tanstack/react-query'
import { Root } from './Root'
import { createQueryClient } from './query'
import { installMonitoring } from './monitoring'
import '@fontsource-variable/inter'
import './styles.css'

const root = document.getElementById('root')
if (!root) throw new Error('O elemento raiz da aplicação não foi encontrado.')

installMonitoring()
const queryClient = createQueryClient()

createRoot(root).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <BrowserRouter>
        <Root />
      </BrowserRouter>
    </QueryClientProvider>
  </StrictMode>,
)
