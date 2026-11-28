import { defineConfig } from 'vite'

// Only the isolated E2E fixture listens here; never use the development API.
export default defineConfig({
  preview: {
    host: '127.0.0.1',
    port: 4179,
    strictPort: true,
    proxy: {
      '/api': { target: 'http://127.0.0.1:4189', changeOrigin: false },
      '/health': { target: 'http://127.0.0.1:4189', changeOrigin: false },
    },
  },
})
