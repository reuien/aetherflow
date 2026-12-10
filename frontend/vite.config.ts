import { defineConfig, loadEnv } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/postcss'

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), '')
  const target = env.AETHERFLOW_API_TARGET || 'http://127.0.0.1:8080'
  const proxy = Object.fromEntries(
    ['/v1', '/healthz', '/readyz'].map((path) => [
      path,
      { target, changeOrigin: true },
    ]),
  )
  return {
    plugins: [react()],
    css: { postcss: { plugins: [tailwindcss()] } },
    server: { host: '127.0.0.1', port: 5173, strictPort: true, proxy },
    preview: { host: '127.0.0.1', port: 5173, strictPort: true, proxy },
    build: {
      rollupOptions: {
        output: {
          manualChunks: (id: string) =>
            id.includes('@xyflow') ? 'flow' : undefined,
        },
      },
    },
  }
})
