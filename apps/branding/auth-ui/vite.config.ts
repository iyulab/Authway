import { defineConfig, loadEnv, type Plugin } from 'vite'
import react from '@vitejs/plugin-react'
import path from 'path'

/**
 * Has the browser connect to the API while it is still downloading the app,
 * where the build knows an API on another host. Every screen starts by asking
 * the API; without this the connection is made only once the app runs.
 */
function connectToApiEarly(apiUrl: string | undefined): Plugin {
  return {
    name: 'connect-to-api-early',
    transformIndexHtml: () =>
      apiUrl && URL.canParse(apiUrl)
        ? [{ tag: 'link', attrs: { rel: 'preconnect', href: new URL(apiUrl).origin, crossorigin: 'anonymous' }, injectTo: 'head-prepend' }]
        : [],
  }
}

// https://vitejs.dev/config/
export default defineConfig(({ mode }) => ({
  plugins: [react(), connectToApiEarly(loadEnv(mode, __dirname, 'VITE_').VITE_API_URL)],
  // The licenses of what the bundle contains, served and shipped beside it.
  build: { license: { fileName: 'third-party-licenses.txt' } },
  resolve: {
    alias: {
      "@": path.resolve(__dirname, "./src"),
    },
  },
  server: {
    port: 3001,
    host: true,
    strictPort: true, // Fail if port is already in use
  },
}))
