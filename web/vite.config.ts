import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

const api = process.env.VITE_API_PROXY || 'http://localhost:8080'

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    port: 5173,
    host: true,
    // Keep the browser's Host header: the backend's WS same-origin check compares it with Origin.
    proxy: { '/api': { target: api, ws: true } },
    // The docker (colima) bind mount sends no file events, so the container polls.
    watch: process.env.VITE_POLL === '1' ? { usePolling: true, interval: 500 } : undefined,
  },
})
