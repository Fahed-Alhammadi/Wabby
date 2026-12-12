import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

// The build goes straight into the console's Go package, which embeds it.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  build: { outDir: '../internal/manager/webui/dist', emptyOutDir: true, chunkSizeWarningLimit: 1500 },
  server: { port: 5173, proxy: { '/api': { target: process.env.WABBY_DEV_API ?? 'http://127.0.0.1:8090', changeOrigin: false } } },
})
