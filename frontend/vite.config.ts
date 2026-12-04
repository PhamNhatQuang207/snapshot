/// <reference types="vitest/config" />
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// https://vite.dev/config/
export default defineConfig({
  plugins: [react()],
  server: {
    // In dev, route each API prefix to its local Docker Compose container.
    // In AWS, CloudFront sends /api/* to the ALB which routes paths to each service.
    proxy: {
      '/api/users': 'http://localhost:8081',
      '/api/me': 'http://localhost:8081',
      '/api/feed': 'http://localhost:8082',
      '/api/notifications': 'http://localhost:8083',
      '/api/posts': 'http://localhost:8080',
      '/media': {
        target: 'http://localhost:5000',
        rewrite: (path) => `/snapshot-media${path}`,
      },
    },
  },
  test: {
    environment: 'jsdom',
    setupFiles: ['./src/test-setup.ts'],
  },
})
