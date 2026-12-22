import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// The pages visitors see (web/src/signin): a small build of its own, without anything of the
// console. The console serves it on the socket of the sign-in page. Run after the main build,
// which empties the folder.
export default defineConfig({
  plugins: [react()],
  publicDir: false,
  build: {
    outDir: '../internal/manager/webui/dist/signin', emptyOutDir: true,
    assetsInlineLimit: 0, modulePreload: { polyfill: false }, // the page allows no inline code
    rolldownOptions: { input: 'signin.html' },
  },
})
