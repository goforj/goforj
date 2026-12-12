import path from 'node:path'
import vue from '@vitejs/plugin-vue'
import tailwindcss from '@tailwindcss/vite'
import { defineConfig, loadEnv } from 'vite'
import { resolveGoForjFrontendEnv } from './goforj.env.ts'

export default defineConfig(({ mode }) => {
  const frontendDir = import.meta.dirname
  const projectRoot = path.resolve(frontendDir, '../../..')
  const env = loadEnv(mode, projectRoot, '')
  const frontendEnv = resolveGoForjFrontendEnv({ env, frontendDir, projectRoot })

  return {
    envDir: projectRoot,
    define: frontendEnv.define,
    build: {
      reportCompressedSize: false,
      target: ['chrome107', 'edge107', 'firefox104', 'safari16'],
    },
    plugins: [vue(), tailwindcss()],
    resolve: {
      alias: {
        '@': path.resolve(frontendDir, './src'),
      },
    },
    server: {
      port: 5173,
      proxy: {
        '/api': {
          target: frontendEnv.backendTarget,
          changeOrigin: true,
          ws: true,
        },
      },
    },
  }
})
