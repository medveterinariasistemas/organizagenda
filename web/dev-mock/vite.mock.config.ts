import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'
export default defineConfig({
  root: new URL('..', import.meta.url).pathname,
  plugins: [react(), { name: 'mock', transformIndexHtml: html => html.replace('</head>', '<script type="module" src="/dev-mock/mock.ts"></script></head>') }],
})
