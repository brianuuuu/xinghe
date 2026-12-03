import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

const backendTarget = `http://${process.env.XINGHE_ADDR || '127.0.0.1:8787'}`

export default defineConfig({
  plugins: [react()],
  server: {
    host: '127.0.0.1',
    port: 8173,
    proxy: {
      '/api': backendTarget,
    },
  },
})
